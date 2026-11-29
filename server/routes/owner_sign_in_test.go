package routes

import (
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

// owner_sign_in: the portal's owner joins and opens every app as that app's
// owner, never as an account the portal makes for them.

// ownerApp is a catalog app whose owner did (or did not) let the portal's
// account sign them in.
type ownerApp struct {
	server  *httptest.Server
	lock    sync.Mutex
	calls   []string
	allowed bool
}

func newOwnerApp( t *testing.T , allowed bool ) ( app *ownerApp ) {
	t.Helper()
	app = &ownerApp{ allowed: allowed }
	app.server = httptest.NewServer( http.HandlerFunc( func( writer http.ResponseWriter , request *http.Request ) {
		app.lock.Lock()
		app.calls = append( app.calls , request.Method + " " + request.URL.Path )
		allowed := app.allowed
		app.lock.Unlock()
		writer.Header().Set( "Content-Type" , "application/json" )
		var reply any = map[string]any{ "ok": true }
		switch {
		case request.URL.Path == "/api/portal/owner-login-link" && allowed == false:
			writer.WriteHeader( http.StatusForbidden )
			reply = map[string]any{ "error": "the owner has not let this account sign them in" , "code": "forbidden" }
		case request.URL.Path == "/api/portal/owner-login-link":
			reply = map[string]any{ "user_id": 1 , "login_path": "/login/owner.link" }
		case request.Method == http.MethodPost && request.URL.Path == "/api/admin/users":
			writer.WriteHeader( http.StatusCreated )
			reply = map[string]any{ "user_id": 9 , "login_path": "/login/new.account" }
		case strings.HasSuffix( request.URL.Path , "/reissue-login" ):
			reply = map[string]any{ "login_path": "/login/fresh.link" }
		}
		json.NewEncoder( writer ).Encode( reply )
	} ) )
	t.Cleanup( app.server.Close )
	return
}

func ( app *ownerApp ) called( call string ) ( result bool ) {
	app.lock.Lock()
	defer app.lock.Unlock()
	for _ , made := range app.calls {
		if made == call { result = true }
	}
	return
}

// ownerProject is app in the catalog with the portal's key, and with
// owner_sign_in listed when capable.
func ownerProject( t *testing.T , fixture *authFixture , app *ownerApp , capable bool ) ( project *models.Project ) {
	t.Helper()
	sealed , err := models.SealRemoteKey( fixture.cfg.SecretKey , "portalkey.secretsecretsecret" )
	if err != nil { t.Fatal( err ) }
	project , err = models.CreateProject( fixture.store , models.ProjectFields{ Name: "Board" , BaseURL: app.server.URL , Listed: true } , sealed )
	if err != nil { t.Fatal( err ) }
	capabilities := []string{ remote.CapKeyMinting }
	if capable { capabilities = append( capabilities , remote.CapOwnerSignIn ) }
	if err = models.RecordContract( fixture.store , project.ID , "1" , 3 , capabilities , models.KeyFacts{ AccountID: 7 , Kind: remote.KindService } ); err != nil { t.Fatal( err ) }
	if _ , err = models.RecordCheck( fixture.store , project.ID , models.HealthUp , models.KeyOK , "" ); err != nil { t.Fatal( err ) }
	if project , err = models.GetProject( fixture.store , project.ID ); err != nil { t.Fatal( err ) }
	return
}

func TestTheOwnerJoinsAsTheAppsOwner( t *testing.T ) {
	fixture := newAuthFixture( t )
	app := newOwnerApp( t , true )
	project := ownerProject( t , fixture , app , true )
	owner := fixture.signIn( t , fixture.owner.ID )

	status , reply := send( t , owner , "/api/projects/" + idText( project.ID ) + "/join" , fiber.Map{} )
	if status != fiber.StatusOK || reply[ "login_url" ] != app.server.URL + "/login/owner.link" { t.Fatalf( "join: %d %v" , status , reply ) }
	if app.called( "POST /api/admin/users" ) { t.Fatal( "an account was made for the owner" ) }
	membership , err := models.GetMembership( fixture.store , fixture.owner.ID , project.ID )
	if err != nil || membership.Via != models.ViaOwner || membership.RemoteUserID != 1 { t.Fatalf( "membership: %+v %v" , membership , err ) }

	// Open signs them in the same way.
	status , reply = send( t , owner , "/api/projects/" + idText( project.ID ) + "/open" , fiber.Map{} )
	if status != fiber.StatusOK || reply[ "login_url" ] != app.server.URL + "/login/owner.link" { t.Fatalf( "open: %d %v" , status , reply ) }
	if app.called( "POST /api/admin/users/1/reissue-login" ) { t.Fatal( "open reissued through the admin route" ) }
}

func TestTheOwnerIsToldToSwitchItOnWhenTheAppCannot( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner := fixture.signIn( t , fixture.owner.ID )

	// An app from before owner_sign_in, and one whose owner left it off.
	old := newOwnerApp( t , true )
	off := newOwnerApp( t , false )
	for _ , project := range []*models.Project{ ownerProject( t , fixture , old , false ) , ownerProject( t , fixture , off , true ) } {
		status , reply := send( t , owner , "/api/projects/" + idText( project.ID ) + "/join" , fiber.Map{} )
		if status != fiber.StatusConflict || strings.Contains( jsonText( reply ) , "Sign me in from ProjectPortal" ) == false { t.Fatalf( "join: %d %v" , status , reply ) }
		if _ , err := models.GetMembership( fixture.store , fixture.owner.ID , project.ID ); err == nil { t.Fatal( "a membership was kept" ) }
	}
	if old.called( "POST /api/admin/users" ) || off.called( "POST /api/admin/users" ) { t.Fatal( "an account was made for the owner" ) }
	if old.called( "POST /api/portal/owner-login-link" ) { t.Fatal( "an app without the capability was asked" ) }
}

func TestTheOwnersOldAccountMovesOntoTheOwner( t *testing.T ) {
	fixture := newAuthFixture( t )
	app := newOwnerApp( t , true )
	project := ownerProject( t , fixture , app , true )
	if _ , err := models.AddMembership( fixture.store , models.Membership{ UserID: fixture.owner.ID , ProjectID: project.ID , RemoteUserID: 9 , RemoteName: "Owner" , RemoteRole: "user" , Via: models.ViaJoined , Favorite: true } , true ); err != nil { t.Fatal( err ) }
	owner := fixture.signIn( t , fixture.owner.ID )

	status , reply := send( t , owner , "/api/projects/" + idText( project.ID ) + "/open" , fiber.Map{} )
	if status != fiber.StatusOK || reply[ "login_url" ] != app.server.URL + "/login/owner.link" { t.Fatalf( "open: %d %v" , status , reply ) }
	membership , _ := models.GetMembership( fixture.store , fixture.owner.ID , project.ID )
	if membership.Via != models.ViaOwner || membership.RemoteUserID != 1 || membership.Favorite == false { t.Fatalf( "not moved: %+v" , membership ) }
	if app.called( "POST /api/admin/users/9/reissue-login" ) { t.Fatal( "signed into the old account" ) }
}

func TestSomeoneElseStillJoinsAsAnAccountOfTheirOwn( t *testing.T ) {
	fixture := newAuthFixture( t )
	app := newOwnerApp( t , true )
	project := ownerProject( t , fixture , app , true )
	if _ , err := models.SetUserAllowed( fixture.store , project.ID , fixture.alice.ID , true ); err != nil { t.Fatal( err ) }
	alice := fixture.signIn( t , fixture.alice.ID )

	status , reply := send( t , alice , "/api/projects/" + idText( project.ID ) + "/join" , fiber.Map{} )
	if status != fiber.StatusOK || reply[ "login_url" ] != app.server.URL + "/login/new.account" { t.Fatalf( "join: %d %v" , status , reply ) }
	if app.called( "POST /api/portal/owner-login-link" ) { t.Fatal( "asked for the owner's link for someone else" ) }
}

// The app side: this app as a catalog app, its owner letting the portal in.
func TestThePortalSignsTheOwnerInOnlyOnceAllowed( t *testing.T ) {
	fixture := newAuthFixture( t )
	credential , _ , service , err := models.ConnectPortal( fixture.store , fixture.owner.ID , models.DefaultPortalName , 24 * time.Hour )
	if err != nil { t.Fatal( err ) }
	path := "/api/portal/owner-login-link"

	if status , reply := fixture.withKey( t , credential , http.MethodGet , "/api/me" , nil ); status != fiber.StatusOK || strings.Contains( jsonText( reply[ "capabilities" ] ) , "owner_sign_in" ) == false {
		t.Fatalf( "capability: %d %v" , status , reply )
	}
	if status , reply := fixture.withKey( t , credential , http.MethodPost , path , fiber.Map{} ); status != fiber.StatusForbidden { t.Fatalf( "before allowed: %d %v" , status , reply ) }

	// Only the owner switches it on.
	second , _ := models.CreateUser( fixture.store , "Second admin" , models.RoleAdmin )
	if status , reply := send( t , fixture.signIn( t , second.ID ) , "/api/owner/portal/owner-sign-in" , fiber.Map{ "user_id": service.ID , "on": true } ); status == fiber.StatusOK { t.Fatalf( "a second admin switched it on: %v" , reply ) }
	owner := fixture.signIn( t , fixture.owner.ID )
	if status , reply := send( t , owner , "/api/owner/portal/owner-sign-in" , fiber.Map{ "user_id": fixture.alice.ID , "on": true } ); status != fiber.StatusNotFound { t.Fatalf( "a person's account: %d %v" , status , reply ) }
	if status , reply := send( t , owner , "/api/owner/portal/owner-sign-in" , fiber.Map{ "user_id": service.ID , "on": true } ); status != fiber.StatusOK { t.Fatalf( "on: %d %v" , status , reply ) }

	status , reply := fixture.withKey( t , credential , http.MethodPost , path , fiber.Map{} )
	if status != fiber.StatusOK || uint64( reply[ "user_id" ].( float64 ) ) != fixture.owner.ID { t.Fatalf( "link: %d %v" , status , reply ) }
	if fixture.loginWith( t , reply[ "login_path" ].( string ) ) == false { t.Fatal( "the link did not sign the owner in" ) }

	// A person's admin key, even the owner's, is not the portal's.
	own , _ , err := models.IssueAPIKey( fixture.store , fixture.owner.ID , "mine" , models.RoleAdmin , 0 )
	if err != nil { t.Fatal( err ) }
	if status , reply = fixture.withKey( t , own , http.MethodPost , path , fiber.Map{} ); status != fiber.StatusForbidden { t.Fatalf( "a person's key: %d %v" , status , reply ) }

	// Off again stops it.
	if status , reply = send( t , owner , "/api/owner/portal/owner-sign-in" , fiber.Map{ "user_id": service.ID , "on": false } ); status != fiber.StatusOK { t.Fatalf( "off: %d %v" , status , reply ) }
	if status , reply = fixture.withKey( t , credential , http.MethodPost , path , fiber.Map{} ); status != fiber.StatusForbidden { t.Fatalf( "after off: %d %v" , status , reply ) }
}

func jsonText( value any ) ( text string ) {
	encoded , _ := json.Marshal( value )
	text = string( encoded )
	return
}
