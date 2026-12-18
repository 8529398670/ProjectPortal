package routes

import (
	bufio "bufio"
	errors "errors"
	fs "io/fs"
	log "log"
	filepath "path/filepath"
	sort "sort"
	strings "strings"
	time "time"

	fiber "github.com/gofiber/fiber/v3"

	apidoc "projectportal/server/apidoc"
	backup "projectportal/server/backup"
	db "projectportal/server/db"
	disk "projectportal/server/disk"
	instances "projectportal/server/instances"
	logs "projectportal/server/logs"
	models "projectportal/server/models"
	portal "projectportal/server/portal"
	remote "projectportal/server/remote"
	security "projectportal/server/security"
)

// The owner's Instances screen (spec 14-instances.md). Every route here but
// one is the control owner's: RequireControl answers 404 to anyone else,
// the seat of an instance included, so nothing inside an instance can learn
// that another exists. A control key (ProjectPortal's, INST-33) may also
// list, create and rename instances and appoint their instance admins. The
// one exception, POST /api/owner/control, is the seat's way back to control.

// handOffTTL is how long a hand-off link lives: the page follows it at once.
const handOffTTL = 60 * time.Second

// defaultAdminName is the first instance admin's name when none is given.
const defaultAdminName = "Instance admin"

type instanceRow struct {
	instances.Instance
	// Accounts is how many accounts the instance has, its seat left out.
	// Null for an instance that is not active.
	Accounts *int `json:"accounts" jsonschema_description:"Accounts in the instance, its owner seat left out. null when it is not active."`
}

func ( instanceRow ) APIName() ( name string ) { name = "Instance"; return }

type instancesReply struct {
	Instances []instanceRow `json:"instances"`
	// LegacyCredentials is true while links, keys and cookies from before
	// instances still work in the instance they were moved into.
	LegacyCredentials bool   `json:"legacy_credentials" jsonschema_description:"Links, keys and browsers from before instances still work in the instance they were moved into."`
	LegacyInstance    string `json:"legacy_instance,omitempty" jsonschema_description:"The instance they work in."`
	LegacyUsed        *int   `json:"legacy_used_30d,omitempty" jsonschema_description:"How many of them were used in the last 30 days: sessions, keys and links, each counted once. Only while they still work."`
}

// listInstances answers every instance. Besides the owner's session, a
// control key may call it (spec INST-33).
//
// @route("GET /api/owner/instances", summary="Every instance",
//     tag="Instances", role=ADMIN, use=[handlers.Guard.RequireControl, handlers.Guard.RequireOwnerOrControlKey], errors=(404,),
//     description="Every instance, for the owner's session in control, or a service account's admin key in control (ProjectPortal's).",
//     mcp_http="For ProjectPortal's control key, which calls the HTTP API; an MCP connection works inside one instance.",
// )
func ( handlers *Handlers ) listInstances( c fiber.Ctx , in *apidoc.None ) ( reply *instancesReply , err error ) {
	reply = &instancesReply{ Instances: []instanceRow{} }
	for _ , instance := range handlers.Instances.List() {
		row := instanceRow{ Instance: instance }
		if instance.Active() {
			if store , release , acquire_err := handlers.Instances.Acquire( instance.IID ); acquire_err == nil {
				if users , list_err := models.ListUsers( store ); list_err == nil {
					count := 0
					for _ , user := range users {
						if user.IsSeat() == false { count += 1 }
					}
					row.Accounts = &count
				}
				release()
			}
		}
		reply.Instances = append( reply.Instances , row )
	}
	reply.LegacyInstance , reply.LegacyCredentials = handlers.Instances.Legacy()
	if reply.LegacyCredentials == false { reply.LegacyInstance = "" }
	if reply.LegacyCredentials {
		used := handlers.Instances.LegacyUsed()
		reply.LegacyUsed = &used
	}
	return
}

type createInstanceRequest struct {
	Name      string `json:"name" jsonschema:"minLength=1,maxLength=80" jsonschema_description:"The instance's name. Only the owner sees it."`
	AdminName string `json:"admin_name,omitempty" jsonschema:"maxLength=80" jsonschema_description:"Name of its first instance admin. Defaults to Instance admin."`
}

