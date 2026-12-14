package routes

import (
	errors "errors"
	strings "strings"
	time "time"

	fiber "github.com/gofiber/fiber/v3"

	apidoc "projectportal/server/apidoc"
	db "projectportal/server/db"
	logs "projectportal/server/logs"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
)

// The owner's Directory screen acting on an app account in an instance: its
// role, expiry, switch, sessions, API keys, deletion, a new account for a
// person who has none there, and which person an account belongs to. Each
// goes through that instance's admin key for the app, as the instance's own
// Manage project screen does, and then corrects the instance's snapshot of
// the account so the Directory reads right before its next people-sync.

// directoryTarget is one app account in an instance, ready to act on. Call
// release when done.
type directoryTarget struct {
	store    *db.Store
	release  func()
	project  *models.Project
	snapshot *models.AccountSnapshot
	key      string
}

func ( target *directoryTarget ) account() ( account models.Account ) {
	account = target.snapshot.Account
	return
}

// directoryAccountTarget opens the instance, the app and the account as the
// last people-sync saw it. The portal's own service account there is refused.
func ( handlers *Handlers ) directoryAccountTarget( in *directoryAccountPath ) ( target *directoryTarget , err error ) {
	store , release , err := handlers.acquireInstance( in.IID )
	if err != nil { return }
	defer func() {
		if err != nil {
			release()
			target = nil
		}
	}()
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
		err = refuse( fiber.StatusConflict , "that is the portal's own service account: the portal does not act on it" ).coded( apidoc.CodeConflict )
		return
	}
	key , refused := handlers.adminKeyOf( project )
	if refused != nil { return nil , refused }
	target = &directoryTarget{ store: store , release: release , project: project , snapshot: snapshot , key: key }
	return
}

// notOwner refuses a change to the app's owner account: only the owner
// changes that, in the app.
func ( target *directoryTarget ) notOwner() ( refused error ) {
	if target.snapshot.Owner {
		refused = refuse( fiber.StatusConflict , "that is " + target.project.Name + "'s owner: change it in the app itself" ).coded( apidoc.CodeConflict )
	}
	return
}

func ( handlers *Handlers ) directoryAudit( c fiber.Ctx , message string , iid string , target *directoryTarget , detail fiber.Map ) {
	merged := fiber.Map{ "instance": iid , "project_id": target.project.ID , "remote_user_id": target.snapshot.Account.RemoteUserID }
	for name , value := range detail { merged[ name ] = value }
	handlers.audit( c , logs.KindAdmin , message , merged )
}

// --- role, expiry, switch, sessions ------------------------------------------

type directoryRoleRequest struct {
	directoryAccountPath
	Role string `json:"role" jsonschema:"enum=user,enum=viewer,enum=admin" jsonschema_description:"viewer needs an app with view-only accounts." error:"role must be admin, user or viewer"`
}

// setDirectoryRole changes an app account's role in an instance.
//
// @route("POST /api/owner/instances/{iid}/directory/{project_id}/accounts/{remote_user_id}/role", summary="Change an app account's role in an instance",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(400,403,404,409,424,503),
//     description="admin, user, or viewer (on an app that has view-only accounts), through the instance's key for the app. "
//         "The app's owner, and the portal's own account, are refused.",
// )
func ( handlers *Handlers ) setDirectoryRole( c fiber.Ctx , in *directoryRoleRequest ) ( reply *okReply , err error ) {
	if refused := adminRoleRefusal( c , in.Role ); refused != nil { return nil , refused }
	target , err := handlers.directoryAccountTarget( &in.directoryAccountPath )
	if err != nil { return }
	defer target.release()
	if refused := target.notOwner(); refused != nil { return nil , refused }
	if refused := handlers.roleAllowedIn( target.store , target.project , in.Role ); refused != nil { return nil , refused }
	ctx , cancel := remoteContext()
	defer cancel()
	if remote_err := remote.SetRole( ctx , target.project.BaseURL , target.key , in.RemoteUserID , in.Role ); remote_err != nil {
		return nil , handlers.remoteRefusalIn( target.store , target.project , remote_err , true )
	}
	if err = models.SyncRemoteAccount( target.store , target.project.ID , in.RemoteUserID , func( membership *models.Membership ) { membership.RemoteRole = in.Role } ); err != nil { return }
	if err = models.PatchSnapshot( target.store , target.account() , func( snapshot *models.AccountSnapshot ) { snapshot.Role = in.Role } ); err != nil { return }
	handlers.directoryAudit( c , "instance app account role changed" , in.IID , target , fiber.Map{ "role": in.Role } )
	reply = &okReply{ Ok: true }
	return
}

