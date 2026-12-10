package routes

import (
	io "io"
	json "encoding/json"
	http "net/http"
	httptest "net/http/httptest"
	strings "strings"
	sync "sync"
	testing "testing"
	time "time"

	fiber "github.com/gofiber/fiber/v3"

	models "projectportal/server/models"
	remote "projectportal/server/remote"
)

// Groups (portal contract v4): the owner's control session keeps a control
// key per app and makes a group -- a portal instance plus one instance in
// each chosen app -- from them.

// controlFake is an app that holds instances. Its control key is told apart
// from the portal key it hands out by the bearer it sees.
type controlFake struct {
	server *httptest.Server
	lock   sync.Mutex
	calls  []string
	bodies map[string]string
	// meScope is what /api/me says of the control key.
	meScope string
	// createStatus and createBody answer POST /api/owner/instances.
	createStatus int
	createBody   string
}

const ( fakeControlKey = "c.ctl.secretsecretsecret" )

func newControlFake( t *testing.T , meScope string , iid string , admin_user_id int ) ( app *controlFake ) {
	t.Helper()
	app = &controlFake{ meScope: meScope , bodies: map[string]string{} , createStatus: http.StatusCreated }
	app.createBody = `{"iid":"` + iid + `","admin_user_id":` + idText( uint64( admin_user_id ) ) + `,"login_path":"/login/` + iid + `.link",` +
		`"portal_key":{"id":"pk","credential":"` + iid + `.pk.portalsecret"}}`
	app.server = httptest.NewServer( http.HandlerFunc( func( writer http.ResponseWriter , request *http.Request ) {
		raw , _ := io.ReadAll( request.Body )
		app.lock.Lock()
		call := request.Method + " " + request.URL.Path
		app.calls = append( app.calls , call )
		app.bodies[ call ] = string( raw )
		status , body := app.createStatus , app.createBody
		scope := app.meScope
		app.lock.Unlock()
		writer.Header().Set( "Content-Type" , "application/json" )
		switch {
		case request.URL.Path == "/api/health":
			_ , _ = io.WriteString( writer , `{"ok":true}` )
		case request.URL.Path == "/api/me" && request.Header.Get( "Authorization" ) == "Bearer " + fakeControlKey:
			_ , _ = io.WriteString( writer , `{"id":2,"role":"admin","kind":"service","contract":4,"capabilities":["instances"],"scope":"` + scope + `"}` )
		case request.URL.Path == "/api/me":
			_ , _ = io.WriteString( writer , `{"id":3,"role":"admin","kind":"service","contract":4,"capabilities":["instances"],"scope":"` + iid + `","instance":{"id":"` + iid + `"}}` )
		case request.Method == http.MethodPost && request.URL.Path == "/api/owner/instances":
			writer.WriteHeader( status )
			_ , _ = io.WriteString( writer , body )
		default:
			writer.WriteHeader( http.StatusNotFound )
			_ , _ = io.WriteString( writer , `{"error":"not found","code":"not_found"}` )
		}
	} ) )
	t.Cleanup( app.server.Close )
	return
}

func ( app *controlFake ) called( call string ) ( result bool ) {
	app.lock.Lock()
	defer app.lock.Unlock()
	for _ , made := range app.calls {
		if made == call { result = true }
	}
	return
}

// controlOwner signs the portal's owner in to control: the owner is control.db's
// first admin, and its session is bound there.
func controlOwner( t *testing.T , fixture *authFixture ) ( client *browser ) {
	t.Helper()
	control := fixture.handlers.Instances.Control()
	owner , err := models.CreateUser( control , "Control owner" , models.RoleAdmin )
	if err != nil { t.Fatal( err ) }
	credential , err := models.IssueLoginToken( control , owner.ID , time.Hour )
	if err != nil { t.Fatal( err ) }
	client = fixture.browser()
	if status , reply := client.post( t , "/api/login" , fiber.Map{ "credential": credential } ); status != fiber.StatusOK {
		t.Fatalf( "control sign-in: %d %v" , status , reply )
	}
	if status , _ := client.do( t , http.MethodGet , "/api/owner/groups" , nil ); status != fiber.StatusOK {
		t.Fatalf( "the control session is not in control: %d" , status )
	}
	return
}

// addControlApp keeps app's control key through the route, answering its id.
func addFakeControlApp( t *testing.T , owner *browser , name string , app *controlFake ) ( app_id uint64 ) {
	t.Helper()
	status , reply := send( t , owner , "/api/owner/apps" , fiber.Map{ "name": name , "base_url": app.server.URL , "control_key": fakeControlKey } )
	if status != fiber.StatusCreated { t.Fatalf( "add %s: %d %v" , name , status , reply ) }
	row , _ := reply[ "app" ].( map[ string ]any )
	id , _ := row[ "id" ].( float64 )
	app_id = uint64( id )
	return
}