type createdInstanceReply struct {
	IID string `json:"iid"`
	// The first instance admin's login link, to hand to them.
	AdminUserID uint64 `json:"admin_user_id"`
	loginLinkReply
	PortalKey *newAPIKeyReply `json:"portal_key,omitempty" jsonschema_description:"Only when a control key made the instance: an admin key, shown only now, for a service account of the same name inside it."`
}

// createInstance makes an instance: its database, its seat, and its first
// instance admin with a login link to hand over (INST-35). A second instance
// needs two-factor on for the owner first (INST-23). A control key may call
// it too, and then also gets a key for a service account of its own inside
// the new instance (INST-33).
//
// @route("POST /api/owner/instances", summary="Create an instance",
//     tag="Instances", role=ADMIN, use=[handlers.Guard.RequireControl, handlers.Guard.RequireOwnerOrControlKey], status=201, errors=(403, 404),
//     description="Makes an instance and its first instance admin, and answers that admin's one-use login link. "
//         "For the owner's session in control, or a service account's admin key in control (ProjectPortal's); "
//         "a key also gets portal_key, an admin key for a service account of the same name inside the new instance, "
//         "lasting as long as the calling key.",
//     mcp_http="For ProjectPortal's control key, which calls the HTTP API; an MCP connection works inside one instance.",
// )
func ( handlers *Handlers ) createInstance( c fiber.Ctx , in *createInstanceRequest ) ( reply *createdInstanceReply , err error ) {
	if refused := keyBornRefusal( c ); refused != nil {
		err = refused
		return
	}
	admin_name := in.AdminName
	if admin_name == "" { admin_name = defaultAdminName }
	if models.ValidDisplayName( admin_name ) == false {
		err = refuse( fiber.StatusBadRequest , "admin_name must be 1-80 characters" )
		return
	}
	if handlers.cfg().Instances.OwnerTwoFactorRequired && len( handlers.Instances.List() ) > 0 && handlers.controlOwnerTwoFactorOn( c ) == false {
		err = refuse( fiber.StatusForbidden , "turn two-factor sign-in on for your account before making a second instance" + handlers.twoFactorOffHint() ).coded( apidoc.CodeTwoFactorNeeded )
		return
	}
	instance , create_err := handlers.Instances.Create( in.Name )
	if errors.Is( create_err , instances.ErrBadName ) {
		err = refuse( fiber.StatusBadRequest , create_err.Error() )
		return
	}
	if create_err != nil {
		err = create_err
		return
	}
	store , release , err := handlers.Instances.Acquire( instance.IID )
	if err != nil { return }
	defer release()
	admin , err := models.CreateUser( store , admin_name , models.RoleAdmin )
	if err != nil { return }
	if _ , err = models.SetUserRole( store , admin.ID , 0 , models.RoleInstanceAdmin ); err != nil { return }
	credential , info , err := models.IssueLoginLink( store , admin.ID , models.OnceLink( handlers.cfg().LoginTokenTTL ) )
	if err != nil { return }
	detail := fiber.Map{ "instance": instance.IID , "name": instance.Name }
	reply = &createdInstanceReply{ IID: instance.IID , AdminUserID: admin.ID , loginLinkReply: newLoginLinkReply( credential , info ) }
	if security.IsControlKey( c ) {
		if reply.PortalKey , err = portalKeyIn( c , store ); err != nil { return }
		detail[ "portal_key_id" ] = reply.PortalKey.ID
	}
	handlers.audit( c , logs.KindAdmin , "instance created" , detail )
	return
}

// portalKeyIn gives the calling control key's service account a twin inside
// a new instance: a service account of the same name, with one admin key that
// may make keys and expires with the calling key (a year when that one never
// does). The portal works in the instance through it, as before instances
// (spec INST-33). It is marked as made by control: it starts with
// owner_sign_in on, and may reissue the instance admins' login links
// (instance_admin_sign_in, INST-26).
func portalKeyIn( c fiber.Ctx , store *db.Store ) ( reply *newAPIKeyReply , err error ) {
	caller := security.ActorFrom( c )
	ttl := 365 * 24 * time.Hour
	if caller.APIKey.ExpiresAt != nil { ttl = time.Until( *caller.APIKey.ExpiresAt ) }
	credential , key , user , err := models.ConnectPortalFromControl( store , caller.User.DisplayName , ttl )
	if err != nil { return }
	reply = &newAPIKeyReply{ apiKeyRow: newAPIKeyRow( key , user.DisplayName ) , Credential: credential }
	return
}