type directoryExpiryRequest struct {
	directoryAccountPath
	ExpiresInDays int `json:"expires_in_days" jsonschema:"minimum=0,maximum=3650" jsonschema_description:"Stops working this many days from now. 0: never." error:"expires_in_days must be 0-3650"`
}

// setDirectoryExpiry is when an app account in an instance stops working.
//
// @route("POST /api/owner/instances/{iid}/directory/{project_id}/accounts/{remote_user_id}/expiry", summary="Set when an app account in an instance expires",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,424,503),
//     description="The account stops working expires_in_days from now; 0 means never. Needs an app with accounts that expire.",
// )
func ( handlers *Handlers ) setDirectoryExpiry( c fiber.Ctx , in *directoryExpiryRequest ) ( reply *remoteExpiryReply , err error ) {
	target , err := handlers.directoryAccountTarget( &in.directoryAccountPath )
	if err != nil { return }
	defer target.release()
	if refused := target.notOwner(); refused != nil { return nil , refused }
	if refused := handlers.needsIn( target.store , target.project , remote.CapAccountExpiry ); refused != nil { return nil , refused }
	expires_at := expiryFrom( in.ExpiresInDays )
	ctx , cancel := remoteContext()
	defer cancel()
	if remote_err := remote.SetExpiry( ctx , target.project.BaseURL , target.key , in.RemoteUserID , expires_at ); remote_err != nil {
		return nil , handlers.remoteRefusalIn( target.store , target.project , remote_err , true )
	}
	if err = models.SyncRemoteAccount( target.store , target.project.ID , in.RemoteUserID , func( membership *models.Membership ) { membership.RemoteExpiresAt = expires_at } ); err != nil { return }
	if err = models.PatchSnapshot( target.store , target.account() , func( snapshot *models.AccountSnapshot ) { snapshot.Expired = false } ); err != nil { return }
	handlers.directoryAudit( c , "instance app account expiry set" , in.IID , target , fiber.Map{ "expires_in_days": in.ExpiresInDays } )
	reply = &remoteExpiryReply{ Ok: true , ExpiresAt: expires_at }
	return
}

type directoryDisabledRequest struct {
	directoryAccountPath
	Disabled bool `json:"disabled" jsonschema_description:"true switches the account off there and ends its sessions; false switches it back on."`
}

// setDirectoryDisabled switches an app account in an instance off, or on.
//
// @route("POST /api/owner/instances/{iid}/directory/{project_id}/accounts/{remote_user_id}/disabled", summary="Switch an app account in an instance off or on",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,424,503),
//     description="disabled true stops the account signing in there, and ends its sessions.",
// )
func ( handlers *Handlers ) setDirectoryDisabled( c fiber.Ctx , in *directoryDisabledRequest ) ( reply *okReply , err error ) {
	target , err := handlers.directoryAccountTarget( &in.directoryAccountPath )
	if err != nil { return }
	defer target.release()
	if refused := target.notOwner(); refused != nil { return nil , refused }
	ctx , cancel := remoteContext()
	defer cancel()
	if remote_err := remote.SetDisabled( ctx , target.project.BaseURL , target.key , in.RemoteUserID , in.Disabled ); remote_err != nil {
		return nil , handlers.remoteRefusalIn( target.store , target.project , remote_err , true )
	}
	err = models.PatchSnapshot( target.store , target.account() , func( snapshot *models.AccountSnapshot ) {
		snapshot.Disabled = in.Disabled
		if in.Disabled && snapshot.Devices != nil { snapshot.Devices = []models.Device{} }
	} )
	if err != nil { return }
	handlers.directoryAudit( c , "instance app account disabled changed" , in.IID , target , fiber.Map{ "disabled": in.Disabled } )
	reply = &okReply{ Ok: true }
	return
}

