package routes

import (
	errors "errors"
	slices "slices"
	strings "strings"
	sync "sync"
	time "time"

	fiber "github.com/gofiber/fiber/v3"

	apidoc "projectportal/server/apidoc"
	db "projectportal/server/db"
	instances "projectportal/server/instances"
	logs "projectportal/server/logs"
	models "projectportal/server/models"
	portal "projectportal/server/portal"
	remote "projectportal/server/remote"
)

// Groups (portal contract v4). A group is one closed world: a portal
// instance with its own people and catalog, and a same-named instance in
// each app it uses. The owner, in control, keeps a control key per app
// (Control apps) and makes groups from them: the portal makes its own
// instance, then an instance in each chosen app with that app's control key,
// and stores each app's portal_key in the new group's catalog. The group's
// first admin is the portal instance's instance_admin and the first
// instance_admin in every one of its app instances.
//
// Everything here is the owner's control session's alone: RequireControl
// answers 404 to anyone else, so nothing inside a group learns another exists.

// ---- Control apps ----------------------------------------------------------

type controlAppRow struct {
	ID           uint64     `json:"id"`
	Name         string     `json:"name"`
	BaseURL      string     `json:"base_url"`
	Health       string     `json:"health"`
	KeyStatus    string     `json:"key_status" jsonschema_description:"ok, invalid, not_control or missing."`
	CheckNote    string     `json:"check_note"`
	CheckedAt    *time.Time `json:"checked_at"`
	Version      string     `json:"version"`
	Contract     int        `json:"contract"`
	Capabilities []string   `json:"capabilities"`
	// AdminSignIn is whether the app lets the portal sign a group's admin
	// in more than once (instance_admin_sign_in).
	AdminSignIn bool `json:"admin_sign_in"`
}

func ( controlAppRow ) APIName() ( name string ) { name = "ControlApp"; return }

func newControlAppRow( app *models.ControlApp ) ( row controlAppRow ) {
	row = controlAppRow{
		ID: app.ID , Name: app.Name , BaseURL: app.BaseURL , Health: app.Health , KeyStatus: app.KeyStatus ,
		CheckNote: app.CheckNote , CheckedAt: app.CheckedAt , Version: app.Version , Contract: app.Contract ,
		Capabilities: app.Capabilities , AdminSignIn: remote.Has( app.Capabilities , remote.CapInstanceAdminSignIn ),
	}
	if row.Capabilities == nil { row.Capabilities = []string{} }
	return
}

type controlAppsReply struct {
	Apps []controlAppRow `json:"apps"`
}

type controlAppReply struct {
	App controlAppRow `json:"app"`
}

// listControlApps answers every app the owner keeps a control key for.
//
// @route("GET /api/owner/apps", summary="Control apps",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,),
//     description="Every app the portal holds a control key for: the key that lists and makes that app's instances.",
// )
func ( handlers *Handlers ) listControlApps( c fiber.Ctx , in *apidoc.None ) ( reply *controlAppsReply , err error ) {
	apps , err := models.ListControlApps( handlers.store( c ) )
	if err != nil { return }
	reply = &controlAppsReply{ Apps: make( []controlAppRow , 0 , len( apps ) ) }
	for _ , app := range apps { reply.Apps = append( reply.Apps , newControlAppRow( app ) ) }
	return
}

type addControlAppRequest struct {
	Name       string `json:"name" jsonschema:"minLength=1,maxLength=80"`
	BaseURL    string `json:"base_url" jsonschema:"minLength=1,maxLength=500"`
	ControlKey string `json:"control_key" jsonschema:"minLength=1,maxLength=500" jsonschema_description:"The key Connect made in the app's control scope (signed in there as its owner, not inside an instance). Checked first, never shown again."`
}