// controlOwnerTwoFactorOn says whether the control owner has two-factor
// sign-in on (INST-23): the caller is either that owner or a control key.
func ( handlers *Handlers ) controlOwnerTwoFactorOn( c fiber.Ctx ) ( on bool ) {
	store := handlers.store( c )
	owner_id , err := models.OwnerID( store )
	if err != nil || owner_id == 0 { return }
	owner , err := models.GetUser( store , owner_id )
	on = err == nil && owner != nil && owner.TwoFactorOn()
	return
}


type instancePath struct {
	IID string `json:"iid" path:"iid" jsonschema:"pattern=^[A-Za-z0-9_-]{12}$" jsonschema_description:"The instance's id."`
}

type renameInstanceRequest struct {
	instancePath
	Name string `json:"name" jsonschema:"minLength=1,maxLength=80"`
}

// instanceRefusal is the answer for a registry error.
func instanceRefusal( cause error ) ( err error ) {
	switch {
	case errors.Is( cause , instances.ErrUnknown ):
		err = refuse( fiber.StatusNotFound , "no such instance" ).coded( apidoc.CodeNotFound )
	case errors.Is( cause , instances.ErrPurged ):
		err = refuse( fiber.StatusGone , "this instance was deleted for good" ).coded( apidoc.CodeInstancePurged )
	case errors.Is( cause , instances.ErrNotArchived ):
		err = refuse( fiber.StatusConflict , cause.Error() ).coded( apidoc.CodeConflict )
	case errors.Is( cause , instances.ErrBadName ):
		err = refuse( fiber.StatusBadRequest , cause.Error() )
	default:
		err = cause
	}
	return
}

// renameInstance renames an instance. Besides the owner's session, a control
// key may call it: ProjectPortal renames an app instance it moved to another
// group after that group (INST-33).
//
// @route("POST /api/owner/instances/{iid}/rename", summary="Rename an instance",
//     tag="Instances", role=ADMIN, use=[handlers.Guard.RequireControl, handlers.Guard.RequireOwnerOrControlKey], errors=(404,410),
//     description="Renames an instance. For the owner's session in control, or a service account's admin key in control (ProjectPortal's).",
//     mcp_http="For ProjectPortal's control key, which calls the HTTP API; an MCP connection works inside one instance.",
// )
func ( handlers *Handlers ) renameInstance( c fiber.Ctx , in *renameInstanceRequest ) ( reply *okReply , err error ) {
	if change_err := handlers.Instances.Rename( in.IID , in.Name ); change_err != nil {
		err = instanceRefusal( change_err )
		return
	}
	detail := fiber.Map{ "instance": in.IID , "name": in.Name }
	// A group has one name: its instance in each app follows the portal's.
	if synced , sync_err := portal.SyncNames( handlers.Instances , handlers.cfg().SecretKey , []string{ in.IID } , false ); sync_err == nil {
		renamed , failed := []string{} , []string{}
		for _ , row := range synced {
			if row.Renamed { renamed = append( renamed , row.App ) }
			if row.Error != "" { failed = append( failed , row.App + ": " + row.Error ) }
		}
		detail[ "apps_renamed" ] , detail[ "apps_failed" ] = renamed , failed
	} else {
		detail[ "apps_failed" ] = sync_err.Error()
	}
	handlers.audit( c , logs.KindAdmin , "instance renamed" , detail )
	reply = &okReply{ Ok: true }
	return
}