// revokeDirectoryAccess signs an app account in an instance out everywhere.
//
// @route("POST /api/owner/instances/{iid}/directory/{project_id}/accounts/{remote_user_id}/revoke-access", summary="Sign an app account in an instance out everywhere",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,424,503),
//     description="End every session, login link and API key the account has there. It stays switched on; a new login link signs it back in.",
// )
func ( handlers *Handlers ) revokeDirectoryAccess( c fiber.Ctx , in *directoryAccountPath ) ( reply *okReply , err error ) {
	target , err := handlers.directoryAccountTarget( in )
	if err != nil { return }
	defer target.release()
	if refused := target.notOwner(); refused != nil { return nil , refused }
	ctx , cancel := remoteContext()
	defer cancel()
	if remote_err := remote.RevokeAccess( ctx , target.project.BaseURL , target.key , in.RemoteUserID ); remote_err != nil {
		return nil , handlers.remoteRefusalIn( target.store , target.project , remote_err , true )
	}
	err = models.PatchSnapshot( target.store , target.account() , func( snapshot *models.AccountSnapshot ) {
		if snapshot.Devices != nil { snapshot.Devices = []models.Device{} }
	} )
	if err != nil { return }
	handlers.directoryAudit( c , "instance app account access revoked" , in.IID , target , nil )
	reply = &okReply{ Ok: true }
	return
}

// deleteDirectoryAccount deletes an app account in an instance for good.
//
// @route("POST /api/owner/instances/{iid}/directory/{project_id}/accounts/{remote_user_id}/delete", summary="Delete an app account in an instance",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,424,503),
//     description="Delete the account in the app itself, with everything it held there, and forget it in the instance. It cannot be undone.",
// )
func ( handlers *Handlers ) deleteDirectoryAccount( c fiber.Ctx , in *directoryAccountPath ) ( reply *okReply , err error ) {
	target , err := handlers.directoryAccountTarget( in )
	if err != nil { return }
	defer target.release()
	if refused := target.notOwner(); refused != nil { return nil , refused }
	ctx , cancel := remoteContext()
	defer cancel()
	if remote_err := remote.DeleteUser( ctx , target.project.BaseURL , target.key , in.RemoteUserID ); remote_err != nil {
		return nil , handlers.remoteRefusalIn( target.store , target.project , remote_err , true )
	}
	if _ , err = models.ForgetRemoteAccount( target.store , target.project.ID , in.RemoteUserID ); err != nil { return }
	if err = models.ForgetAccount( target.store , target.account() ); err != nil { return }
	handlers.directoryAudit( c , "instance app account deleted" , in.IID , target , nil )
	reply = &okReply{ Ok: true }
	return
}

// --- API keys ------------------------------------------------------------------

// directoryKeys is an app account's API keys in an instance.
//
// @route("GET /api/owner/instances/{iid}/directory/{project_id}/accounts/{remote_user_id}/keys", summary="An app account's API keys in an instance",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,424,503),
//     description="The account's API keys there, never their secrets. Needs an app where the portal's key may make keys.",
// )
func ( handlers *Handlers ) directoryKeys( c fiber.Ctx , in *directoryAccountPath ) ( reply *remoteKeysReply , err error ) {
	target , err := handlers.directoryAccountTarget( in )
	if err != nil { return }
	defer target.release()
	if refused := handlers.needsMintingIn( target.store , target.project ); refused != nil { return nil , refused }
	ctx , cancel := remoteContext()
	defer cancel()
	keys , remote_err := remote.ListUserKeys( ctx , target.project.BaseURL , target.key , in.RemoteUserID )
	if remote_err != nil { return nil , handlers.remoteRefusalIn( target.store , target.project , remote_err , true ) }
	if keys == nil { keys = []remote.Key{} }
	reply = &remoteKeysReply{ Keys: keys }
	return
}

