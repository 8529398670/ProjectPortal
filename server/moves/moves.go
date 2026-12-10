// Package moves moves apps and people between groups (portal instances).
//
// A move writes two databases, which no one transaction covers, so each
// goes through a journal in control.db (models.GroupMove), in this order:
//
//  1. journal the move as pending;
//  2. write the copy into the target group (one transaction there), marked
//     with MovedFrom so it can be found again;
//  3. journal the copy's id (and, for an app, the memberships parked);
//  4. delete it from the source group (one transaction there);
//  5. journal the move as done.
//
// Resume, at startup, finishes a pending move whose copy is in the target,
// and marks one whose copy is not as failed, with the source untouched.
//
// The rules: a move is a move, never a copy; the owner seat and service
// accounts never move; a group never loses its last instance admin; an app
// is refused where the target already has an entry for its address. People
// move before apps in one request, so moving a group's people and its apps
// together, or one after the other in either order, ends the same way.
package moves

import (
	errors "errors"
	fmt "fmt"
	slices "slices"
	sync "sync"

	db "projectportal/server/db"
	instances "projectportal/server/instances"
	models "projectportal/server/models"
)

// Refusal is a move that may not happen, with the HTTP status that says why.
type Refusal struct {
	Status  int
	Message string
}

func ( refusal *Refusal ) Error() ( result string ) {
	result = refusal.Message
	return
}

func refused( status int , format string , args ...any ) ( err error ) {
	err = &Refusal{ Status: status , Message: fmt.Sprintf( format , args... ) }
	return
}

const (
	statusBadRequest = 400
	statusNotFound   = 404
	statusConflict   = 409
	statusGone       = 410
)

// Request is what to move, from one group to another.
type Request struct {
	FromIID    string
	ToIID      string
	ProjectIDs []uint64
	UserIDs    []uint64
	DryRun     bool
	// MaxAccounts is the target group's account limit, 0 for none. The
	// owner seat does not count.
	MaxAccounts int
}

// AppPlan is what happens to one app. MembersMoving keep their way in;
// MembersStaying stay in the source group and lose it there (their
// membership is parked, and comes back if they follow the app).
type AppPlan struct {
	ProjectID      uint64   `json:"project_id"`
	Name           string   `json:"name"`
	BaseURL        string   `json:"base_url"`
	MembersMoving  []string `json:"members_moving"`
	MembersStaying []string `json:"members_staying"`
	NewProjectID   uint64   `json:"new_project_id,omitempty"`
}

// PersonPlan is what happens to one person. AppsKept are the apps they
// still reach in the target group; AppsLost the ones that stay behind.
type PersonPlan struct {
	UserID    uint64   `json:"user_id"`
	Name      string   `json:"name"`
	AppsKept  []string `json:"apps_kept"`
	AppsLost  []string `json:"apps_lost"`
	NewUserID uint64   `json:"new_user_id,omitempty"`
}

// Report answers a move, or a dry run of one.
type Report struct {
	FromIID  string       `json:"from_iid"`
	FromName string       `json:"from_name"`
	ToIID    string       `json:"to_iid"`
	ToName   string       `json:"to_name"`
	DryRun   bool         `json:"dry_run"`
	People   []PersonPlan `json:"people"`
	Apps     []AppPlan    `json:"apps"`
}

// One move at a time: a move reads the journal, plans and writes, and two
// at once could plan on the same rows.
var running sync.Mutex

// Run checks a request, answers what it would do, and unless it is a dry
// run does it: people first, then apps. A refusal (*Refusal) means nothing
// was written. An error part-way leaves what was done done, journaled.
func Run( manager *instances.Manager , request Request ) ( report *Report , err error ) {
	running.Lock()
	defer running.Unlock()
	session , err := open( manager , request.FromIID , request.ToIID )
	if err != nil { return }
	defer session.close()
	if report , err = session.plan( request ); err != nil || request.DryRun {
		return
	}
	for index := range report.People {
		if report.People[ index ].NewUserID , err = session.movePerson( report.People[ index ].UserID ); err != nil { return }
	}
	for index := range report.Apps {
		if report.Apps[ index ].NewProjectID , err = session.moveApp( report.Apps[ index ].ProjectID ); err != nil { return }
	}
	return
}

// session is one source and one target group, open together.
type session struct {
	control  *db.Store
	from     instances.Instance
	to       instances.Instance
	source   *db.Store
	target   *db.Store
	releases []func()
}

