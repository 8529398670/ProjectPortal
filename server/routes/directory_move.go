package routes

import (
	context "context"
	errors "errors"

	fiber "github.com/gofiber/fiber/v3"

	apidoc "projectportal/server/apidoc"
	db "projectportal/server/db"
	models "projectportal/server/models"
	portal "projectportal/server/portal"
	remote "projectportal/server/remote"
)

// Moving one app account, with what it made there, to the same app in
// another instance (webserver-spec AUTH-79 to AUTH-89, INST-42 to INST-46).
// The portal decides how:
//
//   - both instances' entries point at one app container (the same address)
//     and the portal holds that app's control key: the app moves it itself,
//     in process (account_move);
//   - otherwise, two containers: the portal streams the account's export
//     from one into an import in the other, never keeping the bundle, and
//     then deletes the source as moved (account_transfer).

const (
	movePathMove  = "move"
	movePathRelay = "relay"
)

type directoryMoveRequest struct {
	directoryAccountPath
	ToIID            string `json:"to_iid" jsonschema:"pattern=^[A-Za-z0-9_-]{12}$" jsonschema_description:"The instance to move the account into. It needs the same app in its catalog." error:"to_iid must be an instance id"`
	IntoRemoteUserID uint64 `json:"into_remote_user_id,omitempty" jsonschema:"minimum=0" jsonschema_description:"An account of the app in the target instance to merge into. Left out: the move makes a new one there."`
	OnNameClash      string `json:"on_name_clash,omitempty" jsonschema:"enum=,enum=suffix,enum=merge,enum=skip" jsonschema_description:"When a moved record's name is taken in the target: suffix (default) renames it, merge joins them where the app can, skip leaves it out." error:"on_name_clash must be suffix, merge or skip"`
	DryRun           bool   `json:"dry_run" jsonschema_description:"Say what would move, and change nothing."`
}

type directoryMoveReply struct {
	DryRun bool   `json:"dry_run"`
	Path   string `json:"path" jsonschema:"enum=move,enum=relay" jsonschema_description:"move: the app moved it inside one container. relay: the portal carried it between two."`
	// Previewed is false for a dry run between two containers into a new
	// account: there is no account to try the import on, so parts is empty.
	Previewed      bool                    `json:"previewed"`
	ToProjectID    uint64                  `json:"to_project_id" jsonschema_description:"The app in the target instance's catalog."`
	RemoteUserID   uint64                  `json:"remote_user_id" jsonschema_description:"The receiving account in the target app. 0 on a dry run that would make one."`
	Created        bool                    `json:"created"`
	SourceDeleted  bool                    `json:"source_deleted" jsonschema_description:"false after a move that could not delete the source: it is then in both places."`
	Parts          []remote.TransferPart   `json:"parts"`
	NotTransferred []remote.NotTransferred `json:"not_transferred"`
}

// moveDirectoryAccount moves an app account to another instance.
//
// @route("POST /api/owner/instances/{iid}/directory/{project_id}/accounts/{remote_user_id}/move", summary="Move an app account to another instance",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(400,404,409,424,503),
//     description="Moves the account, with what it made in the app, into the same app in another instance, then deletes it here. "
//         "What it owns alone moves; what it owns and shares is copied for it and stays with the others; what others own stays. "
//         "Inside one app container the app moves it itself (account_move, with the app's control key); between two, the portal relays its export into an import (account_transfer). "
//         "The app's owner, and the portal's own account, are refused.",
// )
func ( handlers *Handlers ) moveDirectoryAccount( c fiber.Ctx , in *directoryMoveRequest ) ( reply *directoryMoveReply , err error ) {
	if in.ToIID == in.IID { return nil , refuse( fiber.StatusBadRequest , "the account is already in that instance" ) }
	clash := in.OnNameClash
	if clash == "" { clash = remote.ClashSuffix }
	source , err := handlers.directoryAccountTarget( &in.directoryAccountPath )
	if err != nil { return }
	defer source.release()
	if refused := source.notOwner(); refused != nil { return nil , refused }
	if source.snapshot.Service() { return nil , refuse( fiber.StatusConflict , "a service account does not move" ).coded( apidoc.CodeConflict ) }
	to_store , to_release , err := handlers.acquireInstance( in.ToIID )
	if err != nil { return }
	defer to_release()
	to_project , err := sameAppIn( to_store , source.project )
	if err != nil { return }
	to_key , refused := handlers.adminKeyOf( to_project )
	if refused != nil { return nil , refused }

	ctx , cancel := context.WithTimeout( context.Background() , remote.TransferTimeout )
	defer cancel()
	reply = &directoryMoveReply{ DryRun: in.DryRun , Previewed: true , ToProjectID: to_project.ID }
	control , from_iid , to_iid := handlers.moveControlKey( c , source.project , to_project , source.key , to_key )
	if control != "" {
		reply.Path = movePathMove
		moved , move_err := remote.MoveAccount( ctx , source.project.BaseURL , control , from_iid , in.RemoteUserID , to_iid , in.IntoRemoteUserID , clash , in.DryRun )
		if move_err != nil { return nil , handlers.remoteRefusalIn( source.store , source.project , move_err , false ) }
		reply.RemoteUserID , reply.Created , reply.SourceDeleted = moved.UserID , moved.Created , moved.SourceDeleted
		reply.Parts , reply.NotTransferred = moved.Parts , moved.NotTransferred
	} else {
		reply.Path = movePathRelay
		if err = handlers.relayAccount( ctx , source , to_store , to_project , to_key , in , clash , reply ); err != nil { return }
	}
	if in.DryRun { return }

	if reply.SourceDeleted {
		if _ , err = models.ForgetRemoteAccount( source.store , source.project.ID , in.RemoteUserID ); err != nil { return }
		if err = models.ForgetAccount( source.store , source.account() ); err != nil { return }
	}
	// The new account shows in the target's Directory now, not at the next
	// scheduled refresh. A project it cannot reach keeps what it had.
	_ , _ = portal.SyncPeople( to_store , handlers.cfg().SecretKey )
	handlers.directoryAudit( c , "instance app account moved" , in.IID , source , fiber.Map{
		"to_instance": in.ToIID , "to_project_id": to_project.ID , "to_remote_user_id": reply.RemoteUserID ,
		"path": reply.Path , "created": reply.Created , "source_deleted": reply.SourceDeleted ,
	} )
	return
}

