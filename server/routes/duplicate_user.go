package routes

import (
	context "context"
	errors "errors"
	slices "slices"
	sort "sort"
	strings "strings"
	sync "sync"
	time "time"

	fiber "github.com/gofiber/fiber/v3"

	logs "projectportal/server/logs"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
	security "projectportal/server/security"
)

// Duplicating a person (plans/PLAN-duplicate-users.md, layer 1): a new account
// here with the source's role and settings, and a new, empty account on each
// app the source is on, with the same role there. The app accounts are made
// after the account here, one server each, so one app that refuses or is
// offline is reported and the rest go ahead; the admin can add it later with
// a normal grant.

const (
	duplicateAdded   = "added"
	duplicateWillAdd = "will_add"
	duplicateSkipped = "skipped"
	duplicateFailed  = "failed"
)

type duplicateUserRequest struct {
	userIDPath
	DisplayName    string   `json:"display_name,omitempty" jsonschema:"maxLength=80" jsonschema_description:"The copy's name. Left out: the source's name followed by (copy)." error:"display name must be 1-80 characters"`
	SkipProjectIDs []uint64 `json:"skip_project_ids,omitempty" jsonschema:"maxItems=500" jsonschema_description:"Apps the source is on that the copy should not get an account on. Left out: every one." error:"skip_project_ids must be a list of project ids"`
	CopyData       bool     `json:"copy_data,omitempty" jsonschema_description:"Also copy what the source has inside each app, on apps that can (capability user_data_copy). Others get an empty account."`
	DryRun         bool     `json:"dry_run,omitempty" jsonschema_description:"Answer what would happen, and change nothing."`
	models.LoginLinkRequest
}

// duplicatedApp is what happens on one app the source is on.
type duplicatedApp struct {
	ProjectID uint64 `json:"project_id"`
	Name      string `json:"name"`
	Role      string `json:"role" jsonschema_description:"The copy's role there."`
	Status    string `json:"status" jsonschema:"enum=added,enum=will_add,enum=skipped,enum=failed" jsonschema_description:"added: made; will_add: a dry run would make it; skipped: not made, see note; failed: the app refused or did not answer, see note."`
	Note      string `json:"note" jsonschema_description:"Why it was skipped or failed, or what differs from the source. Empty otherwise."`
	Data      string `json:"data" jsonschema:"enum=off,enum=copied,enum=will_copy,enum=not_supported,enum=failed" jsonschema_description:"Their data in the app: off when copy_data was not asked for; copied; will_copy on a dry run; not_supported when the app cannot copy it yet; failed, see data_note."`
	DataNote  string `json:"data_note" jsonschema_description:"Why the data was not copied, or what the app left out. Empty otherwise."`
	DataCount int    `json:"data_count" jsonschema_description:"How many records were copied or merged."`
}

func ( duplicatedApp ) APIName() ( name string ) { name = "DuplicatedApp"; return }

type duplicateUserReply struct {
	DryRun           bool            `json:"dry_run"`
	UserID           uint64          `json:"user_id" jsonschema_description:"The copy's id, 0 on a dry run."`
	DisplayName      string          `json:"display_name"`
	Role             string          `json:"role"`
	AccountExpiresAt *time.Time      `json:"account_expires_at" jsonschema_description:"When the copy stops working, the source's expiry; null for never."`
	Apps             []duplicatedApp `json:"apps" jsonschema_description:"Each app the source is on, by name."`
	loginLinkReply
}

func ( duplicateUserReply ) APIName() ( name string ) { name = "DuplicatedUser"; return }

// duplicateTarget is one app the copy gets an account on.
type duplicateTarget struct {
	project    *models.Project
	membership *models.Membership
	key        string
	expires_at *time.Time
	row        duplicatedApp
}

