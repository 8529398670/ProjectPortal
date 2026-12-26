package routes

import (
	context "context"
	errors "errors"
	fmt "fmt"
	slices "slices"
	strings "strings"
	sync "sync"

	fiber "github.com/gofiber/fiber/v3"

	logs "projectportal/server/logs"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
	security "projectportal/server/security"
)

// Merging two portal accounts (models/merge_user.go). On an app where each
// has an account of its own, the app first copies the going account's data
// into the staying one's (as Import data does), then the accounts merge
// here, and last the spare app accounts the admin picked are switched off.
// The copies come first so a spare is never switched off before its data was
// asked for, and one whose copy failed is left on.

const (
	mergeMoves  = "moves"
	mergeMoved  = "moved"
	mergeShared = "same"
	mergeBoth   = "both"

	spareNone   = "none"
	spareKept   = "kept"
	spareOff    = "off"
	spareFailed = "failed"
)

type mergeUserRequest struct {
	userIDPath
	FromUserID          uint64   `json:"from_user_id" jsonschema:"minimum=1" jsonschema_description:"The account merged into this one, then gone, from GET /api/admin/users." error:"invalid from_user_id"`
	SwitchOffProjectIDs []uint64 `json:"switch_off_project_ids,omitempty" jsonschema:"maxItems=500" jsonschema_description:"Apps both have an account on, where from_user_id's is switched off after the merge: its devices there are signed out. On the rest it is left working. Only apps the dry run answers can_switch_off for." error:"switch_off_project_ids must be a list of project ids"`
	OnNameClash         string   `json:"on_name_clash,omitempty" jsonschema:"enum=suffix,enum=merge,enum=skip,default=suffix" jsonschema_description:"When data is copied in an app and the name is taken: suffix copies it with (from <name>) added; merge puts the items into the existing one where the app can; skip leaves it out." error:"on_name_clash must be suffix, merge or skip"`
	DryRun              bool     `json:"dry_run,omitempty" jsonschema_description:"Answer what would happen, and change nothing."`
}

// mergedApp is what happens on one app the going account is on.
type mergedApp struct {
	ProjectID    uint64 `json:"project_id"`
	Name         string `json:"name"`
	Status       string `json:"status" jsonschema:"enum=moves,enum=moved,enum=same,enum=both" jsonschema_description:"moved: only the going account was on it, and its account there is now the staying one's (moves on a dry run); same: both already shared one account there; both: each had its own, and the staying one's is kept."`
	KeptFrom     bool   `json:"kept_from" jsonschema_description:"Whether the staying account is kept from this app, so it cannot open it."`
	Data         string `json:"data" jsonschema:"enum=copied,enum=will_copy,enum=skipped,enum=failed,enum=none" jsonschema_description:"With status both, the going account's data there: copied; will_copy on a dry run; skipped: the app cannot copy it; failed: it refused or did not answer. none otherwise."`
	DataNote     string `json:"data_note" jsonschema_description:"Why the data was not copied, or what the app left out. Empty otherwise."`
	DataCount    int    `json:"data_count" jsonschema_description:"How many records were copied or merged."`
	Spare        string `json:"spare" jsonschema:"enum=none,enum=kept,enum=off,enum=failed" jsonschema_description:"With status both, the going account's own account there: kept working; off: switched off; failed: still on, see spare_note. none otherwise."`
	SpareName    string `json:"spare_name" jsonschema_description:"The spare account's name there."`
	SpareNote    string `json:"spare_note" jsonschema_description:"Why the spare could not be switched off. Empty otherwise."`
	CanSwitchOff bool   `json:"can_switch_off" jsonschema_description:"Whether the spare may be named in switch_off_project_ids."`
}

func ( mergedApp ) APIName() ( name string ) { name = "MergedApp"; return }

type mergeUserReply struct {
	DryRun      bool        `json:"dry_run"`
	UserID      uint64      `json:"user_id" jsonschema_description:"The account that stays."`
	DisplayName string      `json:"display_name"`
	Role        string      `json:"role"`
	FromName    string      `json:"from_name"`
	FromRole    string      `json:"from_role"`
	RoleRises   bool        `json:"role_rises" jsonschema_description:"The going account's devices gain a higher role by the merge."`
	Sessions    int         `json:"sessions" jsonschema_description:"Signed-in devices that carry over."`
	APIKeys     int         `json:"api_keys" jsonschema_description:"Live API keys that carry over."`
	LoginLinks  int         `json:"login_links" jsonschema_description:"Unused login links that stop working."`
	ViewLinks   int         `json:"view_links" jsonschema_description:"View links that stop working."`
	Apps        []mergedApp `json:"apps" jsonschema_description:"Each app the going account is on, by name."`
}

func ( mergeUserReply ) APIName() ( name string ) { name = "MergedUser"; return }

