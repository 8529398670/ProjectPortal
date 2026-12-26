package routes

import (
	errors "errors"
	slices "slices"
	strings "strings"
	sync "sync"

	fiber "github.com/gofiber/fiber/v3"

	logs "projectportal/server/logs"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
	security "projectportal/server/security"
)

// Import data from someone (plans/PLAN-duplicate-users.md, layer 2): on each app
// both people are on, the app copies what the source has there into the
// target's account there (capability user_data_copy). Nothing passes
// through the portal: the app does the copy inside itself. A dry run asks
// each app for its own dry run, so the counts and name clashes are real.
// Whether an app can copy is what its last check recorded (the scheduled
// check, or Check now in the Catalog), so one app that is down never holds
// the dialog up.

const (
	importCopied   = "copied"
	importWillCopy = "will_copy"
	importSkipped  = "skipped"
	importFailed   = "failed"
)

type importDataRequest struct {
	userIDPath
	FromUserID     uint64   `json:"from_user_id" jsonschema:"minimum=1" jsonschema_description:"The account whose data is copied, from GET /api/admin/users." error:"invalid from_user_id"`
	SkipProjectIDs []uint64 `json:"skip_project_ids,omitempty" jsonschema:"maxItems=500" jsonschema_description:"Apps to leave out. Left out: every app both people are on." error:"skip_project_ids must be a list of project ids"`
	OnNameClash    string   `json:"on_name_clash,omitempty" jsonschema:"enum=suffix,enum=merge,enum=skip,default=suffix" jsonschema_description:"When the target already has a record of the same name: suffix copies it with (from <name>) added; merge puts the items into the existing one where the app can; skip leaves it out." error:"on_name_clash must be suffix, merge or skip"`
	DryRun         bool     `json:"dry_run,omitempty" jsonschema_description:"Ask each app what it would copy, and change nothing."`
}

// importedPart is what one kind of record did in one app.
type importedPart struct {
	Name    string   `json:"name"`
	Copied  int      `json:"copied"`
	Merged  int      `json:"merged"`
	Skipped int      `json:"skipped"`
	Clashes []string `json:"clashes" jsonschema_description:"Names the target already had."`
}

func ( importedPart ) APIName() ( name string ) { name = "ImportedPart"; return }

// importedApp is what happened on one app.
type importedApp struct {
	ProjectID uint64         `json:"project_id"`
	Name      string         `json:"name"`
	Status    string         `json:"status" jsonschema:"enum=copied,enum=will_copy,enum=skipped,enum=failed" jsonschema_description:"copied; will_copy on a dry run; skipped, see note; failed: the app refused or did not answer, see note."`
	Note      string         `json:"note" jsonschema_description:"Why it was skipped or failed, or what the app does not copy. Empty otherwise."`
	Parts     []importedPart `json:"parts" jsonschema_description:"Per kind of record, what was (or on a dry run would be) copied."`
}

func ( importedApp ) APIName() ( name string ) { name = "ImportedApp"; return }

type importDataReply struct {
	DryRun bool          `json:"dry_run"`
	Apps   []importedApp `json:"apps" jsonschema_description:"Each app the source is on, by name."`
}

func ( importDataReply ) APIName() ( name string ) { name = "ImportedData"; return }

// importTarget is one app the copy runs on.
type importTarget struct {
	project *models.Project
	key     string
	to      uint64
	from    uint64
	row     importedApp
}

// importData copies one person's data into another's, app by app.
//
// @route("POST /api/admin/users/{user_id}/import-from", summary="Import someone's data into an account",
//     tag="Admin", role=ADMIN, errors=(400, 403, 404, 409),
//     description="On each app both accounts are on, the app copies what from_user_id has there into "
//         "this account's account there (apps with capability user_data_copy; others are skipped). Each app "
//         "copies all of it or none. Names the target already has follow on_name_clash. Apps only the "
//         "source is on are skipped: give the target access first. Neither account may be the owner or a "
//         "service account (409), and only the owner acts on an admin (403). dry_run asks each app what it "
//         "would copy.",
//     mcp="admin_import_user_data",
// )
func ( handlers *Handlers ) importData( c fiber.Ctx , in *importDataRequest ) ( reply *importDataReply , err error ) {
	if in.FromUserID == in.UserID {
		err = refuse( fiber.StatusBadRequest , "an account cannot import its own data" )
		return
	}
	clash := strings.TrimSpace( in.OnNameClash )
	if clash == "" { clash = remote.ClashSuffix }
	if clash != remote.ClashSuffix && clash != remote.ClashMerge && clash != remote.ClashSkip {
		err = refuse( fiber.StatusBadRequest , "on_name_clash must be suffix, merge or skip" )
		return
	}
	actor := security.ActorFrom( c )
	source , err := handlers.importAccount( c , actor.User.ID , in.FromUserID )
	if err != nil { return }
	target , err := handlers.importAccount( c , actor.User.ID , in.UserID )
	if err != nil { return }

	targets , rows , err := handlers.importTargets( c , source , target , in.SkipProjectIDs )
	if err != nil { return }
	rows = append( rows , handlers.runImports( c , targets , clash , in.DryRun )... )
	slices.SortStableFunc( rows , func( a , b importedApp ) int { return strings.Compare( strings.ToLower( a.Name ) , strings.ToLower( b.Name ) ) } )
	reply = &importDataReply{ DryRun: in.DryRun , Apps: rows }
	if in.DryRun { return }
	copied := 0
	for _ , row := range rows { if row.Status == importCopied { copied++ } }
	handlers.audit( c , logs.KindAdmin , "user data imported" , fiber.Map{
		"user_id": target.ID , "from_user_id": source.ID , "on_name_clash": clash , "apps": len( rows ) , "apps_copied": copied ,
	} )
	return
}