// archiveInstance shuts an instance at once: every credential in it stops
// working, and its jobs stop. It can be restored for
// instances.purge_after_days, after which its files are deleted (INST-34).
//
// @route("POST /api/owner/instances/{iid}/archive", summary="Archive an instance",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,410),
// )
func ( handlers *Handlers ) archiveInstance( c fiber.Ctx , in *instancePath ) ( reply *okReply , err error ) {
	if change_err := handlers.Instances.Archive( in.IID ); change_err != nil {
		err = instanceRefusal( change_err )
		return
	}
	handlers.Logs.Drop( in.IID )
	handlers.audit( c , logs.KindAdmin , "instance archived" , fiber.Map{ "instance": in.IID } )
	reply = &okReply{ Ok: true }
	return
}

// @route("POST /api/owner/instances/{iid}/restore", summary="Bring an archived instance back",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,410),
// )
func ( handlers *Handlers ) restoreInstance( c fiber.Ctx , in *instancePath ) ( reply *okReply , err error ) {
	if change_err := handlers.Instances.Restore( in.IID ); change_err != nil {
		err = instanceRefusal( change_err )
		return
	}
	handlers.audit( c , logs.KindAdmin , "instance restored" , fiber.Map{ "instance": in.IID } )
	reply = &okReply{ Ok: true }
	return
}

type instanceLimitsRequest struct {
	instancePath
	instances.Limits
}

// @route("POST /api/owner/instances/{iid}/limits", summary="Set an instance's limits",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,410),
// )
func ( handlers *Handlers ) setInstanceLimits( c fiber.Ctx , in *instanceLimitsRequest ) ( reply *okReply , err error ) {
	if change_err := handlers.Instances.SetLimits( in.IID , in.Limits ); change_err != nil {
		err = instanceRefusal( change_err )
		return
	}
	handlers.audit( c , logs.KindAdmin , "instance limits set" , fiber.Map{ "instance": in.IID , "limits": in.Limits } )
	reply = &okReply{ Ok: true }
	return
}

type instanceOverridesRequest struct {
	instancePath
	instances.AuthOverrides
}

// Each override only switches something off or asks for more, so none can
// loosen config.yaml (INST-32).
//
// @route("POST /api/owner/instances/{iid}/auth-overrides", summary="Tighten sign-in for one instance",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,410),
// )
func ( handlers *Handlers ) setInstanceOverrides( c fiber.Ctx , in *instanceOverridesRequest ) ( reply *okReply , err error ) {
	if change_err := handlers.Instances.SetAuthOverrides( in.IID , in.AuthOverrides ); change_err != nil {
		err = instanceRefusal( change_err )
		return
	}
	handlers.audit( c , logs.KindAdmin , "instance sign-in overrides set" , fiber.Map{ "instance": in.IID , "overrides": in.AuthOverrides } )
	reply = &okReply{ Ok: true }
	return
}

// acquireInstance opens an active instance's database for a control route,
// answering a registry refusal, or 503 while it is restored.
func ( handlers *Handlers ) acquireInstance( iid string ) ( store *db.Store , release func() , err error ) {
	store , release , acquire_err := handlers.Instances.Acquire( iid )
	switch {
	case errors.Is( acquire_err , instances.ErrOffline ):
		err = refuse( fiber.StatusServiceUnavailable , "this instance is being restored" ).coded( apidoc.CodeInstanceOffline )
	case acquire_err != nil:
		err = instanceRefusal( acquire_err )
	}
	return
}

type instanceAccountsReply struct {
	Users []userRow `json:"users"`
}

// listInstanceAccounts is one instance's accounts, for choosing its instance
// admins. The seat is left out: it is the owner.
//
// @route("GET /api/owner/instances/{iid}/accounts", summary="An instance's accounts",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,503),
// )
func ( handlers *Handlers ) listInstanceAccounts( c fiber.Ctx , in *instancePath ) ( reply *instanceAccountsReply , err error ) {
	store , release , err := handlers.acquireInstance( in.IID )
	if err != nil { return }
	defer release()
	rows , err := userRowsIn( store , "" )
	if err != nil { return }
	reply = &instanceAccountsReply{ Users: []userRow{} }
	for _ , row := range rows {
		if row.Kind != models.KindOwner { reply.Users = append( reply.Users , row ) }
	}
	return
}