func projectsOf( t *testing.T , fixture *authFixture , iid string ) ( projects []*models.Project , memberships []*models.Membership ) {
	t.Helper()
	store , release , err := fixture.handlers.Instances.Acquire( iid )
	if err != nil { t.Fatal( err ) }
	defer release()
	if projects , err = models.ListProjects( store ); err != nil { t.Fatal( err ) }
	users , err := models.ListUsers( store )
	if err != nil { t.Fatal( err ) }
	for _ , user := range users {
		list , list_err := models.MembershipsOf( store , user.ID )
		if list_err != nil { t.Fatal( list_err ) }
		for _ , membership := range list { memberships = append( memberships , membership ) }
	}
	return
}

func TestControlAppRefusesAnInstanceKeyAndKeepsAControlKey( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner := controlOwner( t , fixture )

	inside := newControlFake( t , "iabcdefghijk" , "iabcdefghijk" , 4 )
	status , reply := send( t , owner , "/api/owner/apps" , fiber.Map{ "name": "Inside" , "base_url": inside.server.URL , "control_key": fakeControlKey } )
	if status != fiber.StatusBadRequest { t.Fatalf( "an instance key kept as a control key: %d %v" , status , reply ) }
	if apps , _ := models.ListControlApps( fixture.handlers.Instances.Control() ); len( apps ) != 0 { t.Fatalf( "refused app was stored: %+v" , apps ) }

	good := newControlFake( t , "c" , "iabcdefghijk" , 4 )
	status , reply = send( t , owner , "/api/owner/apps" , fiber.Map{ "name": "Good" , "base_url": good.server.URL , "control_key": fakeControlKey } )
	if status != fiber.StatusCreated { t.Fatalf( "a control key: %d %v" , status , reply ) }
	row := reply[ "app" ].( map[ string ]any )
	if row[ "key_status" ] != models.KeyOK || row[ "name" ] != "Good" { t.Fatalf( "app row: %v" , row ) }
	if _ , leaked := row[ "control_key" ]; leaked || strings.Contains( toJSON( reply ) , "secretsecretsecret" ) { t.Fatalf( "the key came back: %v" , reply ) }

	// The same app again is one key too many.
	if status , reply = send( t , owner , "/api/owner/apps" , fiber.Map{ "name": "Again" , "base_url": good.server.URL , "control_key": fakeControlKey } ); status != fiber.StatusConflict {
		t.Fatalf( "duplicate app: %d %v" , status , reply )
	}
}

func TestControlAppKeyChecksAndForgetting( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner := controlOwner( t , fixture )
	app := newControlFake( t , "c" , "iabcdefghijk" , 4 )
	app_id := addFakeControlApp( t , owner , "App" , app )
	base := "/api/owner/apps/" + idText( app_id )

	// Replacing the key with one that is not a control key is refused, and the old one stays.
	app.lock.Lock()
	app.meScope = "iabcdefghijk"
	app.lock.Unlock()
	if status , reply := send( t , owner , base + "/key" , fiber.Map{ "control_key": fakeControlKey } ); status != fiber.StatusBadRequest { t.Fatalf( "key swap: %d %v" , status , reply ) }

	// The check notices the key stopped being a control key.
	status , reply := send( t , owner , base + "/check" , fiber.Map{} )
	if status != fiber.StatusOK { t.Fatalf( "check: %d %v" , status , reply ) }
	if row := reply[ "app" ].( map[ string ]any ); row[ "key_status" ] != models.KeyNotControl { t.Fatalf( "check: %v" , row ) }

	if status , reply = send( t , owner , base + "/delete" , fiber.Map{} ); status != fiber.StatusOK { t.Fatalf( "delete: %d %v" , status , reply ) }
	if status , reply = send( t , owner , base + "/delete" , fiber.Map{} ); status != fiber.StatusNotFound { t.Fatalf( "delete again: %d %v" , status , reply ) }
}