// sameAppIn is the entry in store's catalog for the app project points at:
// the same address, else (an app run in two containers) the same name.
func sameAppIn( store *db.Store , project *models.Project ) ( found *models.Project , err error ) {
	projects , err := models.ListProjects( store )
	if err != nil { return }
	for _ , candidate := range projects {
		if candidate.BaseURL == project.BaseURL { return candidate , nil }
	}
	for _ , candidate := range projects {
		if candidate.Name == project.Name { return candidate , nil }
	}
	err = refuse( fiber.StatusConflict , project.Name + " is not in that instance: add it there first" ).coded( apidoc.CodeConflict )
	return
}

// moveControlKey is the app's control key and both instance ids when the
// app can move the account itself: one container (one address), a control
// key the portal holds for it, and account_move. "" otherwise.
func ( handlers *Handlers ) moveControlKey( c fiber.Ctx , from *models.Project , to *models.Project , from_key string , to_key string ) ( control string , from_iid string , to_iid string ) {
	if from.BaseURL != to.BaseURL { return }
	from_iid , to_iid = remote.IIDOf( from_key ) , remote.IIDOf( to_key )
	if from_iid == "" || to_iid == "" || from_iid == to_iid { return "" , "" , "" }
	apps , err := models.ListControlApps( handlers.store( c ) )
	if err != nil { return "" , "" , "" }
	for _ , app := range apps {
		if app.BaseURL != from.BaseURL || app.ControlKey == "" { continue }
		if remote.Has( app.Capabilities , remote.CapAccountMove ) == false { continue }
		key , open_err := models.OpenRemoteKey( handlers.cfg().SecretKey , app.ControlKey )
		if open_err != nil { continue }
		return key , from_iid , to_iid
	}
	return "" , "" , ""
}

// relayAccount carries the account between two containers: a new account
// in the target (unless merging into one), the export streamed into its
// import, then the source deleted as moved. A new account the import
// refused is deleted again, so a failed relay leaves nothing behind.
func ( handlers *Handlers ) relayAccount( ctx context.Context , source *directoryTarget , to_store *db.Store , to_project *models.Project , to_key string , in *directoryMoveRequest , clash string , reply *directoryMoveReply ) ( err error ) {
	for _ , project := range []*models.Project{ source.project , to_project } {
		if remote.Has( project.Capabilities , remote.CapAccountTransfer ) == false {
			return refuse( fiber.StatusConflict , project.Name + " cannot move accounts yet: it needs the account-transfer upgrade" ).coded( apidoc.CodeConflict )
		}
	}
	into := in.IntoRemoteUserID
	if into == 0 && in.DryRun {
		reply.Previewed , reply.Parts , reply.NotTransferred = false , []remote.TransferPart{} , []remote.NotTransferred{}
		return
	}
	if into == 0 {
		link , create_err := remote.CreateUserAs( ctx , to_project.BaseURL , to_key , remote.NewAccount{ Name: source.snapshot.DisplayName , Role: source.snapshot.Role } )
		if create_err != nil { return handlers.remoteRefusalIn( to_store , to_project , create_err , true ) }
		into , reply.Created = link.RemoteUserID , true
	}
	moved , relay_err := remote.RelayAccount( ctx , source.project.BaseURL , source.key , in.RemoteUserID , to_project.BaseURL , to_key , into , clash , in.DryRun )
	if relay_err != nil {
		if reply.Created {
			cleanup , cancel := remoteContext()
			_ = remote.DeleteUser( cleanup , to_project.BaseURL , to_key , into )
			cancel()
		}
		var remote_err *remote.Error
		if errors.As( relay_err , &remote_err ) { return handlers.remoteRefusalIn( source.store , source.project , relay_err , false ) }
		return relay_err
	}
	reply.RemoteUserID , reply.Parts , reply.NotTransferred = into , moved.Parts , moved.NotTransferred
	if in.DryRun { return }
	reply.SourceDeleted = remote.DeleteMovedUser( ctx , source.project.BaseURL , source.key , in.RemoteUserID ) == nil
	return
}
