package routes

import (
	errors "errors"
	time "time"

	fiber "github.com/gofiber/fiber/v3"

	apidoc "projectportal/server/apidoc"
	logs "projectportal/server/logs"
	models "projectportal/server/models"
	moves "projectportal/server/moves"
)

// Moving apps and people between groups. Both are the portal's alone: an
// app's instance stays where it is with its accounts and data, and only
// which group's catalog points at it changes. A person gets a new account
// in the target group (same name, role, password, PIN and two-factor) and a
// one-use login link; their old account and every credential of it end.
// See server/moves for the order of writes and how a stopped move resumes.

type moveTarget struct {
	ToIID  string `json:"to_iid" jsonschema:"pattern=^[A-Za-z0-9_-]{12}$" jsonschema_description:"The group to move to."`
	DryRun bool   `json:"dry_run,omitempty" jsonschema_description:"Answer what would happen, and change nothing."`
}

type moveGroupRequest struct {
	instancePath
	moveTarget
	ProjectIDs []uint64 `json:"project_ids,omitempty" jsonschema:"maxItems=100" jsonschema_description:"Apps of this group to move."`
	UserIDs    []uint64 `json:"user_ids,omitempty" jsonschema:"maxItems=100" jsonschema_description:"Accounts of this group to move. They move before the apps, so their memberships go with them."`
}

type moveAppRequest struct {
	instancePath
	ProjectID uint64 `json:"project_id" path:"project_id" jsonschema:"minimum=1" jsonschema_description:"The app's project id in this group." error:"invalid project id"`
	moveTarget
}

type movePersonRequest struct {
	instancePath
	UserID uint64 `json:"user_id" path:"user_id" jsonschema:"minimum=1" jsonschema_description:"The account's id in this group." error:"invalid user id"`
	moveTarget
}

// movedPersonLink is the one-use login link of a person who moved: their
// old links and sessions ended with their old account.
type movedPersonLink struct {
	UserID    uint64 `json:"user_id" jsonschema_description:"The person's new id, in the target group."`
	Name      string `json:"name"`
	loginLinkReply
}

type moveReply struct {
	moves.Report
	Links []movedPersonLink `json:"links" jsonschema_description:"A one-use login link for each person moved, empty on a dry run."`
}

func ( moveReply ) APIName() ( name string ) { name = "GroupMove"; return }

// moveGroup moves apps and people from one group to another.
//
// @route("POST /api/owner/groups/{iid}/move", summary="Move apps and people to another group",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,410),
//     description="Move apps and accounts of this group to another, people first. An app's instance stays where it is; "
//         "its catalog entry, key, icon and the memberships of people who move with it go to the target group, and the "
//         "memberships of people who stay are parked until they follow. A person gets a new account there with the same "
//         "name, role, password, PIN and two-factor, and a one-use login link; their old account and its credentials end. "
//         "Refused, with nothing changed, for the owner seat, a service account, the group's last instance admin, a "
//         "username or app address the target already has, or a full target. dry_run answers what would happen.",
// )
func ( handlers *Handlers ) moveGroup( c fiber.Ctx , in *moveGroupRequest ) ( reply *moveReply , err error ) {
	reply , err = handlers.runMove( c , in.IID , in.moveTarget , in.ProjectIDs , in.UserIDs )
	return
}

// moveGroupApp moves one app to another group.
//
// @route("POST /api/owner/groups/{iid}/apps/{project_id}/move", summary="Move an app to another group",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,410),
//     description="Move one app's catalog entry to another group (see POST /api/owner/groups/{iid}/move). "
//         "Members who moved there before keep it; the others' memberships are parked until they follow.",
// )
func ( handlers *Handlers ) moveGroupApp( c fiber.Ctx , in *moveAppRequest ) ( reply *moveReply , err error ) {
	reply , err = handlers.runMove( c , in.IID , in.moveTarget , []uint64{ in.ProjectID } , nil )
	return
}

// moveGroupPerson moves one account to another group.
//
// @route("POST /api/owner/groups/{iid}/people/{user_id}/move", summary="Move a person to another group",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,410),
//     description="Move one account to another group (see POST /api/owner/groups/{iid}/move), answered with its "
//         "one-use login link there. Memberships on apps that moved there before come back.",
// )
func ( handlers *Handlers ) moveGroupPerson( c fiber.Ctx , in *movePersonRequest ) ( reply *moveReply , err error ) {
	reply , err = handlers.runMove( c , in.IID , in.moveTarget , nil , []uint64{ in.UserID } )
	return
}