func TestGroupRoutesAreTheControlOwnersAlone( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner := controlOwner( t , fixture )
	paths := []string{ "/api/owner/groups" , "/api/owner/apps" }

	// Inside an instance -- its owner seat, an admin, a user -- nothing here exists.
	seat := fixture.signIn( t , fixture.owner.ID )
	second , _ := models.CreateUser( fixture.store , "Second" , models.RoleAdmin )
	for name , client := range map[ string ]*browser{ "seat": seat , "admin": fixture.signIn( t , second.ID ) , "user": fixture.signIn( t , fixture.alice.ID ) , "nobody": fixture.browser() } {
		for _ , path := range paths {
			if status , reply := client.do( t , http.MethodGet , path , nil ); status != fiber.StatusNotFound { t.Errorf( "%s GET %s: %d %v" , name , path , status , reply ) }
		}
		if status , reply := send( t , client , "/api/owner/groups" , fiber.Map{ "name": "X" , "admin_name": "Y" , "app_ids": []uint64{} } ); status != fiber.StatusNotFound && status != fiber.StatusUnauthorized {
			t.Errorf( "%s POST groups: %d %v" , name , status , reply )
		}
	}
	if projects , _ := models.ListProjects( fixture.store ); len( projects ) != 0 { t.Fatalf( "a refused call left projects: %+v" , projects ) }
	if len( fixture.handlers.Instances.List() ) != 1 { t.Fatal( "a refused call made an instance" ) }

	status , reply := owner.do( t , http.MethodGet , "/api/owner/groups" , nil )
	groups , _ := reply[ "groups" ].([]any)
	if status != fiber.StatusOK || len( groups ) != 1 { t.Fatalf( "control owner's groups: %d %v" , status , reply ) }
}

func TestCreateGroupMakesInstancesAndKeepsAFailingAppApart( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner := controlOwner( t , fixture )
	good := newControlFake( t , "c" , "igoodgoodgood" , 41 )
	full := newControlFake( t , "c" , "ifullfullfull" , 42 )
	full.createStatus , full.createBody = http.StatusConflict , `{"error":"the instance is full","code":"instance_full"}`
	good_id := addFakeControlApp( t , owner , "Good app" , good )
	full_id := addFakeControlApp( t , owner , "Full app" , full )
	before := fixture.handlers.Instances.List()
	if len( before ) != 1 { t.Fatalf( "instances before: %d" , len( before ) ) }

	status , reply := send( t , owner , "/api/owner/groups" , fiber.Map{ "name": "Lab" , "admin_name": "Ada" , "app_ids": []uint64{ good_id , full_id } } )
	if status != fiber.StatusCreated { t.Fatalf( "create group: %d %v" , status , reply ) }
	iid , _ := reply[ "iid" ].( string )
	admin_id := uint64( reply[ "admin_user_id" ].( float64 ) )
	if iid == "" || admin_id == 0 || reply[ "login_path" ] == nil { t.Fatalf( "group reply: %v" , reply ) }
	results := reply[ "apps" ].([]any )
	if len( results ) != 2 { t.Fatalf( "apps: %v" , results ) }
	first , second := results[ 0 ].( map[ string ]any ) , results[ 1 ].( map[ string ]any )
	if first[ "ok" ] != true || first[ "scope" ] != "igoodgoodgood" || first[ "admin_link" ] != good.server.URL + "/login/igoodgoodgood.link" || first[ "project_id" ] == nil {
		t.Fatalf( "good app result: %v" , first )
	}
	if second[ "ok" ] == true || second[ "error" ] == nil || strings.Contains( second[ "error" ].( string ) , "account limit" ) == false {
		t.Fatalf( "full app result: %v" , second )
	}
	if strings.Contains( good.bodies[ "POST /api/owner/instances" ] , `"name":"Lab"` ) == false || strings.Contains( good.bodies[ "POST /api/owner/instances" ] , `"admin_name":"Ada"` ) == false {
		t.Fatalf( "instance request: %s" , good.bodies[ "POST /api/owner/instances" ] )
	}

	// Only the new group's catalog holds the app, and it holds only the good one.
	projects , memberships := projectsOf( t , fixture , iid )
	if len( projects ) != 1 || projects[ 0 ].BaseURL != good.server.URL || projects[ 0 ].Name != "Good app" || projects[ 0 ].AdminKey == "" {
		t.Fatalf( "the new group's projects: %+v" , projects )
	}
	if strings.Contains( projects[ 0 ].AdminKey , "portalsecret" ) { t.Fatal( "the portal key is stored unsealed" ) }
	if len( memberships ) != 1 {
		t.Fatalf( "memberships: %+v" , memberships )
	}
	member := memberships[ 0 ]
	if member.UserID != admin_id || member.ProjectID != projects[ 0 ].ID || member.RemoteUserID != 41 || member.RemoteRole != "instance_admin" || member.Via != models.ViaJoined {
		t.Fatalf( "membership: %+v" , member )
	}
	key , err := models.OpenRemoteKey( fixture.cfg.SecretKey , projects[ 0 ].AdminKey )
	if err != nil || key != "igoodgoodgood.pk.portalsecret" { t.Fatalf( "sealed portal key: %q %v" , key , err ) }

	// Nothing leaked to control.db or the instance that was already there.
	if leaked , _ := models.ListProjects( fixture.handlers.Instances.Control() ); len( leaked ) != 0 { t.Fatalf( "control.db got projects: %+v" , leaked ) }
	if leaked , _ := models.ListProjects( fixture.store ); len( leaked ) != 0 { t.Fatalf( "the other instance got projects: %+v" , leaked ) }
	if len( fixture.handlers.Instances.List() ) != 2 { t.Fatal( "expected exactly one new portal instance" ) }

	// The groups list shows the group with its admin and the one app.
	status , reply = owner.do( t , http.MethodGet , "/api/owner/groups" , nil )
	if status != fiber.StatusOK { t.Fatalf( "groups: %d %v" , status , reply ) }
	found := false
	for _ , each := range reply[ "groups" ].([]any ) {
		group := each.( map[ string ]any )
		if group[ "iid" ] != iid { continue }
		found = true
		if len( group[ "apps" ].([]any ) ) != 1 || len( group[ "admins" ].([]any ) ) != 1 { t.Fatalf( "group row: %v" , group ) }
	}
	if found == false { t.Fatalf( "the new group is not listed: %v" , reply ) }

	// Adding the failing app later, now that it has room, works; the good one is refused as already there.
	full.lock.Lock()
	full.createStatus , full.createBody = http.StatusCreated , `{"iid":"ifullfullfull","admin_user_id":42,"login_path":"/login/x","portal_key":{"id":"pk","credential":"ifullfullfull.pk.s"}}`
	full.lock.Unlock()
	if status , reply = send( t , owner , "/api/owner/groups/" + iid + "/apps" , fiber.Map{ "app_ids": []uint64{ good_id } } ); status != fiber.StatusConflict {
		t.Fatalf( "an app the group has: %d %v" , status , reply )
	}
	status , reply = send( t , owner , "/api/owner/groups/" + iid + "/apps" , fiber.Map{ "app_ids": []uint64{ full_id } } )
	if status != fiber.StatusOK || reply[ "apps" ].([]any )[ 0 ].( map[ string ]any )[ "ok" ] != true { t.Fatalf( "add the app later: %d %v" , status , reply )	}
	if projects , _ = projectsOf( t , fixture , iid ); len( projects ) != 2 { t.Fatalf( "projects after adding: %+v" , projects ) }
}