// duplicateUser copies an account and its way into each app.
//
// @route("POST /api/admin/users/{user_id}/duplicate", summary="Duplicate an account",
//     tag="Admin", role=ADMIN, errors=(400, 403, 404, 409),
//     description="Make a new account from an existing one: the same role, expiry, shortcuts and themes, "
//         "and none of what they sign in with (no password, username, PIN, two-factor or keys). On each app "
//         "the source is on, the copy gets a new, empty account with the same role there, except the apps in "
//         "skip_project_ids. Apps the source is kept from, and those that refuse or do not answer, are "
//         "reported per app and do not stop the rest. Only the owner makes a copy of an instance admin one; "
//         "anyone else's copy is an admin. The owner and service accounts cannot be duplicated (409), and "
//         "only the owner duplicates an admin (403). dry_run answers what would happen. Answers the copy's "
//         "first login link.",
//     mcp="admin_duplicate_user", call=withLoginLinkURL,
//     mcp_note="Answers login_url for the new account (empty on a dry run): hand it to the person it is for.",
// )
func ( handlers *Handlers ) duplicateUser( c fiber.Ctx , in *duplicateUserRequest ) ( reply *duplicateUserReply , err error ) {
	actor := security.ActorFrom( c )
	store := handlers.store( c )
	source , check_err := models.CheckDuplicate( store , actor.User.ID , in.UserID )
	if errors.Is( check_err , models.ErrCannotDuplicate ) {
		err = refuse( fiber.StatusConflict , check_err.Error() )
		return
	}
	if refused := actOnRefusal( check_err , "duplicate" ); refused != nil {
		err = refused
		return
	}
	name := strings.TrimSpace( in.DisplayName )
	if name == "" { name = models.DuplicateName( source.DisplayName ) }
	if models.ValidDisplayName( name ) == false {
		err = refuse( fiber.StatusBadRequest , "display name must be 1-80 characters" )
		return
	}
	options , refused := handlers.loginLinkOptions( c , in.LoginLinkRequest )
	if refused != nil {
		err = refused
		return
	}
	if err = handlers.accountRoom( c ); err != nil { return }
	targets , rows , err := handlers.duplicateTargets( c , source , in.SkipProjectIDs , in.CopyData )
	if err != nil { return }

	reply = &duplicateUserReply{
		DryRun:      in.DryRun,
		DisplayName: name,
		Role:        models.DuplicateRole( source.Role , handlers.isOwner( c , actor.User.ID ) ),
		Apps:        rows,
	}
	if source.ExpiresAt != nil && source.ExpiresAt.After( time.Now() ) { reply.AccountExpiresAt = source.ExpiresAt }
	if in.DryRun {
		for _ , target := range targets { reply.Apps = append( reply.Apps , target.row ) }
		sortDuplicatedApps( reply.Apps )
		return
	}

	user , err := models.DuplicateUser( store , actor.User.ID , source.ID , name )
	if err != nil {
		if errors.Is( err , models.ErrCannotDuplicate ) {
			err = refuse( fiber.StatusConflict , err.Error() )
		} else if refused := actOnRefusal( err , "duplicate" ); refused != nil {
			err = refused
		}
		return
	}
	reply.UserID , reply.Role , reply.AccountExpiresAt = user.ID , user.Role , user.ExpiresAt
	reply.Apps = append( reply.Apps , handlers.addDuplicateAccounts( c , user , targets )... )
	sortDuplicatedApps( reply.Apps )

	credential , info , err := models.IssueLoginLink( store , user.ID , options )
	if err != nil { return }
	reply.loginLinkReply = newLoginLinkReply( credential , info )
	added := 0
	for _ , row := range reply.Apps { if row.Status == duplicateAdded { added++ } }
	handlers.audit( c , logs.KindAdmin , "user duplicated" , fiber.Map{
		"user_id": user.ID , "from_user_id": source.ID , "name": user.DisplayName , "role": user.Role , "apps": len( reply.Apps ) , "apps_added": added ,
	} )
	return
}

// duplicateTargets sorts the apps the source is on into those the copy gets
// an account on, and rows for those it does not, with the reason.
func ( handlers *Handlers ) duplicateTargets( c fiber.Ctx , source *models.User , skip []uint64 , copy_data bool ) ( targets []*duplicateTarget , rows []duplicatedApp , err error ) {
	memberships , err := models.MembershipsOf( handlers.store( c ) , source.ID )
	if err != nil { return }
	via_key := security.ActorFrom( c ).ViaAPIKey()
	rows = []duplicatedApp{}
	for _ , membership := range memberships {
		if membership.Active() == false || membership.RemoteUserID == 0 { continue }
		project , get_err := models.GetProject( handlers.store( c ) , membership.ProjectID )
		if get_err != nil || project.Deleted() { continue }
		role := strings.TrimSpace( membership.RemoteRole )
		if role == "" { role = remoteRoleUser }
		row := duplicatedApp{ ProjectID: project.ID , Name: project.Name , Role: role , Status: duplicateSkipped , Data: dataOff }
		if role == remoteRoleInstanceAdmin {
			role , row.Role = remoteRoleAdmin , remoteRoleAdmin
			row.Note = "an admin there: only the owner makes an instance admin, in the app"
		}
		skip_reason := ""
		switch {
		case slices.Contains( skip , project.ID ):
			skip_reason = "left out"
		case project.Allows( source.ID ) == false:
			skip_reason = source.DisplayName + " is kept from this app, so the copy is too"
		case role != remoteRoleAdmin && role != remoteRoleUser && role != remoteRoleViewer:
			skip_reason = "their role there (" + role + ") cannot be copied"
		case role == remoteRoleAdmin && via_key:
			skip_reason = "only a browser session makes an admin account on an app"
		}
		if skip_reason == "" && role == remoteRoleViewer {
			if refused := handlers.needs( c , project , remote.CapViewerRole ); refused != nil { skip_reason = refused.Error() }
		}
		key := ""
		if skip_reason == "" {
			var refused error
			if key , refused = handlers.adminKeyOf( project ); refused != nil { skip_reason = refused.Error() }
		}
		if skip_reason != "" {
			row.Note = skip_reason
			rows = append( rows , row )
			continue
		}
		row.Status = duplicateWillAdd
		if copy_data {
			row.Data = dataWillCopy
			if remote.Has( project.Capabilities , remote.CapUserDataCopy ) == false {
				row.Data , row.DataNote = dataNotSupported , "this app cannot copy a person's data yet: it needs the webserver-upgrade"
			}
		}
		target := &duplicateTarget{ project: project , membership: membership , key: key , row: row }
		if at := membership.RemoteExpiresAt; at != nil && at.After( time.Now() ) && remote.Has( project.Capabilities , remote.CapAccountExpiry ) {
			target.expires_at = at
		}
		targets = append( targets , target )
	}
	return
}