type directoryAccount struct {
	personAccount
	Person     string     `json:"person,omitempty" jsonschema_description:"The person this account is placed with on the instance's People screen, if any."`
	PersonID   uint64     `json:"person_id,omitempty" jsonschema_description:"That person's id, in the instance's people."`
	LastSeenAt *time.Time `json:"last_seen_at" jsonschema_description:"When it was last seen on any device, or null when the app listed none."`
}

// directoryUser is one of the instance's own accounts on the Directory.
type directoryUser struct {
	userRow
	PersonID   uint64          `json:"person_id,omitempty" jsonschema_description:"The person it is placed with, in the instance's people."`
	LastSeenAt *time.Time      `json:"last_seen_at" jsonschema_description:"When it was last seen on any device, or null before the first people-sync."`
	Devices    []models.Device `json:"devices" jsonschema_description:"Its signed-in devices at the last people-sync."`
}

func ( directoryUser ) APIName() ( name string ) { name = "DirectoryUser"; return }

// directoryPerson is one of the instance's people.
type directoryPerson struct {
	ID          uint64 `json:"id"`
	DisplayName string `json:"display_name"`
}

func ( directoryPerson ) APIName() ( name string ) { name = "DirectoryPerson"; return }

// directoryAppCan is what the Directory may offer on an app's accounts.
type directoryAppCan struct {
	Viewer bool `json:"viewer" jsonschema_description:"The app has view-only accounts."`
	Expiry bool `json:"expiry" jsonschema_description:"The app has accounts that expire."`
	Keys   bool `json:"keys" jsonschema_description:"The portal's key may list and revoke accounts' API keys there."`
}

func ( directoryAccount ) APIName() ( name string ) { name = "DirectoryAccount"; return }

type directoryApp struct {
	ProjectID   uint64             `json:"project_id"`
	ProjectName string             `json:"project_name"`
	Icon        string             `json:"icon,omitempty" jsonschema_description:"The Bootstrap icon name an admin chose for the app."`
	Color       string             `json:"color,omitempty" jsonschema_description:"The app's color, as #rrggbb."`
	KeyStatus   string             `json:"key_status" jsonschema_description:"The portal's key for the app in this instance: ok, or invalid, not_admin or missing: why the instance cannot read the app."`
	Can         directoryAppCan    `json:"can" jsonschema_description:"What the app lets the portal do to its accounts, beyond signing in, switching off, signing out, role and delete."`
	Accounts    []directoryAccount `json:"accounts" jsonschema_description:"The app's accounts as the instance's last people-sync saw them."`
}

func ( directoryApp ) APIName() ( name string ) { name = "DirectoryApp"; return }

type instanceDirectoryReply struct {
	Users    []directoryUser   `json:"users" jsonschema_description:"The instance's own accounts, its owner seat left out."`
	People   []directoryPerson `json:"people" jsonschema_description:"The instance's people, by name: the rows of the Directory's grid."`
	Apps     []directoryApp `json:"apps" jsonschema_description:"Each app in the instance's catalog, and its accounts."`
	SyncedAt *time.Time     `json:"synced_at" jsonschema_description:"When the oldest app account was last seen; null before the instance's first people-sync."`
	Syncing  bool           `json:"syncing" jsonschema_description:"A refresh started from the Directory is still running."`
}