// checkControlKey asks the app who key is, and refuses unless it is a
// control key there. The key itself never goes into an error.
func ( handlers *Handlers ) checkControlKey( base_url string , key string ) ( sealed string , refused error ) {
	ctx , cancel := remoteContext()
	defer cancel()
	me , remote_err := remote.CheckKey( ctx , base_url , key )
	if remote_err != nil {
		refused = refuse( fiber.StatusFailedDependency , remote_err.Error() )
		return
	}
	if reason := portal.ControlKeyRefusal( me ); reason != "" {
		refused = refuse( fiber.StatusBadRequest , reason )
		return
	}
	sealed , refused = models.SealRemoteKey( handlers.cfg().SecretKey , key )
	return
}

// addControlApp keeps a control key for an app.
//
// @route("POST /api/owner/apps", summary="Add a control app",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], status=201, errors=(404,409,424),
//     description="Keep an app's control key: checked first (an admin key in the app's control scope, on an app that holds instances), never shown again.",
// )
func ( handlers *Handlers ) addControlApp( c fiber.Ctx , in *addControlAppRequest ) ( reply *controlAppReply , err error ) {
	base_url , url_err := models.NormalizeBaseURL( in.BaseURL )
	if url_err != nil {
		err = refuse( fiber.StatusBadRequest , url_err.Error() )
		return
	}
	sealed , refused := handlers.checkControlKey( base_url , strings.TrimSpace( in.ControlKey ) )
	if refused != nil {
		err = refused
		return
	}
	store := handlers.store( c )
	app , create_err := models.CreateControlApp( store , in.Name , base_url , sealed )
	switch {
	case errors.Is( create_err , models.ErrControlAppExists ):
		err = refuse( fiber.StatusConflict , create_err.Error() )
		return
	case errors.Is( create_err , models.ErrBadProjectName ) , errors.Is( create_err , models.ErrBadBaseURL ):
		err = refuse( fiber.StatusBadRequest , create_err.Error() )
		return
	case create_err != nil:
		err = create_err
		return
	}
	if checked , check_err := portal.CheckControlApp( store , handlers.cfg().SecretKey , app ); check_err == nil { app = checked }
	handlers.audit( c , logs.KindAdmin , "control app added" , fiber.Map{ "app_id": app.ID , "name": app.Name } )
	reply = &controlAppReply{ App: newControlAppRow( app ) }
	return
}

type controlAppPath struct {
	AppID uint64 `json:"app_id" path:"app_id"`
}

type setControlKeyRequest struct {
	controlAppPath
	ControlKey string `json:"control_key" jsonschema:"minLength=1,maxLength=500"`
}

// setControlAppKey replaces an app's control key.
//
// @route("POST /api/owner/apps/{app_id}/key", summary="Replace a control key",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,424),
// )
func ( handlers *Handlers ) setControlAppKey( c fiber.Ctx , in *setControlKeyRequest ) ( reply *controlAppReply , err error ) {
	store := handlers.store( c )
	app , err := handlers.controlApp( c , in.AppID )
	if err != nil { return }
	sealed , refused := handlers.checkControlKey( app.BaseURL , strings.TrimSpace( in.ControlKey ) )
	if refused != nil {
		err = refused
		return
	}
	if app , err = models.SetControlKey( store , app.ID , sealed ); err != nil { return }
	if checked , check_err := portal.CheckControlApp( store , handlers.cfg().SecretKey , app ); check_err == nil { app = checked }
	handlers.audit( c , logs.KindAdmin , "control key replaced" , fiber.Map{ "app_id": app.ID } )
	reply = &controlAppReply{ App: newControlAppRow( app ) }
	return
}

// checkControlApp checks an app and its control key now.
//
// @route("POST /api/owner/apps/{app_id}/check", summary="Check a control app",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,),
// )
func ( handlers *Handlers ) checkControlApp( c fiber.Ctx , in *controlAppPath ) ( reply *controlAppReply , err error ) {
	app , err := handlers.controlApp( c , in.AppID )
	if err != nil { return }
	if app , err = portal.CheckControlApp( handlers.store( c ) , handlers.cfg().SecretKey , app ); err != nil { return }
	reply = &controlAppReply{ App: newControlAppRow( app ) }
	return
}