func TestAddGroupAppsRefusesAnAppTheGroupAlreadyHas( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner := controlOwner( t , fixture )
	app := newControlFake( t , "c" , "iappappappap" , 7 )
	app_id := addFakeControlApp( t , owner , "App" , app )
	status , reply := send( t , owner , "/api/owner/groups" , fiber.Map{ "name" : "Team" , "admin_name": "Ada" , "app_ids": []uint64{ app_id } } )
	if status != fiber.StatusCreated { t.Fatalf( "create: %d %v" , status , reply ) }
	iid := reply[ "iid" ].( string )
	made := len( app.calls )

	status , reply = send( t , owner , "/api/owner/groups/" + iid + "/apps" , fiber.Map{ "app_ids": []uint64{ app_id } } )
	if status != fiber.StatusConflict { t.Fatalf( "same app twice: %d %v" , status , reply ) }
	app.lock.Lock()
	again := 0
	for _ , call := range app.calls[ made: ] {
		if call == "POST /api/owner/instances" { again++ }
	}
	app.lock.Unlock()
	if again != 0 { t.Fatal( "an instance was made anyway" ) }
	if projects , _ := projectsOf( t , fixture , iid ); len( projects ) != 1 { t.Fatalf( "projects: %+v" , projects ) }

	// An unknown group, an unknown app and an empty list.
	if status , _ = send( t , owner , "/api/owner/groups/aaaaaaaaaaaa/apps" , fiber.Map{ "app_ids": []uint64{ app_id } } ); status != fiber.StatusNotFound { t.Fatalf( "unknown group: %d" , status ) }
	if status , _ = send( t , owner , "/api/owner/groups/" + iid + "/apps" , fiber.Map{ "app_ids": []uint64{ 999 } } ); status != fiber.StatusNotFound { t.Fatalf( "unknown app: %d" , status ) }
}