func open( manager *instances.Manager , from_iid string , to_iid string ) ( result *session , err error ) {
	if from_iid == to_iid {
		err = refused( statusBadRequest , "pick another group to move to" )
		return
	}
	from , from_ok := manager.Get( from_iid )
	to , to_ok := manager.Get( to_iid )
	switch {
	case from_ok == false:
		err = refused( statusNotFound , "no such group" )
	case to_ok == false:
		err = refused( statusNotFound , "no such group to move to" )
	case from.Active() == false:
		err = refused( statusGone , "%s is archived" , from.Name )
	case to.Active() == false:
		err = refused( statusGone , "%s is archived" , to.Name )
	}
	if err != nil { return }
	result = &session{ control: manager.Control() , from: from , to: to }
	source , release_source , source_err := manager.Acquire( from_iid )
	if source_err != nil {
		err = refused( statusGone , "%s cannot be opened now: %v" , from.Name , source_err )
		return
	}
	result.releases = append( result.releases , release_source )
	target , release_target , target_err := manager.Acquire( to_iid )
	if target_err != nil {
		result.close()
		err = refused( statusGone , "%s cannot be opened now: %v" , to.Name , target_err )
		return
	}
	result.releases = append( result.releases , release_target )
	result.source , result.target = source , target
	return
}

func ( session *session ) close() {
	for _ , release := range session.releases { release() }
}

// movedUsers is, for each account of the source group that moved to the
// target and is still there, its id there. The owner seat of one maps to
// the owner seat of the other, so the owner's own memberships go along.
func ( session *session ) movedUsers() ( users map[uint64]uint64 , err error ) {
	users = map[uint64]uint64{}
	moves , err := models.ListGroupMoves( session.control )
	if err != nil { return }
	for _ , move := range moves {
		if move.Kind != models.MoveKindPerson || move.State != models.MoveDone || move.FromIID != session.from.IID || move.ToIID != session.to.IID { continue }
		if user , get_err := models.GetUser( session.target , move.ToID ); get_err == nil && user.MovedFrom != nil && user.MovedFrom.ID == move.FromID {
			users[ move.FromID ] = move.ToID
		}
	}
	source_seat , err := models.OwnerID( session.source )
	if err != nil { return }
	target_seat , err := models.OwnerID( session.target )
	if err != nil { return }
	if source_seat != 0 && target_seat != 0 { users[ source_seat ] = target_seat }
	return
}

// movedProjects is, for each app of the source group that moved to the
// target and is still there, its project id there.
func ( session *session ) movedProjects() ( projects map[uint64]uint64 , err error ) {
	projects = map[uint64]uint64{}
	moves , err := models.ListGroupMoves( session.control )
	if err != nil { return }
	for _ , move := range moves {
		if move.Kind != models.MoveKindApp || move.State != models.MoveDone || move.FromIID != session.from.IID || move.ToIID != session.to.IID { continue }
		if project , get_err := models.GetProject( session.target , move.ToID ); get_err == nil && project.MovedFrom != nil && project.MovedFrom.ID == move.FromID {
			projects[ move.FromID ] = move.ToID
		}
	}
	return
}

// parkedFor is the memberships user_id left parked on apps that moved to
// the target before them, each under the app's project id there, with the
// moves they came from.
func ( session *session ) parkedFor( user_id uint64 ) ( carried []models.Membership , from_moves []*models.GroupMove , err error ) {
	moves , err := models.ListGroupMoves( session.control )
	if err != nil { return }
	for _ , move := range moves {
		if move.Kind != models.MoveKindApp || move.State != models.MoveDone || move.FromIID != session.from.IID || move.ToIID != session.to.IID { continue }
		if _ , get_err := models.GetProject( session.target , move.ToID ); get_err != nil { continue }
		found := false
		for _ , membership := range move.Parked {
			if membership.UserID != user_id { continue }
			membership.ProjectID = move.ToID
			carried , found = append( carried , membership ) , true
		}
		if found { from_moves = append( from_moves , move ) }
	}
	return
}

// parkedOn is the memberships people who moved to the target before the
// app left parked on project_id, each under that person's id there, with
// the moves they came from.
func ( session *session ) parkedOn( project_id uint64 ) ( carried []models.Membership , from_moves []*models.GroupMove , err error ) {
	moves , err := models.ListGroupMoves( session.control )
	if err != nil { return }
	for _ , move := range moves {
		if move.Kind != models.MoveKindPerson || move.State != models.MoveDone || move.FromIID != session.from.IID || move.ToIID != session.to.IID { continue }
		if _ , get_err := models.GetUser( session.target , move.ToID ); get_err != nil { continue }
		found := false
		for _ , membership := range move.Parked {
			if membership.ProjectID != project_id { continue }
			membership.UserID = move.ToID
			carried , found = append( carried , membership ) , true
		}
		if found { from_moves = append( from_moves , move ) }
	}
	return
}

