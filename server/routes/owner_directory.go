package routes

import (
	errors "errors"
	log "log"
	sync "sync"

	fiber "github.com/gofiber/fiber/v3"

	apidoc "projectportal/server/apidoc"
	db "projectportal/server/db"
	logs "projectportal/server/logs"
	models "projectportal/server/models"
	portal "projectportal/server/portal"
	remote "projectportal/server/remote"
)

// The owner's Directory screen: refreshing one instance's people-sync now,
// and signing in to an app as one of that instance's accounts there.

// directorySyncs holds the instances with a Directory refresh running, so a
// second click waits for the first rather than calling every app twice.
var directorySyncs sync.Map

func directorySyncing( iid string ) ( running bool ) {
	_ , running = directorySyncs.Load( iid )
	return
}

// syncInstanceDirectory runs people-sync for one instance now.
//
// @route("POST /api/owner/instances/{iid}/directory/sync", summary="Refresh an instance's app accounts now",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], status=202, errors=(404,409,503),
//     description="Start people-sync for one instance in the background: every app's accounts, and the instance's own. "
//         "Read the directory again for the result; its syncing field is true until it finishes. 409 when one is already running.",
// )
func ( handlers *Handlers ) syncInstanceDirectory( c fiber.Ctx , in *instancePath ) ( reply *okReply , err error ) {
	store , release , err := handlers.acquireInstance( in.IID )
	if err != nil { return }
	if _ , running := directorySyncs.LoadOrStore( in.IID , true ); running {
		release()
		err = refuse( fiber.StatusConflict , "this instance is already being refreshed" )
		return
	}
	secret_key := handlers.cfg().SecretKey
	go func() {
		defer directorySyncs.Delete( in.IID )
		defer release()
		if _ , sync_err := portal.SyncPeople( store , secret_key ); sync_err != nil {
			log.Printf( "directory refresh of instance %s: %v" , in.IID , sync_err )
		}
	}()
	handlers.audit( c , logs.KindAdmin , "instance directory refreshed" , fiber.Map{ "instance": in.IID } )
	reply = &okReply{ Ok: true }
	return
}

type directoryAccountPath struct {
	instancePath
	ProjectID    uint64 `json:"project_id" path:"project_id" jsonschema:"minimum=1" jsonschema_description:"The app, in the instance's catalog."`
	RemoteUserID uint64 `json:"remote_user_id" path:"remote_user_id" jsonschema:"minimum=1" jsonschema_description:"The account's id in the app."`
}

// signInAsAccount is a one-time login link for one account of an app in an
// instance, made with that instance's admin key for the app. The app's
// owner is signed in through owner_sign_in; the portal's own service
// account never is.
//
// @route("POST /api/owner/instances/{iid}/directory/{project_id}/accounts/{remote_user_id}/login", summary="Sign in to an app as one of its accounts",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,424,503),
//     description="A fresh login link for an account of an app in an instance: it works once, for 15 minutes, and "
//         "replaces any unused link that account had. Its sessions elsewhere are untouched. 409 for the portal's own "
//         "service account, or an owner the app cannot sign in from the portal; 424 when the app refused, with what it said.",
// )
func ( handlers *Handlers ) signInAsAccount( c fiber.Ctx , in *directoryAccountPath ) ( reply *projectLinkReply , err error ) {
	store , release , err := handlers.acquireInstance( in.IID )
	if err != nil { return }
	defer release()
	project , get_err := models.GetProject( store , in.ProjectID )
	if errors.Is( get_err , db.ErrNotFound ) {
		err = refuse( fiber.StatusNotFound , "no such app in this instance" )
		return
	}
	if get_err != nil { return nil , get_err }
	book , err := models.ReadPeople( store )
	if err != nil { return }
	snapshot := book.Snapshots[ models.Account{ ProjectID: in.ProjectID , RemoteUserID: in.RemoteUserID }.Key() ]
	if snapshot == nil {
		err = refuse( fiber.StatusNotFound , "that account was not there at the last refresh" )
		return
	}
	if snapshot.Portal {
		err = refuse( fiber.StatusConflict , "that is the portal's own service account: it has no sign-in" ).coded( apidoc.CodeConflict )
		return
	}
	key , refused := handlers.adminKeyOf( project )
	if refused != nil { return nil , refused }
	ctx , cancel := remoteContext()
	defer cancel()
	var link *remote.Link
	var remote_err error
	if snapshot.Owner {
		if remote.Has( project.Capabilities , remote.CapOwnerSignIn ) == false {
			err = ownerSignInOff( project , "" )
			return
		}
		link , remote_err = remote.OwnerLoginLink( ctx , project.BaseURL , key )
	} else {
		link , remote_err = remote.ReissueLogin( ctx , project.BaseURL , key , in.RemoteUserID )
	}
	if remote_err != nil {
		var said *remote.Error
		if errors.As( remote_err , &said ) == false { return nil , remote_err }
		if said.Code == remote.CodeInstanceOffline {
			err = refuse( fiber.StatusServiceUnavailable , project.Name + ": " + said.Message ).coded( apidoc.CodeInstanceOffline )
			return
		}
		err = refuse( fiber.StatusFailedDependency , project.Name + ": " + said.Message )
		return
	}
	handlers.audit( c , logs.KindAuth , "signed in to an app as one of its accounts" , fiber.Map{ "instance": in.IID , "project_id": project.ID , "remote_user_id": in.RemoteUserID } )
	reply = &projectLinkReply{ ProjectID: project.ID , LoginURL: link.URL }
	return
}

type directoryUserPath struct {
	instancePath
	UserID uint64 `json:"user_id" path:"user_id" jsonschema:"minimum=1" jsonschema_description:"The account, in the instance."`
}

// signInAsPortalUser is a one-time login link for one of an instance's own
// accounts, made as that instance's seat (the owner). The seat itself and
// service accounts never get one.
//
// @route("POST /api/owner/instances/{iid}/directory/users/{user_id}/login", summary="Sign in to an instance as one of its accounts",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(403,404,409,503),
//     description="A fresh login link for an account of an instance: it works once, for 15 minutes, and replaces any "
//         "unused link that account had. Its sessions elsewhere are untouched. Opening it in a browser signed in here "
//         "signs that browser out of the owner's session first.",
// )
func ( handlers *Handlers ) signInAsPortalUser( c fiber.Ctx , in *directoryUserPath ) ( reply *projectLinkReply , err error ) {
	store , release , err := handlers.acquireInstance( in.IID )
	if err != nil { return }
	defer release()
	seat_id , err := models.OwnerID( store )
	if err != nil { return }
	if in.UserID == seat_id {
		err = refuse( fiber.StatusConflict , "that is the instance's owner seat: open it from the Instances screen" ).coded( apidoc.CodeConflict )
		return
	}
	options := models.OnceLink( models.KeyLoginLinkTTL )
	options.ActorID = seat_id
	credential , _ , token_err := models.IssueLoginLink( store , in.UserID , options )
	if refused := actOnRefusal( token_err , "make a login link for" ); refused != nil { return nil , refused }
	handlers.audit( c , logs.KindAuth , "signed in to an instance as one of its accounts" , fiber.Map{ "instance": in.IID , "user_id": in.UserID } )
	reply = &projectLinkReply{ LoginURL: "/login/" + credential }
	return
}