func ( handlers *Handlers ) runMove( c fiber.Ctx , from_iid string , target moveTarget , project_ids []uint64 , user_ids []uint64 ) ( reply *moveReply , err error ) {
	request := moves.Request{ FromIID: from_iid , ToIID: target.ToIID , ProjectIDs: project_ids , UserIDs: user_ids , DryRun: target.DryRun }
	if to , ok := handlers.Instances.Get( target.ToIID ); ok {
		request.MaxAccounts = to.Effective( handlers.cfg().Instances ).MaxAccounts
	}
	report , run_err := moves.Run( handlers.Instances , request )
	var refusal *moves.Refusal
	if errors.As( run_err , &refusal ) {
		err = refuse( refusal.Status , refusal.Message )
		return
	}
	if report != nil && target.DryRun == false {
		handlers.audit( c , logs.KindAdmin , "moved between groups" , moveAudit( report , run_err ) )
	}
	if run_err != nil {
		err = run_err
		return
	}
	reply = &moveReply{ Report: *report , Links: []movedPersonLink{} }
	if target.DryRun { return }
	err = handlers.moveLinks( reply )
	return
}

// moveLinks issues each moved person's one-use login link in the target.
func ( handlers *Handlers ) moveLinks( reply *moveReply ) ( err error ) {
	if len( reply.People ) == 0 { return }
	store , release , err := handlers.Instances.Acquire( reply.ToIID )
	if err != nil { return }
	defer release()
	for _ , person := range reply.People {
		if person.NewUserID == 0 { continue }
		credential , info , issue_err := models.IssueLoginLink( store , person.NewUserID , models.OnceLink( handlers.cfg().LoginTokenTTL ) )
		if issue_err != nil {
			err = issue_err
			return
		}
		reply.Links = append( reply.Links , movedPersonLink{ UserID: person.NewUserID , Name: person.Name , loginLinkReply: newLoginLinkReply( credential , info ) } )
	}
	return
}

func moveAudit( report *moves.Report , cause error ) ( detail fiber.Map ) {
	apps , people := []fiber.Map{} , []fiber.Map{}
	for _ , app := range report.Apps { apps = append( apps , fiber.Map{ "from": app.ProjectID , "to": app.NewProjectID } ) }
	for _ , person := range report.People { people = append( people , fiber.Map{ "from": person.UserID , "to": person.NewUserID } ) }
	detail = fiber.Map{ "from": report.FromIID , "to": report.ToIID , "apps": apps , "people": people }
	if cause != nil { detail[ "error" ] = cause.Error() }
	return
}

type groupMoveRow struct {
	ID         uint64     `json:"id"`
	Kind       string     `json:"kind" jsonschema_description:"app or person."`
	State      string     `json:"state" jsonschema_description:"pending, done or failed."`
	Name       string     `json:"name"`
	FromIID    string     `json:"from_iid"`
	ToIID      string     `json:"to_iid"`
	FromID     uint64     `json:"from_id"`
	ToID       uint64     `json:"to_id"`
	Parked     int        `json:"parked" jsonschema_description:"Memberships parked in the source group, for an app."`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Note       string     `json:"note"`
}

type groupMovesReply struct {
	Moves []groupMoveRow `json:"moves"`
}

// listGroupMoves answers the journal of moves, newest first.
//
// @route("GET /api/owner/group-moves", summary="Moves between groups",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,),
//     description="Every app and person moved between groups, newest first.",
// )
func ( handlers *Handlers ) listGroupMoves( c fiber.Ctx , in *apidoc.None ) ( reply *groupMovesReply , err error ) {
	list , err := models.ListGroupMoves( handlers.store( c ) )
	if err != nil { return }
	reply = &groupMovesReply{ Moves: make( []groupMoveRow , 0 , len( list ) ) }
	for index := len( list ) - 1 ; index >= 0 ; index-- {
		move := list[ index ]
		reply.Moves = append( reply.Moves , groupMoveRow{
			ID: move.ID , Kind: move.Kind , State: move.State , Name: move.Name , FromIID: move.FromIID , ToIID: move.ToIID ,
			FromID: move.FromID , ToID: move.ToID , Parked: len( move.Parked ) , StartedAt: move.StartedAt , FinishedAt: move.FinishedAt , Note: move.Note ,
		} )
	}
	return
}