// instanceDirectory is who is in an instance: its own accounts, and each
// app's accounts from that instance's last people-sync. Nothing here calls
// an app.
//
// @route("GET /api/owner/instances/{iid}/directory", summary="An instance's users and app accounts",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,503),
//     description="The instance's own accounts, and each app's accounts as the instance's last people-sync saw them.",
// )
func ( handlers *Handlers ) instanceDirectory( c fiber.Ctx , in *instancePath ) ( reply *instanceDirectoryReply , err error ) {
	store , release , err := handlers.acquireInstance( in.IID )
	if err != nil { return }
	defer release()
	rows , err := userRowsIn( store , "" )
	if err != nil { return }
	book , err := models.ReadPeople( store )
	if err != nil { return }
	reply = &instanceDirectoryReply{ Users: []directoryUser{} , People: []directoryPerson{} , Apps: []directoryApp{} , Syncing: directorySyncing( in.IID ) }
	for _ , row := range rows {
		if row.Kind == models.KindOwner { continue }
		entry := directoryUser{ userRow: row , Devices: []models.Device{} }
		account := models.Account{ ProjectID: models.PortalProject , RemoteUserID: row.ID }
		if snapshot := book.Snapshots[ account.Key() ]; snapshot != nil {
			entry.LastSeenAt = snapshot.LastSeen()
			if snapshot.Devices != nil { entry.Devices = snapshot.Devices }
		}
		if link := book.Links[ account.Key() ]; link != nil && book.People[ link.PersonID ] != nil { entry.PersonID = link.PersonID }
		reply.Users = append( reply.Users , entry )
	}
	for _ , person := range book.People {
		reply.People = append( reply.People , directoryPerson{ ID: person.ID , DisplayName: person.DisplayName } )
	}
	sort.Slice( reply.People , func( a int , b int ) bool {
		first , second := strings.ToLower( reply.People[ a ].DisplayName ) , strings.ToLower( reply.People[ b ].DisplayName )
		if first != second { return first < second }
		return reply.People[ a ].ID < reply.People[ b ].ID
	} )
	names , err := handlers.projectNamesIn( store )
	if err != nil { return }
	projects , err := models.ListProjects( store )
	if err != nil { return }
	by_project := map[uint64][]models.Account{}
	for _ , snapshot := range book.Snapshots {
		project_id := snapshot.Account.ProjectID
		if project_id == models.PortalProject { continue }
		by_project[ project_id ] = append( by_project[ project_id ] , snapshot.Account )
		if reply.SyncedAt == nil || snapshot.SyncedAt.Before( *reply.SyncedAt ) {
			at := snapshot.SyncedAt
			reply.SyncedAt = &at
		}
	}
	for _ , project := range projects {
		app := directoryApp{ ProjectID: project.ID , ProjectName: project.Name , Icon: project.Icon , Color: project.Color , KeyStatus: project.KeyStatus , Accounts: []directoryAccount{} ,
			Can: directoryAppCan{
				Viewer: remote.Has( project.Capabilities , remote.CapViewerRole ) ,
				Expiry: remote.Has( project.Capabilities , remote.CapAccountExpiry ) ,
				Keys:   remote.Has( project.Capabilities , remote.CapKeyMinting ) && mintingBlocked( project ) == false ,
			} ,
		}
		accounts := by_project[ project.ID ]
		sort.Slice( accounts , func( a int , b int ) bool { return accounts[ a ].RemoteUserID < accounts[ b ].RemoteUserID } )
		for _ , account := range accounts {
			entry := directoryAccount{ personAccount: accountRow( book , names , account ) }
			if snapshot := book.Snapshots[ account.Key() ]; snapshot != nil { entry.LastSeenAt = snapshot.LastSeen() }
			if link := book.Links[ account.Key() ]; link != nil {
				if person := book.People[ link.PersonID ]; person != nil { entry.Person , entry.PersonID = person.DisplayName , person.ID }
			}
			app.Accounts = append( app.Accounts , entry )
		}
		reply.Apps = append( reply.Apps , app )
	}
	sort.Slice( reply.Apps , func( a int , b int ) bool { return reply.Apps[ a ].ProjectName < reply.Apps[ b ].ProjectName } )
	return
}

type instanceAdminRequest struct {
	instancePath
	UserID uint64 `json:"user_id" jsonschema:"minimum=1"`
	On     bool   `json:"on" jsonschema_description:"true makes the account an instance admin; false makes it an admin."`
}

