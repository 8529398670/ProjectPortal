package routes

import (
	context "context"
	errors "errors"
	strconv "strconv"
	time "time"

	fiber "github.com/gofiber/fiber/v3"

	logs "projectportal/server/logs"
	models "projectportal/server/models"
	portal "projectportal/server/portal"
	remote "projectportal/server/remote"
)

// An account deleted in the app itself, not through the portal, leaves a
// membership here pointing at nothing: every login link for it is a 404. The
// two ways in (Open, and Join after leaving) make the person a new account
// then, as joining does, and point the membership at it.

// memberLink is a login link for the account membership names, made with the
// portal's admin key. When that account is gone from the app, it is one for
// a new account, which membership then names; the caller stores it when
// replaced is true.
func ( handlers *Handlers ) memberLink( ctx context.Context , c fiber.Ctx , project *models.Project , key string , user *models.User , membership *models.Membership ) ( link *remote.Link , replaced bool , err error ) {
	link , err = remote.ReissueLogin( ctx , project.BaseURL , key , membership.RemoteUserID )
	if accountMissing( err ) == false { return }
	// Their time on the app was over: a new account would undo that.
	if membership.RemoteExpiresAt != nil && membership.RemoteExpiresAt.After( time.Now() ) == false { return }
	// An app that lacks the route answers 404 too, so the list has the say.
	found , list_err := portal.RemoteUser( ctx , project.BaseURL , key , membership.RemoteUserID )
	if list_err != nil || found != nil { return }

	// Never more than an ordinary account: an admin's role is given by an
	// admin, not by opening the app.
	role := remoteRoleUser
	if membership.RemoteRole == remoteRoleViewer { role = remoteRoleViewer }
	made , create_err := remote.CreateUserAs( ctx , project.BaseURL , key , remote.NewAccount{ Name: user.DisplayName , Role: role , ExpiresAt: membership.RemoteExpiresAt } )
	if create_err != nil { return nil , false , create_err }
	handlers.audit( c , logs.KindAdmin , "project account replaced" , fiber.Map{
		"project_id": project.ID , "user_id": user.ID , "lost_remote_user_id": membership.RemoteUserID , "remote_user_id": made.RemoteUserID ,
	} )
	membership.RemoteUserID , membership.RemoteName , membership.RemoteRole = made.RemoteUserID , user.DisplayName , role
	link , replaced , err = made , true , nil
	return
}

// accountMissing is whether an app's refusal may mean the account is gone.
func accountMissing( cause error ) ( result bool ) {
	var remote_err *remote.Error
	result = errors.As( cause , &remote_err ) && remote_err.Status == fiber.StatusNotFound
	return
}

// openLost is Open for a member whose account the app did not find: a link
// for the new account made in its place. The membership is read again under
// the lock, so a second press uses what the first one made.
func ( handlers *Handlers ) openLost( ctx context.Context , c fiber.Ctx , project *models.Project , key string , user *models.User ) ( link *remote.Link , err error ) {
	unlock , ok := handlers.lockJoin( c , user.ID , project.ID )
	if ok == false { return nil , refuse( fiber.StatusConflict , "already joining this project" ) }
	defer unlock()
	store := handlers.store( c )
	membership , err := models.GetMembership( store , user.ID , project.ID )
	if err != nil { return }
	lost := membership.RemoteUserID
	link , replaced , err := handlers.memberLink( ctx , c , project , key , user , membership )
	if err != nil || replaced == false { return }
	err = models.SyncRemoteAccount( store , project.ID , lost , func( stored *models.Membership ) {
		stored.RemoteUserID , stored.RemoteName , stored.RemoteRole = membership.RemoteUserID , membership.RemoteName , membership.RemoteRole
	} )
	return
}

// lockJoin keeps one person's account on one project from being made twice.
// ok is false when another request is at it; otherwise call unlock.
func ( handlers *Handlers ) lockJoin( c fiber.Ctx , user_id uint64 , project_id uint64 ) ( unlock func() , ok bool ) {
	lock_key := handlers.store( c ).Scope() + ":" + strconv.FormatUint( user_id , 10 ) + ":" + strconv.FormatUint( project_id , 10 )
	if _ , busy := joinLocks.LoadOrStore( lock_key , true ); busy { return }
	unlock , ok = func() { joinLocks.Delete( lock_key ) } , true
	return
}