type directoryKeyPath struct {
	directoryAccountPath
	KeyID string `json:"key_id" path:"key_id" jsonschema:"minLength=1,maxLength=100" jsonschema_description:"The key's id, from the account's keys." error:"invalid key id"`
}

// revokeDirectoryKey stops one of an app account's API keys in an instance.
//
// @route("POST /api/owner/instances/{iid}/directory/{project_id}/accounts/{remote_user_id}/keys/{key_id}/revoke", summary="Revoke an app account's API key in an instance",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,424,503),
//     description="The key stops working there now, and so does every key it made.",
// )
func ( handlers *Handlers ) revokeDirectoryKey( c fiber.Ctx , in *directoryKeyPath ) ( reply *okReply , err error ) {
	target , err := handlers.directoryAccountTarget( &in.directoryAccountPath )
	if err != nil { return }
	defer target.release()
	if refused := handlers.needsMintingIn( target.store , target.project ); refused != nil { return nil , refused }
	ctx , cancel := remoteContext()
	defer cancel()
	if remote_err := remote.RevokeKey( ctx , target.project.BaseURL , target.key , in.KeyID ); remote_err != nil {
		return nil , handlers.remoteRefusalIn( target.store , target.project , remote_err , true )
	}
	handlers.directoryAudit( c , "instance app api key revoked" , in.IID , target , fiber.Map{ "key_id": in.KeyID } )
	reply = &okReply{ Ok: true }
	return
}

// --- a new account for a person -----------------------------------------------

type directoryProjectPath struct {
	instancePath
	ProjectID uint64 `json:"project_id" path:"project_id" jsonschema:"minimum=1" jsonschema_description:"The app, in the instance's catalog."`
}

type directoryCreateRequest struct {
	directoryProjectPath
	PersonID uint64 `json:"person_id" jsonschema:"minimum=1" jsonschema_description:"The person in the instance the account is for: it is named after them and placed with them." error:"invalid person id"`
	Role     string `json:"role" jsonschema:"enum=user,enum=viewer,enum=admin" jsonschema_description:"viewer needs an app with view-only accounts." error:"role must be admin, user or viewer"`
}

// createDirectoryAccount makes an account on an app in an instance for one
// of the instance's people who has none there, and answers its login link to
// hand to them.
//
// @route("POST /api/owner/instances/{iid}/directory/{project_id}/accounts", summary="Make an app account in an instance for a person",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], status=201, errors=(400,403,404,409,424,503),
//     description="An account on the app, named after the person and placed with them, and its login link: it works once, for 15 minutes. "
//         "Hand it to the person; it is a credential.",
// )
func ( handlers *Handlers ) createDirectoryAccount( c fiber.Ctx , in *directoryCreateRequest ) ( reply *createdRemoteUserReply , err error ) {
	role := strings.TrimSpace( in.Role )
	if role == "" { role = remoteRoleUser }
	if refused := adminRoleRefusal( c , role ); refused != nil { return nil , refused }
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
	person := book.People[ in.PersonID ]
	if person == nil {
		err = refuse( fiber.StatusNotFound , "no such person in this instance" )
		return
	}
	for _ , account := range book.AccountsOf( person.ID ) {
		if account.ProjectID == project.ID {
			err = refuse( fiber.StatusConflict , person.DisplayName + " already has an account on " + project.Name ).coded( apidoc.CodeConflict )
			return
		}
	}
	if refused := handlers.roleAllowedIn( store , project , role ); refused != nil { return nil , refused }
	key , refused := handlers.adminKeyOf( project )
	if refused != nil { return nil , refused }
	ctx , cancel := remoteContext()
	defer cancel()
	link , remote_err := remote.CreateUserAs( ctx , project.BaseURL , key , remote.NewAccount{ Name: person.DisplayName , Role: role } )
	if remote_err != nil { return nil , handlers.remoteRefusalIn( store , project , remote_err , true ) }
	account := models.Account{ ProjectID: project.ID , RemoteUserID: link.RemoteUserID }
	snapshot := models.AccountSnapshot{ Account: account , DisplayName: person.DisplayName , Role: role , Kind: models.KindPerson , SyncedAt: time.Now().UTC() }
	if err = models.PutSnapshot( store , snapshot ); err != nil { return }
	seat_id , err := models.OwnerID( store )
	if err != nil { return }
	if _ , err = models.LinkAccounts( store , seat_id , person.ID , []models.Account{ account } ); err != nil { return }
	handlers.audit( c , logs.KindAdmin , "instance app account made" , fiber.Map{
		"instance": in.IID , "project_id": project.ID , "remote_user_id": link.RemoteUserID , "person_id": person.ID , "role": role ,
	} )
	reply = &createdRemoteUserReply{ RemoteUserID: link.RemoteUserID , LoginURL: link.URL }
	return
}