// mergeUser merges one portal account into another.
//
// @route("POST /api/admin/users/{user_id}/merge-from", summary="Merge another account into this one",
//     tag="Admin", role=ADMIN, errors=(400, 403, 404, 409),
//     description="Everything from_user_id holds here goes to this account, and from_user_id is deleted. "
//         "Its signed-in devices and API keys keep working, as this account. This account keeps its own "
//         "name, role, password, two-factor and settings. Apps only from_user_id is on move over. On an app "
//         "both have an account on, this account's is kept, the app copies the other's data into it where it "
//         "can (user_data_copy), and the spare account is left working or, for switch_off_project_ids, "
//         "switched off; one whose copy failed is left on. Unused login links and view links of "
//         "from_user_id stop working. Neither account may be the owner, a service account or disabled "
//         "(409), only the owner merges an admin (403), and nobody merges away their own account (400). "
//         "It cannot be undone. dry_run answers what would happen.",
//     mcp="admin_merge_users", destructive=True,
// )
func ( handlers *Handlers ) mergeUser( c fiber.Ctx , in *mergeUserRequest ) ( reply *mergeUserReply , err error ) {
	clash := strings.TrimSpace( in.OnNameClash )
	if clash == "" { clash = remote.ClashSuffix }
	if clash != remote.ClashSuffix && clash != remote.ClashMerge && clash != remote.ClashSkip {
		err = refuse( fiber.StatusBadRequest , "on_name_clash must be suffix, merge or skip" )
		return
	}
	actor_id := security.ActorFrom( c ).User.ID
	store := handlers.store( c )
	// The plan is the merge itself, rolled back: what it says is what happens.
	plan , plan_err := models.MergeUsers( store , actor_id , in.UserID , in.FromUserID , true )
	if plan_err != nil {
		err = mergeRefusal( plan_err )
		return
	}
	rows , err := handlers.mergeRows( c , plan )
	if err != nil { return }
	for _ , project_id := range in.SwitchOffProjectIDs {
		if row := rows[ project_id ]; row == nil || row.CanSwitchOff == false {
			err = refuse( fiber.StatusBadRequest , fmt.Sprintf( "there is no spare account to switch off on project %d" , project_id ) )
			return
		}
	}
	if err = handlers.mergeData( c , plan , rows , clash , in.DryRun ); err != nil { return }

	merged := plan
	if in.DryRun == false {
		if merged , err = models.MergeUsers( store , actor_id , in.UserID , in.FromUserID , false ); err != nil {
			err = mergeRefusal( err )
			return
		}
		handlers.switchOffSpares( c , merged , rows , in.SwitchOffProjectIDs )
	}

	reply = &mergeUserReply{
		DryRun: in.DryRun , UserID: merged.Into.ID , DisplayName: merged.Into.DisplayName , Role: merged.Into.Role ,
		FromName: merged.From.DisplayName , FromRole: merged.From.Role ,
		RoleRises: models.RoleRank( merged.Into.Role ) > models.RoleRank( merged.From.Role ) ,
		Sessions: merged.Sessions , APIKeys: merged.APIKeys , LoginLinks: merged.LoginLinks , ViewLinks: merged.ViewLinks ,
		Apps: []mergedApp{} ,
	}
	for _ , row := range rows {
		if in.DryRun == false && row.Status == mergeMoves { row.Status = mergeMoved }
		reply.Apps = append( reply.Apps , *row )
	}
	slices.SortFunc( reply.Apps , func( a , b mergedApp ) int { return strings.Compare( strings.ToLower( a.Name ) , strings.ToLower( b.Name ) ) } )
	if in.DryRun { return }
	handlers.audit( c , logs.KindAdmin , "users merged" , fiber.Map{
		"user_id": merged.Into.ID , "from_user_id": merged.From.ID , "from_name": merged.From.DisplayName , "from_role": merged.From.Role ,
		"sessions": merged.Sessions , "api_keys": merged.APIKeys , "apps": len( reply.Apps ) , "on_name_clash": clash ,
	} )
	return
}

// mergeRefusal words what MergeUsers refused.
func mergeRefusal( merge_err error ) ( err error ) {
	switch {
	case errors.Is( merge_err , models.ErrMergeSame ) || errors.Is( merge_err , models.ErrMergeSelf ):
		err = refuse( fiber.StatusBadRequest , merge_err.Error() )
	case errors.Is( merge_err , models.ErrMergeDisabled ):
		err = refuse( fiber.StatusConflict , merge_err.Error() )
	case errors.Is( merge_err , models.ErrCannotDuplicate ):
		err = refuse( fiber.StatusConflict , "the owner and service accounts cannot be merged" )
	default:
		err = actOnRefusal( merge_err , "merge" )
	}
	return
}