// unpark takes what was carried out of the moves that parked it.
func ( session *session ) unpark( from_moves []*models.GroupMove , taken func( membership models.Membership ) bool ) ( err error ) {
	for _ , move := range from_moves {
		move.Parked = slices.DeleteFunc( move.Parked , taken )
		if err = models.SaveGroupMove( session.control , move ); err != nil { return }
	}
	return
}

func names( store *db.Store , user_ids []uint64 ) ( result []string ) {
	result = []string{}
	for _ , user_id := range user_ids {
		name := fmt.Sprintf( "#%d" , user_id )
		if user , err := models.GetUser( store , user_id ); err == nil { name = user.DisplayName }
		result = append( result , name )
	}
	return
}

// plan checks every part of the request and answers what it would do,
// writing nothing. Any refusal refuses the whole request.
func ( session *session ) plan( request Request ) ( report *Report , err error ) {
	report = &Report{
		FromIID: session.from.IID , FromName: session.from.Name , ToIID: session.to.IID , ToName: session.to.Name ,
		DryRun: request.DryRun , People: []PersonPlan{} , Apps: []AppPlan{} ,
	}
	if len( request.UserIDs ) == 0 && len( request.ProjectIDs ) == 0 {
		err = refused( statusBadRequest , "pick at least one app or person to move" )
		return
	}
	moved_users , err := session.movedUsers()
	if err != nil { return }
	user_ids := slices.Compact( slices.Sorted( slices.Values( request.UserIDs ) ) )
	project_ids := slices.Compact( slices.Sorted( slices.Values( request.ProjectIDs ) ) )
	moving := map[uint64]bool{}
	for _ , user_id := range user_ids { moving[ user_id ] = true }
	staying_project := func( project_id uint64 ) bool { return slices.Contains( project_ids , project_id ) == false }

	users , err := models.ListUsers( session.source )
	if err != nil { return }
	admins_left := 0
	for _ , user := range users {
		if user.Role == models.RoleInstanceAdmin && user.IsSeat() == false && user.Disabled() == false && moving[ user.ID ] == false { admins_left++ }
	}
	if request.MaxAccounts > 0 && len( user_ids ) > 0 {
		target_users , list_err := models.ListUsers( session.target )
		if list_err != nil {
			err = list_err
			return
		}
		count := len( user_ids )
		for _ , user := range target_users {
			if user.IsSeat() == false { count++ }
		}
		if count > request.MaxAccounts {
			err = refused( statusConflict , "%s may have %d accounts, and this would make %d" , session.to.Name , request.MaxAccounts , count )
			return
		}
	}
	usernames := map[string]bool{}
	for _ , user_id := range user_ids {
		user , get_err := models.GetUser( session.source , user_id )
		switch {
		case get_err != nil:
			err = refused( statusNotFound , "no such person in %s" , session.from.Name )
		case user.IsSeat():
			err = refused( statusConflict , "the owner seat never moves: each group has its own" )
		case user.IsService():
			err = refused( statusConflict , "%s is a service account, which never moves" , user.DisplayName )
		case user.Role == models.RoleInstanceAdmin && admins_left == 0:
			err = refused( statusConflict , "%s is the last instance admin of %s: appoint another first" , user.DisplayName , session.from.Name )
		}
		if err != nil { return }
		if user.Username != "" {
			taken , taken_err := models.UsernameTaken( session.target , user.Username )
			if taken_err != nil {
				err = taken_err
				return
			}
			if taken || usernames[ user.Username ] {
				err = refused( statusConflict , "the username %q is taken in %s: rename one of them first" , user.Username , session.to.Name )
				return
			}
			usernames[ user.Username ] = true
		}
		plan := PersonPlan{ UserID: user.ID , Name: user.DisplayName , AppsKept: []string{} , AppsLost: []string{} }
		memberships , list_err := models.MembershipsOf( session.source , user.ID )
		if list_err != nil {
			err = list_err
			return
		}
		for project_id := range memberships {
			project , project_err := models.GetProject( session.source , project_id )
			if project_err != nil { continue }
			if staying_project( project_id ) {
				plan.AppsLost = append( plan.AppsLost , project.Name )
			} else {
				plan.AppsKept = append( plan.AppsKept , project.Name )
			}
		}
		parked , _ , parked_err := session.parkedFor( user.ID )
		if parked_err != nil {
			err = parked_err
			return
		}
		for _ , membership := range parked {
			if membership.Active() == false { continue }
			if project , project_err := models.GetProject( session.target , membership.ProjectID ); project_err == nil { plan.AppsKept = append( plan.AppsKept , project.Name ) }
		}
		slices.Sort( plan.AppsKept )
		slices.Sort( plan.AppsLost )
		report.People = append( report.People , plan )
	}

	target_projects , err := models.ListProjects( session.target )
	if err != nil { return }
	for _ , project_id := range project_ids {
		project , get_err := models.GetProject( session.source , project_id )
		if get_err != nil {
			err = refused( statusNotFound , "no such app in %s" , session.from.Name )
			return
		}
		if slices.ContainsFunc( target_projects , func( other *models.Project ) bool { return other.BaseURL == project.BaseURL } ) {
			err = refused( statusConflict , "%s already has an entry for %s: the two cannot merge" , session.to.Name , project.BaseURL )
			return
		}
		members , list_err := models.MembersOf( session.source , project_id )
		if list_err != nil {
			err = list_err
			return
		}
		going , staying := []uint64{} , []uint64{}
		for user_id := range members {
			if user , user_err := models.GetUser( session.source , user_id ); user_err == nil && ( user.IsSeat() || user.IsService() ) { continue }
			_ , moved := moved_users[ user_id ]
			if moving[ user_id ] || moved {
				going = append( going , user_id )
			} else {
				staying = append( staying , user_id )
			}
		}
		slices.Sort( going )
		slices.Sort( staying )
		plan := AppPlan{
			ProjectID: project.ID , Name: project.Name , BaseURL: project.BaseURL ,
			MembersMoving: names( session.source , going ) , MembersStaying: names( session.source , staying ) ,
		}
		followed , _ , parked_err := session.parkedOn( project_id )
		if parked_err != nil {
			err = parked_err
			return
		}
		for _ , membership := range followed {
			if membership.Active() == false { continue }
			plan.MembersMoving = append( plan.MembersMoving , names( session.target , []uint64{ membership.UserID } )... )
		}
		slices.Sort( plan.MembersMoving )
		report.Apps = append( report.Apps , plan )
	}
	return
}