// --- placing an account with a person -------------------------------------------

type directoryPlaceRequest struct {
	instancePath
	ProjectID    uint64 `json:"project_id" jsonschema:"minimum=0" jsonschema_description:"The app, or 0 for one of the instance's own accounts."`
	RemoteUserID uint64 `json:"remote_user_id" jsonschema:"minimum=1" jsonschema_description:"The account's id there."`
	PersonID     uint64 `json:"person_id,omitempty" jsonschema:"minimum=0" jsonschema_description:"Place it with this person. 0 with new_name: a new person."`
	NewName      string `json:"new_name,omitempty" jsonschema:"maxLength=80" jsonschema_description:"With person_id 0: the new person's name."`
}

type directoryPlaceReply struct {
	Person *models.Person `json:"person"`
}

// placeDirectoryAccount puts an account in an instance with one of its
// people, or a new one, taking it off whoever it was with.
//
// @route("POST /api/owner/instances/{iid}/directory/place", summary="Place an account in an instance with a person",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(400,404,409,503),
//     description="The account now counts as that person's, on the instance's People screen too. With person_id 0 and new_name, "
//         "a new person is made for it. Service accounts belong to nobody and are refused.",
// )
func ( handlers *Handlers ) placeDirectoryAccount( c fiber.Ctx , in *directoryPlaceRequest ) ( reply *directoryPlaceReply , err error ) {
	name := strings.TrimSpace( in.NewName )
	if in.PersonID == 0 && name == "" {
		err = refuse( fiber.StatusBadRequest , "choose a person, or give a new one's name" )
		return
	}
	store , release , err := handlers.acquireInstance( in.IID )
	if err != nil { return }
	defer release()
	account := models.Account{ ProjectID: in.ProjectID , RemoteUserID: in.RemoteUserID }
	book , err := models.ReadPeople( store )
	if err != nil { return }
	if book.Snapshots[ account.Key() ] == nil {
		err = refuse( fiber.StatusNotFound , "that account was not there at the last refresh" )
		return
	}
	if in.PersonID != 0 && book.People[ in.PersonID ] == nil {
		err = refuse( fiber.StatusNotFound , "no such person in this instance" )
		return
	}
	if link := book.Links[ account.Key() ]; link != nil {
		if link.PersonID == in.PersonID {
			reply = &directoryPlaceReply{ Person: book.People[ in.PersonID ] }
			return
		}
		// Off its old person first: linking would otherwise merge the two.
		if err = models.UnlinkAccount( store , account ); err != nil { return }
	}
	seat_id , err := models.OwnerID( store )
	if err != nil { return }
	person , link_err := models.LinkAccounts( store , seat_id , in.PersonID , []models.Account{ account } )
	if link_err != nil { return nil , peopleRefusal( link_err ) }
	if in.PersonID == 0 {
		if person , link_err = models.EditPerson( store , person.ID , name , person.Notes ); link_err != nil { return nil , peopleRefusal( link_err ) }
	}
	handlers.audit( c , logs.KindAdmin , "instance account placed with a person" , fiber.Map{
		"instance": in.IID , "project_id": in.ProjectID , "remote_user_id": in.RemoteUserID , "person_id": person.ID ,
	} )
	reply = &directoryPlaceReply{ Person: person }
	return
}