func TestCreateGroupNeedsAnAdminName( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner := controlOwner( t , fixture )
	status , reply := send( t , owner , "/api/owner/groups" , fiber.Map{ "name": "Lab" , "admin_name": "   " , "app_ids": []uint64{} } )
	if status != fiber.StatusBadRequest { t.Fatalf( "blank admin: %d %v" , status , reply ) }
	if len( fixture.handlers.Instances.List() ) != 1 { t.Fatal( "a group was made with no admin" ) }
}

// ---- Opening a group's app as its admin ------------------------------------

// instanceAdminApp is a group's app instance in the catalog, with alice on it
// as the app instance's instance_admin 5, and the capability listed only
// when capable.
func instanceAdminProject( t *testing.T , fixture *authFixture , app *fakeApp , capable bool ) ( project *models.Project ) {
	t.Helper()
	sealed , err := models.SealRemoteKey( fixture.cfg.SecretKey , "iabcdefghijk.pk.portalsecret" )
	if err != nil { t.Fatal( err ) }
	project , err = models.CreateProject( fixture.store , models.ProjectFields{ Name: "Board" , BaseURL: app.server.URL , Listed: true } , sealed )
	if err != nil { t.Fatal( err ) }
	capabilities := []string{ remote.CapInstances }
	if capable { capabilities = append( capabilities , remote.CapInstanceAdminSignIn ) }
	if err = models.RecordContract( fixture.store , project.ID , "1" , 4 , capabilities , models.KeyFacts{ AccountID: 7 , Kind: remote.KindService , Scope: "iabcdefghijk" } ); err != nil { t.Fatal( err ) }
	if _ , err = models.RecordCheck( fixture.store , project.ID , models.HealthUp , models.KeyOK , "" ); err != nil { t.Fatal( err ) }
	if _ , err = models.AddMembership( fixture.store , models.Membership{ UserID: fixture.alice.ID , ProjectID: project.ID , RemoteUserID: 5 , RemoteName: "Alice there" , RemoteRole: "instance_admin" , Via: models.ViaJoined } , true ); err != nil { t.Fatal( err ) }
	if project , err = models.SetUserAllowed( fixture.store , project.ID , fixture.alice.ID , true ); err != nil { t.Fatal( err ) }
	return
}

func TestInstanceAdminOpensOnlyWhereTheAppCanSignThemIn( t *testing.T ) {
	fixture := newAuthFixture( t )
	alice := fixture.signIn( t , fixture.alice.ID )

	old := newFakeApp( t )
	behind := instanceAdminProject( t , fixture , old , false )
	status , reply := send( t , alice , "/api/projects/" + idText( behind.ID ) + "/open" , fiber.Map{} )
	if status != fiber.StatusConflict { t.Fatalf( "open without the capability: %d %v" , status , reply ) }
	if old.called( "/reissue-login" ) { t.Fatal( "the app was asked for a link anyway" ) }

	app := newFakeApp( t )
	capable := instanceAdminProject( t , fixture , app , true )
	status , reply = send( t , alice , "/api/projects/" + idText( capable.ID ) + "/open" , fiber.Map{} )
	if status != fiber.StatusOK || reply[ "login_url" ] != app.server.URL + "/login/fresh.link" { t.Fatalf( "open with the capability: %d %v" , status , reply ) }
	if app.called( "POST /api/admin/users/5/reissue-login" ) == false { t.Fatalf( "no reissue-login for account 5: %v" , app.calls ) }
}

func TestAnOfflineAppInstanceIsAWaitNotAFailure( t *testing.T ) {
	fixture := newAuthFixture( t )
	alice := fixture.signIn( t , fixture.alice.ID )
	server := httptest.NewServer( http.HandlerFunc( func( writer http.ResponseWriter , request *http.Request ) {
		writer.Header().Set( "Content-Type" , "application/json" )
		if strings.HasSuffix( request.URL.Path , "/reissue-login" ) {
			writer.WriteHeader( http.StatusConflict )
			_ , _ = io.WriteString( writer , `{"error":"restoring","code":"instance_offline"}` )
			return
		}
		_ , _ = io.WriteString( writer , `{"ok":true}` )
	} ) )
	t.Cleanup( server.Close )
	app := &fakeApp{ server: server }
	project := instanceAdminProject( t , fixture , app , true )
	status , reply := send( t , alice , "/api/projects/" + idText( project.ID ) + "/open" , fiber.Map{} )
	if status != fiber.StatusServiceUnavailable || strings.Contains( toJSON( reply ) , "restored" ) == false { t.Fatalf( "offline instance: %d %v" , status , reply ) }
}

func toJSON( value any ) ( text string ) {
	raw , _ := json.Marshal( value )
	text = string( raw )
	return
}