// setInstanceAdmin makes an account of an instance its instance admin, or
// back to an admin, acting as that instance's seat (INST-27). Besides the
// owner's session, a control key may call it: ProjectPortal appoints the
// admin of the group an app instance moved to (INST-33). A service account
// is never appointed, so the key cannot raise its own portal account.
//
// @route("POST /api/owner/instances/{iid}/admins", summary="Appoint or remove an instance admin",
//     tag="Instances", role=ADMIN, use=[handlers.Guard.RequireControl, handlers.Guard.RequireOwnerOrControlKey], errors=(403,404,409,503),
//     description="Makes an account of an instance its instance admin (on: true), or an admin again (on: false). "
//         "For the owner's session in control, or a service account's admin key in control (ProjectPortal's).",
//     mcp_http="For ProjectPortal's control key, which calls the HTTP API; an MCP connection works inside one instance.",
// )
func ( handlers *Handlers ) setInstanceAdmin( c fiber.Ctx , in *instanceAdminRequest ) ( reply *okReply , err error ) {
	store , release , err := handlers.acquireInstance( in.IID )
	if err != nil { return }
	defer release()
	seat_id , err := models.OwnerID( store )
	if err != nil { return }
	role := models.RoleAdmin
	if in.On { role = models.RoleInstanceAdmin }
	changed , role_err := models.SetUserRole( store , in.UserID , seat_id , role )
	switch {
	case errors.Is( role_err , db.ErrNotFound ):
		err = refuse( fiber.StatusNotFound , "no such user" )
		return
	case errors.Is( role_err , models.ErrRoleSelf ) || errors.Is( role_err , models.ErrOwnerProtected ):
		err = refuse( fiber.StatusConflict , "that is the owner's own account" ).coded( apidoc.CodeConflict )
		return
	case errors.Is( role_err , models.ErrServiceAccount ):
		err = serviceAccountRefusal()
		return
	case role_err != nil:
		err = role_err
		return
	}
	if changed {
		handlers.audit( c , logs.KindAdmin , "instance admin changed" , fiber.Map{ "instance": in.IID , "user_id": in.UserID , "on": in.On } )
	}
	reply = &okReply{ Ok: true }
	return
}

type instanceStorageRow struct {
	IID   string `json:"iid"`
	Bytes int64  `json:"bytes" jsonschema_description:"Everything in the instance's folder: database, files and log."`
}

type ownerStorageReply struct {
	DiskFreeBytes  uint64               `json:"disk_free_bytes,omitempty" jsonschema_description:"Left out where the system will not say."`
	DiskTotalBytes uint64               `json:"disk_total_bytes,omitempty" jsonschema_description:"Left out where the system will not say."`
	Instances      []instanceStorageRow `json:"instances"`
}

// ownerStorage is the disk the container shares, and what each instance
// takes of it (spec INST-30). An archived instance still takes room until it
// is deleted for good.
//
// @route("GET /api/owner/storage", summary="The disk, and each instance's share",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl],
// )
func ( handlers *Handlers ) ownerStorage( c fiber.Ctx , in *apidoc.None ) ( reply *ownerStorageReply , err error ) {
	reply = &ownerStorageReply{ Instances: []instanceStorageRow{} }
	app_dir := handlers.Instances.AppDir()
	if free , total , space_err := disk.Space( app_dir ); space_err == nil {
		reply.DiskFreeBytes , reply.DiskTotalBytes = free , total
	}
	for _ , instance := range handlers.Instances.List() {
		if instance.Status == instances.StatusPurged { continue }
		reply.Instances = append( reply.Instances , instanceStorageRow{ IID: instance.IID , Bytes: folderBytes( instances.Dir( app_dir , instance.IID ) ) } )
	}
	return
}

// folderBytes is the size of every file under dir; what cannot be read
// counts nothing.
func folderBytes( dir string ) ( total int64 ) {
	filepath.WalkDir( dir , func( name string , entry fs.DirEntry , walk_err error ) ( err error ) {
		if walk_err != nil || entry.Type().IsRegular() == false { return }
		if info , info_err := entry.Info(); info_err == nil { total += info.Size() }
		return
	} )
	return
}

type exportInstanceRequest struct {
	instancePath
	IncludeKey bool `json:"include_key,omitempty" jsonschema_description:"Put the instance's own key in the file, so it opens without this container. Never secret.key."`
}