// deleteControlApp forgets a control key. Groups keep their own entries for
// the instances already made.
//
// @route("POST /api/owner/apps/{app_id}/delete", summary="Forget a control app",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,),
//     description="Forget the app's control key here. Its instances, and each group's entry for them, stay. Revoke the key in the app too.",
// )
func ( handlers *Handlers ) deleteControlApp( c fiber.Ctx , in *controlAppPath ) ( reply *okReply , err error ) {
	if err = models.DeleteControlApp( handlers.store( c ) , in.AppID ); errors.Is( err , db.ErrNotFound ) {
		err = refuse( fiber.StatusNotFound , "no such app" )
		return
	}
	if err != nil { return }
	handlers.audit( c , logs.KindAdmin , "control app removed" , fiber.Map{ "app_id": in.AppID } )
	reply = &okReply{ Ok: true }
	return
}

func ( handlers *Handlers ) controlApp( c fiber.Ctx , app_id uint64 ) ( app *models.ControlApp , err error ) {
	app , err = models.GetControlApp( handlers.store( c ) , app_id )
	if errors.Is( err , db.ErrNotFound ) { err = refuse( fiber.StatusNotFound , "no such app" ) }
	return
}

// ---- Groups ----------------------------------------------------------------

type groupApp struct {
	ProjectID uint64 `json:"project_id"`
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	Scope     string `json:"scope" jsonschema_description:"The app instance's id, once checked."`
	Health    string `json:"health"`
	KeyStatus string `json:"key_status"`
}

type groupAdmin struct {
	UserID      uint64 `json:"user_id"`
	DisplayName string `json:"display_name"`
}