// movePerson moves one account, answering its id in the target.
func ( session *session ) movePerson( user_id uint64 ) ( new_id uint64 , err error ) {
	bundle , err := models.ReadUserBundle( session.source , user_id )
	if err != nil { return }
	move := &models.GroupMove{ Kind: models.MoveKindPerson , FromIID: session.from.IID , ToIID: session.to.IID , FromID: user_id , Name: bundle.User.DisplayName }
	if err = models.StartGroupMove( session.control , move ); err != nil { return }
	carried , from_moves , err := session.parkedFor( user_id )
	if err != nil {
		session.fail( move , err )
		return
	}
	user , err := models.WriteMovedUser( session.target , session.from.IID , session.source.Root() , bundle , carried )
	if err != nil {
		session.fail( move , err )
		return
	}
	new_id = user.ID
	_ , _ = models.LinkMemberships( session.target )
	move.ToID , move.Parked = user.ID , bundle.Members
	if err = models.SaveGroupMove( session.control , move ); err != nil { return }
	err = session.finishPerson( move , from_moves )
	return
}

// finishPerson deletes the account from the source, takes the memberships
// it carried out of the app moves that parked them, and marks it done.
func ( session *session ) finishPerson( move *models.GroupMove , from_moves []*models.GroupMove ) ( err error ) {
	if err = models.DropUser( session.source , move.FromID ); err != nil { return }
	if err = session.unpark( from_moves , func( membership models.Membership ) bool { return membership.UserID == move.FromID } ); err != nil { return }
	move.State = models.MoveDone
	err = models.SaveGroupMove( session.control , move )
	return
}

// moveApp moves one catalog entry, answering its id in the target.
func ( session *session ) moveApp( project_id uint64 ) ( new_id uint64 , err error ) {
	bundle , err := models.ReadProjectBundle( session.source , project_id )
	if err != nil { return }
	move := &models.GroupMove{ Kind: models.MoveKindApp , FromIID: session.from.IID , ToIID: session.to.IID , FromID: project_id , Name: bundle.Project.Name }
	if err = models.StartGroupMove( session.control , move ); err != nil { return }
	users , err := session.movedUsers()
	if err != nil {
		session.fail( move , err )
		return
	}
	projects , err := session.movedProjects()
	if err != nil {
		session.fail( move , err )
		return
	}
	carried , parked := split( bundle , users )
	followed , from_moves , err := session.parkedOn( project_id )
	if err != nil {
		session.fail( move , err )
		return
	}
	carried = append( carried , followed... )
	project , err := models.WriteMovedProject( session.target , session.from.IID , bundle , carried , models.AccountMap{ Projects: projects , Users: users } )
	if err != nil {
		session.fail( move , err )
		return
	}
	new_id = project.ID
	_ , _ = models.LinkMemberships( session.target )
	move.ToID , move.Parked = project.ID , parked
	if err = models.SaveGroupMove( session.control , move ); err != nil { return }
	err = session.finishApp( move , from_moves )
	return
}