// mergeRows is a row for each app the merge touches, by project.
func ( handlers *Handlers ) mergeRows( c fiber.Ctx , plan *models.MergedUser ) ( rows map[uint64]*mergedApp , err error ) {
	rows = map[uint64]*mergedApp{}
	add := func( project_id uint64 , status string ) ( row *mergedApp , project *models.Project ) {
		project , get_err := models.GetProject( handlers.store( c ) , project_id )
		if get_err != nil || project.Deleted() { return nil , nil }
		row = &mergedApp{ ProjectID: project_id , Name: project.Name , Status: status , KeptFrom: plan.Into.IsAdmin() == false && project.Allows( plan.Into.ID ) == false , Data: spareNone , Spare: spareNone }
		rows[ project_id ] = row
		return
	}
	for _ , project_id := range plan.Moved { add( project_id , mergeMoves ) }
	for _ , project_id := range plan.Same { add( project_id , mergeShared ) }
	for _ , spare := range plan.Spares {
		row , project := add( spare.ProjectID , mergeBoth )
		if row == nil { continue }
		row.Spare , row.SpareName = spareKept , spare.RemoteName
		row.Data = importSkipped
		if spare.RemoteUserID == 0 {
			row.SpareNote = "the portal does not know which account this is"
			continue
		}
		// Someone else here may use the same account: it is not a spare then.
		members , members_err := models.MembersOf( handlers.store( c ) , spare.ProjectID )
		if members_err != nil { return nil , members_err }
		for user_id , membership := range members {
			if user_id != plan.From.ID && membership.Active() && membership.RemoteUserID == spare.RemoteUserID {
				row.SpareNote = "someone else here uses this account too"
			}
		}
		if row.SpareNote != "" { continue }
		if _ , refused := handlers.adminKeyOf( project ); refused != nil {
			row.SpareNote = refused.Error()
			continue
		}
		row.CanSwitchOff = true
	}
	return
}

// mergeData has each app with a spare copy its data into the account that
// stays, or on a dry run say what it would copy.
func ( handlers *Handlers ) mergeData( c fiber.Ctx , plan *models.MergedUser , rows map[uint64]*mergedApp , clash string , dry_run bool ) ( err error ) {
	targets , answers , err := handlers.importTargets( c , plan.From , plan.Into , nil )
	if err != nil { return }
	answers = append( answers , handlers.runImports( c , targets , clash , dry_run )... )
	for _ , answer := range answers {
		row := rows[ answer.ProjectID ]
		if row == nil || row.Status != mergeBoth { continue }
		row.Data , row.DataNote = answer.Status , answer.Note
		for _ , part := range answer.Parts { row.DataCount += part.Copied + part.Merged }
	}
	return
}

// switchOffSpares switches off the spare accounts the admin picked, all at
// once, after the merge. One whose data did not copy stays on.
func ( handlers *Handlers ) switchOffSpares( c fiber.Ctx , merged *models.MergedUser , rows map[uint64]*mergedApp , project_ids []uint64 ) {
	type attempt struct {
		row     *mergedApp
		spare   *models.Membership
		project *models.Project
		err     error
	}
	attempts := []*attempt{}
	var wait sync.WaitGroup
	for _ , spare := range merged.Spares {
		row := rows[ spare.ProjectID ]
		if row == nil || slices.Contains( project_ids , spare.ProjectID ) == false { continue }
		if row.Data == importFailed {
			row.Spare , row.SpareNote = spareFailed , "left on, because its data was not copied"
			continue
		}
		project , key , refused := handlers.managedProject( c , spare.ProjectID )
		if refused != nil {
			row.Spare , row.SpareNote = spareFailed , refused.Error()
			continue
		}
		each := &attempt{ row: row , spare: spare , project: project }
		attempts = append( attempts , each )
		// Each call gets its own time limit; c is not touched off this goroutine.
		ctx , cancel := remoteContext()
		wait.Add( 1 )
		go func( ctx context.Context , cancel context.CancelFunc , key string ) {
			defer wait.Done()
			defer cancel()
			each.err = remote.SetDisabled( ctx , each.project.BaseURL , key , each.spare.RemoteUserID , true )
		}( ctx , cancel , key )
	}
	wait.Wait()
	for _ , each := range attempts {
		if each.err != nil {
			each.row.Spare , each.row.SpareNote = spareFailed , handlers.remoteRefusal( c , each.project , each.err , true ).Error()
			continue
		}
		each.row.Spare = spareOff
		// So the Directory says so before the next people-sync; it catches up anyway.
		_ = models.PatchSnapshot( handlers.store( c ) , models.Account{ ProjectID: each.project.ID , RemoteUserID: each.spare.RemoteUserID } , func( snapshot *models.AccountSnapshot ) { snapshot.Disabled = true } )
		handlers.audit( c , logs.KindAdmin , "project account disabled changed" , fiber.Map{ "project_id": each.project.ID , "remote_user_id": each.spare.RemoteUserID , "disabled": true } )
	}
}