// groupPerson is one account of a group that may move to another: never
// its owner seat or a service account.
type groupPerson struct {
	UserID      uint64 `json:"user_id"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
}

type groupRow struct {
	IID    string        `json:"iid"`
	Name   string        `json:"name"`
	Status string        `json:"status"`
	Admins []groupAdmin  `json:"admins" jsonschema_description:"The group's instance admins."`
	Apps   []groupApp    `json:"apps" jsonschema_description:"The group's catalog."`
	People []groupPerson `json:"people" jsonschema_description:"The group's accounts, without its owner seat and service accounts."`
}

func ( groupRow ) APIName() ( name string ) { name = "Group"; return }

type groupsReply struct {
	Groups []groupRow `json:"groups"`
}

// listGroups answers every group with its admins and apps.
//
// @route("GET /api/owner/groups", summary="Groups",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,),
//     description="Every group (portal instance), with its instance admins and the apps in its catalog.",
// )
func ( handlers *Handlers ) listGroups( c fiber.Ctx , in *apidoc.None ) ( reply *groupsReply , err error ) {
	reply = &groupsReply{ Groups: []groupRow{} }
	for _ , instance := range handlers.Instances.List() {
		row := groupRow{ IID: instance.IID , Name: instance.Name , Status: instance.Status , Admins: []groupAdmin{} , Apps: []groupApp{} , People: []groupPerson{} }
		if instance.Active() {
			if store , release , acquire_err := handlers.Instances.Acquire( instance.IID ); acquire_err == nil {
				row.Admins , row.Apps = groupContents( store )
				row.People = groupPeople( store )
				release()
			}
		}
		reply.Groups = append( reply.Groups , row )
	}
	return
}

func groupContents( store *db.Store ) ( admins []groupAdmin , apps []groupApp ) {
	admins , apps = []groupAdmin{} , []groupApp{}
	if users , err := models.ListUsers( store ); err == nil {
		for _ , user := range users {
			if user.Role == models.RoleInstanceAdmin && user.IsSeat() == false {
				admins = append( admins , groupAdmin{ UserID: user.ID , DisplayName: user.DisplayName } )
			}
		}
	}
	if projects , err := models.ListProjects( store ); err == nil {
		for _ , project := range projects {
			apps = append( apps , groupApp{
				ProjectID: project.ID , Name: project.Name , BaseURL: project.BaseURL , Scope: project.KeyFacts.Scope ,
				Health: project.Health , KeyStatus: project.KeyStatus,
			} )
		}
	}
	return
}

func groupPeople( store *db.Store ) ( people []groupPerson ) {
	people = []groupPerson{}
	users , err := models.ListUsers( store )
	if err != nil { return }
	for _ , user := range users {
		if user.IsSeat() || user.IsService() { continue }
		people = append( people , groupPerson{ UserID: user.ID , DisplayName: user.DisplayName , Role: user.Role , Disabled: user.Disabled() } )
	}
	return
}

type createGroupRequest struct {
	Name      string   `json:"name" jsonschema:"minLength=1,maxLength=80" jsonschema_description:"The group's name, used for its portal instance and for the instance made in each app."`
	AdminName string   `json:"admin_name" jsonschema:"minLength=1,maxLength=80" jsonschema_description:"The group's first admin."`
	AppIDs    []uint64 `json:"app_ids" jsonschema:"maxItems=100" jsonschema_description:"Control apps to make an instance in for this group."`
}

// groupAppResult is how one app went.
type groupAppResult struct {
	AppID     uint64 `json:"app_id"`
	Name      string `json:"name"`
	Ok        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	ProjectID uint64 `json:"project_id,omitempty"`
	Scope     string `json:"scope,omitempty"`
	// AdminLink is the app's own one-use link for the group's admin. The
	// portal signs them in itself where the app lets it
	// (instance_admin_sign_in); elsewhere this is the only way in, so hand
	// it over with the portal link.
	AdminLink string `json:"admin_link,omitempty"`
}

type createdGroupReply struct {
	IID         string `json:"iid"`
	AdminUserID uint64 `json:"admin_user_id"`
	loginLinkReply
	Apps []groupAppResult `json:"apps"`
}

// createGroup makes a group: a portal instance with its first admin, and an
// instance in each chosen app, whose portal key goes into the group's
// catalog. An app that refuses is reported and leaves the rest made; add it
// again later with Add apps.
//
// @route("POST /api/owner/groups", summary="Create a group",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], status=201, errors=(403,404),
//     description="Make a group: a portal instance and its first admin (answered with that admin's one-use login link), "
//         "and an instance in each chosen app, made with the app's control key; each app's portal key goes into the "
//         "group's catalog and the admin becomes the app instance's admin too.",
// )
func ( handlers *Handlers ) createGroup( c fiber.Ctx , in *createGroupRequest ) ( reply *createdGroupReply , err error ) {
	if models.ValidDisplayName( in.AdminName ) == false {
		err = refuse( fiber.StatusBadRequest , "admin_name must be 1-80 characters" )
		return
	}
	control := handlers.store( c )
	apps , err := handlers.pickControlApps( control , in.AppIDs )
	if err != nil { return }
	if handlers.cfg().Instances.OwnerTwoFactorRequired && len( handlers.Instances.List() ) > 0 && handlers.controlOwnerTwoFactorOn( c ) == false {
		err = refuse( fiber.StatusForbidden , "turn two-factor sign-in on for your account before making a second group" ).coded( apidoc.CodeTwoFactorNeeded )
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
	admin , err := models.CreateUser( store , in.AdminName , models.RoleAdmin )
	if err != nil { return }
	if _ , err = models.SetUserRole( store , admin.ID , 0 , models.RoleInstanceAdmin ); err != nil { return }
	credential , info , err := models.IssueLoginLink( store , admin.ID , models.OnceLink( handlers.cfg().LoginTokenTTL ) )
	if err != nil { return }
	reply = &createdGroupReply{ IID: instance.IID , AdminUserID: admin.ID , loginLinkReply: newLoginLinkReply( credential , info ) }
	reply.Apps = handlers.fanOut( store , instance.Name , admin , apps )
	handlers.audit( c , logs.KindAdmin , "group created" , fiber.Map{ "instance": instance.IID , "name": instance.Name , "apps": groupAudit( reply.Apps ) } )
	return
}

type addGroupAppsRequest struct {
	instancePath
	AppIDs []uint64 `json:"app_ids" jsonschema:"minItems=1,maxItems=100"`
	// AdminUserID picks which of the group's instance admins becomes the new
	// app instances' first admin; the first one when left out.
	AdminUserID uint64 `json:"admin_user_id,omitempty"`
}

type addedGroupAppsReply struct {
	Apps []groupAppResult `json:"apps"`
}

// addGroupApps makes an instance for an existing group in more apps.
//
// @route("POST /api/owner/groups/{iid}/apps", summary="Add apps to a group",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,409,410),
//     description="Make an instance for the group in each chosen app, with the app's control key, and put it in the group's catalog. "
//         "An app the group already has is refused (409).",
// )
func ( handlers *Handlers ) addGroupApps( c fiber.Ctx , in *addGroupAppsRequest ) ( reply *addedGroupAppsReply , err error ) {
	instance , ok := handlers.Instances.Get( in.IID )
	if ok == false {
		err = refuse( fiber.StatusNotFound , "no such group" )
		return
	}
	if instance.Active() == false {
		err = refuse( fiber.StatusGone , "that group is archived" )
		return
	}
	apps , err := handlers.pickControlApps( handlers.store( c ) , in.AppIDs )
	if err != nil { return }
	store , release , err := handlers.Instances.Acquire( instance.IID )
	if err != nil { return }
	defer release()
	admins , have := groupContents( store )
	for _ , app := range apps {
		if slices.ContainsFunc( have , func( entry groupApp ) bool { return entry.BaseURL == app.BaseURL } ) {
			err = refuse( fiber.StatusConflict , app.Name + " is already in this group" )
			return
		}
	}
	var admin *models.User
	for _ , candidate := range admins {
		if in.AdminUserID == 0 || candidate.UserID == in.AdminUserID {
			if admin , err = models.GetUser( store , candidate.UserID ); err != nil { return }
			break
		}
	}
	if admin == nil {
		err = refuse( fiber.StatusConflict , "the group has no such instance admin: appoint one on the Instances screen first" )
		return
	}
	reply = &addedGroupAppsReply{ Apps: handlers.fanOut( store , instance.Name , admin , apps ) }
	handlers.audit( c , logs.KindAdmin , "apps added to group" , fiber.Map{ "instance": instance.IID , "apps": groupAudit( reply.Apps ) } )
	return
}

// pickControlApps is the control apps named, each checked to be one with a
// working key.
func ( handlers *Handlers ) pickControlApps( control *db.Store , ids []uint64 ) ( apps []*models.ControlApp , err error ) {
	apps = []*models.ControlApp{}
	for _ , id := range ids {
		if slices.ContainsFunc( apps , func( app *models.ControlApp ) bool { return app.ID == id } ) { continue }
		app , get_err := models.GetControlApp( control , id )
		if get_err != nil {
			err = refuse( fiber.StatusNotFound , "no such app" )
			return
		}
		if app.ControlKey == "" {
			err = refuse( fiber.StatusConflict , app.Name + " has no control key" )
			return
		}
		apps = append( apps , app )
	}
	return
}

// fanOut makes an instance named name in each app, in parallel, and puts
// each one's portal key in the group's catalog (store), with admin as a
// member there at the app instance's instance_admin.
func ( handlers *Handlers ) fanOut( store *db.Store , name string , admin *models.User , apps []*models.ControlApp ) ( results []groupAppResult ) {
	results = make( []groupAppResult , len( apps ) )
	secret_key := handlers.cfg().SecretKey
	made := make( []*remote.NewInstance , len( apps ) )
	wait := sync.WaitGroup{}
	for index , app := range apps {
		results[ index ] = groupAppResult{ AppID: app.ID , Name: app.Name }
		wait.Add( 1 )
		go func() {
			defer wait.Done()
			key , open_err := models.OpenRemoteKey( secret_key , app.ControlKey )
			if open_err != nil {
				results[ index ].Error = "the stored control key could not be opened"
				return
			}
			ctx , cancel := remoteContext()
			defer cancel()
			instance , create_err := remote.CreateInstance( ctx , app.BaseURL , key , name , admin.DisplayName )
			if create_err != nil {
				results[ index ].Error = create_err.Error()
				return
			}
			made[ index ] = instance
		}()
	}
	wait.Wait()
	// The catalog is written one app at a time, in order.
	for index , app := range apps {
		instance := made[ index ]
		if instance == nil { continue }
		results[ index ].Scope , results[ index ].AdminLink = instance.IID , instance.AdminLink
		project_id , store_err := addGroupProject( store , secret_key , app , instance , admin )
		if store_err != nil {
			results[ index ].Error = "the app made the instance, but the portal could not store it: " + store_err.Error()
			continue
		}
		results[ index ].Ok , results[ index ].ProjectID = true , project_id
	}
	return
}

// addGroupProject puts one new app instance in the group's catalog, with
// the group's admin on it, and checks it.
func addGroupProject( store *db.Store , secret_key string , app *models.ControlApp , instance *remote.NewInstance , admin *models.User ) ( project_id uint64 , err error ) {
	sealed , err := models.SealRemoteKey( secret_key , instance.PortalKey.Credential )
	if err != nil { return }
	project , err := models.CreateProject( store , models.ProjectFields{ Name: app.Name , BaseURL: app.BaseURL , Listed: true } , sealed )
	if err != nil { return }
	project_id = project.ID
	_ , err = models.AddMembership( store , models.Membership{
		UserID: admin.ID , ProjectID: project.ID , RemoteUserID: instance.AdminUserID , RemoteName: admin.DisplayName ,
		RemoteRole: remoteRoleInstanceAdmin , Via: models.ViaJoined , JoinedAt: time.Now().UTC(),
	} , false )
	if err != nil { return }
	_ , _ = portal.Check( store , secret_key , project )
	return
}

func groupAudit( results []groupAppResult ) ( detail []fiber.Map ) {
	detail = []fiber.Map{}
	for _ , result := range results {
		entry := fiber.Map{ "app_id": result.AppID , "ok": result.Ok }
		if result.Scope != "" { entry[ "scope" ] = result.Scope }
		detail = append( detail , entry )
	}
	return
}

type removeGroupAppRequest struct {
	instancePath
	ProjectID uint64 `json:"project_id" path:"project_id" jsonschema:"minimum=1" jsonschema_description:"The app's project id in this group." error:"invalid project id"`
}

// removeGroupApp takes an app out of a group's catalog, with its portal key
// and everyone's membership of it, so Add apps can make it a new instance
// there: the way back for an entry whose key is lost. The app instance
// itself, and its accounts and data, stay in the app.
//
// @route("POST /api/owner/groups/{iid}/apps/{project_id}/remove", summary="Remove an app from a group",
//     tag="Groups", role=OWNER, use=[handlers.Guard.RequireControl], errors=(404,410),
//     description="Take one app out of the group's catalog, with its portal key and everyone's membership of it. "
//         "The app's instance and its data stay in the app. Add apps can then make the group a new instance there.",
// )
func ( handlers *Handlers ) removeGroupApp( c fiber.Ctx , in *removeGroupAppRequest ) ( reply *okReply , err error ) {
	instance , ok := handlers.Instances.Get( in.IID )
	if ok == false {
		err = refuse( fiber.StatusNotFound , "no such group" )
		return
	}
	if instance.Active() == false {
		err = refuse( fiber.StatusGone , "that group is archived" )
		return
	}
	store , release , err := handlers.Instances.Acquire( instance.IID )
	if err != nil { return }
	defer release()
	project , get_err := models.GetProject( store , in.ProjectID )
	if get_err != nil {
		err = refuse( fiber.StatusNotFound , "that app is not in this group" )
		return
	}
	if err = models.DeleteProject( store , project.ID , 0 ); errors.Is( err , db.ErrNotFound ) {
		err = refuse( fiber.StatusNotFound , "that app is not in this group" )
		return
	}
	if err != nil { return }
	handlers.audit( c , logs.KindAdmin , "app removed from group" , fiber.Map{ "instance": instance.IID , "project_id": project.ID , "name": project.Name , "scope": project.KeyFacts.Scope } )
	reply = &okReply{ Ok: true }
	return
}