// importAccount is an account data may be copied from or into: not the
// owner or a service account, and one the caller may act on.
func ( handlers *Handlers ) importAccount( c fiber.Ctx , actor_id uint64 , user_id uint64 ) ( user *models.User , err error ) {
	user , check_err := models.CheckDuplicate( handlers.store( c ) , actor_id , user_id )
	if errors.Is( check_err , models.ErrCannotDuplicate ) {
		err = refuse( fiber.StatusConflict , "the owner's and service accounts' data cannot be copied" )
		return
	}
	if refused := actOnRefusal( check_err , "copy data of" ); refused != nil { err = refused }
	return
}

// importTargets is each app both people are on and that can copy, and a row
// for each app the source is on that is left out, with why.
func ( handlers *Handlers ) importTargets( c fiber.Ctx , source *models.User , target *models.User , skip []uint64 ) ( targets []*importTarget , rows []importedApp , err error ) {
	from , err := models.MembershipsOf( handlers.store( c ) , source.ID )
	if err != nil { return }
	to , err := models.MembershipsOf( handlers.store( c ) , target.ID )
	if err != nil { return }
	rows = []importedApp{}
	for _ , membership := range from {
		if membership.Active() == false || membership.RemoteUserID == 0 { continue }
		project , get_err := models.GetProject( handlers.store( c ) , membership.ProjectID )
		if get_err != nil || project.Deleted() { continue }
		row := importedApp{ ProjectID: project.ID , Name: project.Name , Status: importSkipped , Parts: []importedPart{} }
		theirs := to[ project.ID ]
		key := ""
		switch {
		case slices.Contains( skip , project.ID ):
			row.Note = "left out"
		case theirs == nil || theirs.Active() == false || theirs.RemoteUserID == 0:
			row.Note = target.DisplayName + " is not on this app: give them access first"
		case theirs.RemoteUserID == membership.RemoteUserID:
			row.Note = "both are the same account on this app"
		}
		if row.Note == "" {
			if remote.Has( project.Capabilities , remote.CapUserDataCopy ) == false {
				row.Note = "this app cannot copy a person's data yet: it needs the webserver-upgrade"
			}
		}
		if row.Note == "" {
			var refused error
			if key , refused = handlers.adminKeyOf( project ); refused != nil { row.Note = refused.Error() }
		}
		if row.Note != "" {
			rows = append( rows , row )
			continue
		}
		targets = append( targets , &importTarget{ project: project , key: key , to: theirs.RemoteUserID , from: membership.RemoteUserID , row: row } )
	}
	return
}

// runImports asks each app to copy (or, on a dry run, what it would copy),
// all at once.
func ( handlers *Handlers ) runImports( c fiber.Ctx , targets []*importTarget , clash string , dry_run bool ) ( rows []importedApp ) {
	type answer struct {
		copied *remote.DataCopy
		err    error
	}
	answers := make( []answer , len( targets ) )
	var wait sync.WaitGroup
	for index , target := range targets {
		wait.Add( 1 )
		go func( index int , target *importTarget ) {
			defer wait.Done()
			ctx , cancel := dataCopyContext()
			defer cancel()
			copied , copy_err := remote.CopyUserData( ctx , target.project.BaseURL , target.key , target.to , target.from , clash , dry_run )
			answers[ index ] = answer{ copied: copied , err: copy_err }
		}( index , target )
	}
	wait.Wait()
	for index , target := range targets {
		row := target.row
		if answers[ index ].err != nil {
			row.Status , row.Note = importFailed , handlers.remoteRefusal( c , target.project , answers[ index ].err , true ).Error()
			rows = append( rows , row )
			continue
		}
		row.Status = importCopied
		if dry_run { row.Status = importWillCopy }
		for _ , part := range answers[ index ].copied.Parts {
			clashes := part.Clashes
			if clashes == nil { clashes = []string{} }
			row.Parts = append( row.Parts , importedPart{ Name: part.Name , Copied: part.Copied , Merged: part.Merged , Skipped: part.Skipped , Clashes: clashes } )
		}
		_ , row.Note = dataSummary( answers[ index ].copied )
		rows = append( rows , row )
		if dry_run == false {
			handlers.audit( c , logs.KindAdmin , "project data copied" , fiber.Map{ "project_id": target.project.ID , "remote_user_id": target.to , "from_remote_user_id": target.from } )
		}
	}
	return
}