// addDuplicateAccounts makes the copy's account on each app, all at once,
// and records the memberships of those made.
func ( handlers *Handlers ) addDuplicateAccounts( c fiber.Ctx , user *models.User , targets []*duplicateTarget ) ( rows []duplicatedApp ) {
	type made struct {
		target *duplicateTarget
		link     *remote.Link
		err      error
		copied   *remote.DataCopy
		copy_err error
	}
	results := make( []made , len( targets ) )
	var wait sync.WaitGroup
	for index , target := range targets {
		wait.Add( 1 )
		go func( index int , target *duplicateTarget ) {
			defer wait.Done()
			ctx , cancel := remoteContext()
			defer cancel()
			link , create_err := remote.CreateUserAs( ctx , target.project.BaseURL , target.key , remote.NewAccount{ Name: user.DisplayName , Role: target.row.Role , ExpiresAt: target.expires_at } )
			results[ index ] = made{ target: target , link: link , err: create_err }
			if create_err != nil || target.row.Data != dataWillCopy { return }
			copy_ctx , copy_cancel := dataCopyContext()
			defer copy_cancel()
			results[ index ].copied , results[ index ].copy_err = remote.CopyUserData( copy_ctx , target.project.BaseURL , target.key ,
				link.RemoteUserID , target.membership.RemoteUserID , remote.ClashSuffix , false )
		}( index , target )
	}
	wait.Wait()

	for _ , result := range results {
		row := result.target.row
		if result.err != nil {
			row.Status , row.Note = duplicateFailed , handlers.remoteRefusal( c , result.target.project , result.err , true ).Error()
			rows = append( rows , row )
			continue
		}
		membership := models.Membership{
			UserID: user.ID , ProjectID: result.target.project.ID , RemoteUserID: result.link.RemoteUserID ,
			RemoteName: user.DisplayName , RemoteRole: row.Role , RemoteExpiresAt: result.target.expires_at ,
			Via: models.ViaJoined , Favorite: result.target.membership.Favorite , Tags: slices.Clone( result.target.membership.Tags ) ,
		}
		if _ , add_err := models.AddMembership( handlers.store( c ) , membership , true ); add_err != nil {
			row.Status , row.Note = duplicateFailed , "made there, but not recorded here: " + add_err.Error()
			rows = append( rows , row )
			continue
		}
		row.Status = duplicateAdded
		if row.Data == dataWillCopy {
			if result.copy_err != nil {
				row.Data , row.DataNote = dataFailed , handlers.remoteRefusal( c , result.target.project , result.copy_err , true ).Error()
			} else {
				row.Data = dataCopied
				row.DataCount , row.DataNote = dataSummary( result.copied )
			}
		}
		rows = append( rows , row )
		handlers.audit( c , logs.KindAdmin , "project account made" , fiber.Map{
			"project_id": result.target.project.ID , "remote_user_id": result.link.RemoteUserID , "role": row.Role , "user_id": user.ID ,
		} )
	}
	return
}

const (
	dataOff          = "off"
	dataCopied       = "copied"
	dataWillCopy     = "will_copy"
	dataNotSupported = "not_supported"
	dataFailed       = "failed"
)

// A copy of a person's data inside an app moves every record and file they
// have there, so it may take far longer than any other call to an app.
const dataCopyTimeout = 5 * time.Minute

func dataCopyContext() ( ctx context.Context , cancel context.CancelFunc ) {
	ctx , cancel = context.WithTimeout( context.Background() , dataCopyTimeout )
	return
}

// dataSummary is how many records a copy moved, and a note naming what the
// app left out.
func dataSummary( copied *remote.DataCopy ) ( count int , note string ) {
	if copied == nil { return }
	for _ , part := range copied.Parts { count += part.Copied + part.Merged }
	left := []string{}
	for _ , part := range copied.NotCopied { left = append( left , part.Name + " (" + part.Reason + ")" ) }
	if len( left ) > 0 { note = "not copied: " + strings.Join( left , "; " ) }
	return
}

func sortDuplicatedApps( rows []duplicatedApp ) {
	sort.SliceStable( rows , func( i , j int ) bool { return strings.ToLower( rows[ i ].Name ) < strings.ToLower( rows[ j ].Name ) } )
}