// split sorts an app's memberships into those carried (their person is in
// the target: rewritten under their id there) and those parked.
func split( bundle *models.ProjectBundle , users map[uint64]uint64 ) ( carried []models.Membership , parked []models.Membership ) {
	for _ , membership := range bundle.Members {
		if user_id , moved := users[ membership.UserID ]; moved {
			copied := *membership
			copied.UserID = user_id
			carried = append( carried , copied )
			continue
		}
		parked = append( parked , *membership )
	}
	return
}

func ( session *session ) finishApp( move *models.GroupMove , from_moves []*models.GroupMove ) ( err error ) {
	if err = models.DropProject( session.source , move.FromID ); err != nil { return }
	if err = session.unpark( from_moves , func( membership models.Membership ) bool { return membership.ProjectID == move.FromID } ); err != nil { return }
	move.State = models.MoveDone
	err = models.SaveGroupMove( session.control , move )
	return
}

// fail marks a move that wrote nothing to the target as failed.
func ( session *session ) fail( move *models.GroupMove , cause error ) {
	move.State , move.Note = models.MoveFailed , cause.Error()
	_ = models.SaveGroupMove( session.control , move )
}

// Resume finishes, or marks failed, every move a stop left pending. A move
// whose groups cannot be opened now stays pending for the next start.
func Resume( manager *instances.Manager ) ( finished int , failed int , err error ) {
	running.Lock()
	defer running.Unlock()
	moves , err := models.ListGroupMoves( manager.Control() )
	if err != nil { return }
	for _ , move := range moves {
		if move.State != models.MovePending { continue }
		opened , open_err := open( manager , move.FromIID , move.ToIID )
		if open_err != nil {
			var refusal *Refusal
			if errors.As( open_err , &refusal ) && refusal.Status == statusNotFound {
				( &session{ control: manager.Control() } ).fail( move , open_err )
				failed++
			}
			continue
		}
		done , resume_err := opened.resume( move )
		opened.close()
		if resume_err != nil {
			err = errors.Join( err , fmt.Errorf( "move %d: %w" , move.ID , resume_err ) )
			continue
		}
		if done { finished++ } else { failed++ }
	}
	return
}

func ( session *session ) resume( move *models.GroupMove ) ( done bool , err error ) {
	from := models.MovedFrom{ IID: move.FromIID , ID: move.FromID }
	switch move.Kind {
	case models.MoveKindPerson:
		user , find_err := models.FindMovedUser( session.target , from )
		if find_err != nil {
			err = find_err
			return
		}
		if user == nil {
			session.fail( move , errors.New( "stopped before the account was copied; nothing changed" ) )
			return
		}
		if move.ToID == 0 {
			// Stopped before the parked memberships were journaled: the
			// source still has them, since it is only cleared after.
			if bundle , read_err := models.ReadUserBundle( session.source , move.FromID ); read_err == nil { move.Parked = bundle.Members }
			move.ToID = user.ID
			if err = models.SaveGroupMove( session.control , move ); err != nil { return }
		}
		_ , from_moves , parked_err := session.parkedFor( move.FromID )
		if parked_err != nil {
			err = parked_err
			return
		}
		if err = session.finishPerson( move , from_moves ); err != nil { return }
	case models.MoveKindApp:
		project , find_err := models.FindMovedProject( session.target , from )
		if find_err != nil {
			err = find_err
			return
		}
		if project == nil {
			session.fail( move , errors.New( "stopped before the app was copied; nothing changed" ) )
			return
		}
		if move.ToID == 0 {
			// Stopped before the parked memberships were journaled: the
			// source still has them, since it is only cleared after.
			if bundle , read_err := models.ReadProjectBundle( session.source , move.FromID ); read_err == nil {
				users , users_err := session.movedUsers()
				if users_err != nil {
					err = users_err
					return
				}
				_ , move.Parked = split( bundle , users )
			}
			move.ToID = project.ID
			if err = models.SaveGroupMove( session.control , move ); err != nil { return }
		}
		_ , from_moves , parked_err := session.parkedOn( move.FromID )
		if parked_err != nil {
			err = parked_err
			return
		}
		if err = session.finishApp( move , from_moves ); err != nil { return }
	default:
		session.fail( move , errors.New( "unknown kind of move" ) )
		return
	}
	done = true
	return
}