// exportInstance streams one instance as a .tar.gz (spec INST-37): its
// database, files and registry row, readable only by this container unless
// the instance's own key is asked for.
//
// @route("POST /api/owner/instances/{iid}/export", summary="Download one instance",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], reply_type="application/gzip", errors=(403,404,410),
// )
func ( handlers *Handlers ) exportInstance( c fiber.Ctx , in *exportInstanceRequest ) ( err error ) {
	if refused := keyBornRefusal( c ); refused != nil {
		err = refused
		return
	}
	instance , ok := handlers.Instances.Get( in.IID )
	switch {
	case ok == false:
		err = instanceRefusal( instances.ErrUnknown )
		return
	case instance.Status == instances.StatusPurged:
		err = instanceRefusal( instances.ErrPurged )
		return
	}
	cfg := handlers.cfg()
	// The copy of the database sits beside the data it came from.
	scratch := handlers.Instances.AppDir()
	iid , include_key := instance.IID , in.IncludeKey
	handlers.audit( c , logs.KindAdmin , "instance exported" , fiber.Map{ "instance": iid , "include_key": include_key } )
	c.Set( fiber.HeaderContentType , "application/gzip" )
	c.Set( fiber.HeaderContentDisposition , `attachment; filename="instance-` + iid + `-` + time.Now().UTC().Format( "20060102-150405" ) + `.tar.gz"` )
	c.Response().SetBodyStreamWriter( func( writer *bufio.Writer ) {
		if _ , export_err := backup.ExportInstance( handlers.Instances , cfg , iid , include_key , scratch , writer ); export_err != nil {
			log.Printf( "[instances] export of %s failed: %v" , iid , export_err )
		}
		writer.Flush()
	} )
	return
}

// endLegacyCredentials stops links, keys and browsers from before instances
// working, for good (INST-16).
//
// @route("POST /api/owner/instances/legacy-credentials/end", summary="Stop credentials from before instances working",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl],
// )
func ( handlers *Handlers ) endLegacyCredentials( c fiber.Ctx , in *apidoc.None ) ( reply *okReply , err error ) {
	if err = handlers.Instances.EndLegacy(); err != nil { return }
	handlers.audit( c , logs.KindAdmin , "credentials from before instances turned off" , nil )
	reply = &okReply{ Ok: true }
	return
}

// enterInstance is the owner's way into an instance: a one-use, 60-second
// login link for its seat, which the page follows at once. Following it ends
// the control session (INST-22).
//
// @route("POST /api/owner/instances/{iid}/enter", summary="Go into an instance as its owner",
//     tag="Instances", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,503),
// )
func ( handlers *Handlers ) enterInstance( c fiber.Ctx , in *instancePath ) ( reply *loginLinkReply , err error ) {
	if refused := keyBornRefusal( c ); refused != nil {
		err = refused
		return
	}
	store , release , err := handlers.acquireInstance( in.IID )
	if err != nil { return }
	defer release()
	seat_id , err := models.OwnerID( store )
	if err != nil { return }
	credential , info , err := models.IssueLoginLink( store , seat_id , models.OnceLink( handOffTTL ) )
	if err != nil { return }
	handlers.audit( c , logs.KindAuth , "owner entered an instance" , fiber.Map{ "instance": in.IID } )
	link := newLoginLinkReply( credential , info )
	reply = &link
	return
}

// returnToControl is the seat's way back: a one-use, 60-second login link
// for the control owner (INST-22). Only the seat's own session may ask; it
// 404s anywhere else, so it says nothing to anyone but the owner.
//
// @route("POST /api/owner/control", summary="Go back to the Instances screen",
//     tag="Instances", role=OWNER, errors=(404,),
// )
func ( handlers *Handlers ) returnToControl( c fiber.Ctx , in *apidoc.None ) ( reply *loginLinkReply , err error ) {
	user := security.UserFrom( c )
	if security.InControl( c ) || user.IsSeat() == false {
		err = refuse( fiber.StatusNotFound , "not found" ).coded( apidoc.CodeNotFound )
		return
	}
	if refused := keyBornRefusal( c ); refused != nil {
		err = refused
		return
	}
	control := handlers.Instances.Control()
	owner_id , err := models.OwnerID( control )
	if err != nil { return }
	if owner_id == 0 {
		// No control owner yet: bootstrap-admin makes one.
		err = refuse( fiber.StatusNotFound , "not found" ).coded( apidoc.CodeNotFound )
		return
	}
	credential , info , err := models.IssueLoginLink( control , owner_id , models.OnceLink( handOffTTL ) )
	if err != nil { return }
	handlers.audit( c , logs.KindAuth , "owner went back to control" , nil )
	link := newLoginLinkReply( credential , info )
	reply = &link
	return
}
