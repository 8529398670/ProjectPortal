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
)

// lossyApp is a catalog app where accounts can be missing: only the ids in
// accounts exist, and any other answers 404.
type lossyApp struct {
	server   *httptest.Server
	lock     sync.Mutex
	accounts map[string]bool
	hidden   bool // lists every account but answers 404 to reissue-login
	made     []map[string]any
}

func newLossyApp( t *testing.T ) ( app *lossyApp ) {
	t.Helper()
	app = &lossyApp{ accounts: map[string]bool{ "1": true } }
	app.server = httptest.NewServer( http.HandlerFunc( func( writer http.ResponseWriter , request *http.Request ) {
		app.lock.Lock()
		defer app.lock.Unlock()
		writer.Header().Set( "Content-Type" , "application/json" )
		var reply any = map[string]any{ "ok": true }
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/api/admin/users":
			users := []map[string]any{ { "id": 1 , "display_name": "Owner" , "role": "admin" , "owner": true } }
			if app.hidden { users = append( users , map[string]any{ "id": 5 , "display_name": "Alice there" , "role": "user" } ) }
			reply = map[string]any{ "total": len( users ) , "users": users }
		case request.Method == http.MethodPost && request.URL.Path == "/api/admin/users":
			body := map[string]any{}
			_ = json.NewDecoder( request.Body ).Decode( &body )
			app.made = append( app.made , body )
			app.accounts[ "9" ] = true
			writer.WriteHeader( http.StatusCreated )
			reply = map[string]any{ "user_id": 9 , "login_path": "/login/new.account" }
		case strings.HasSuffix( request.URL.Path , "/reissue-login" ):
			id := strings.Split( request.URL.Path , "/" )[ 4 ]
			if app.accounts[ id ] {
				reply = map[string]any{ "login_path": "/login/fresh.link" }
			} else {
				writer.WriteHeader( http.StatusNotFound )
				reply = map[string]any{ "error": "no such user" , "code": "not_found" }
			}
		}
		json.NewEncoder( writer ).Encode( reply )
	} ) )
	t.Cleanup( app.server.Close )
	return
}

func ( app *lossyApp ) madeAccounts() ( made []map[string]any ) {
	app.lock.Lock()
	defer app.lock.Unlock()
	made = append( made , app.made... )
	return
}

// lossyProject has alice on app as account 5, which the app does not have.
func lossyProject( t *testing.T , fixture *authFixture , app *lossyApp , role string , expires_at *time.Time ) ( project *models.Project ) {
	t.Helper()
	project = catalogProject( t , fixture , &fakeApp{ server: app.server } )
	err := models.SyncRemoteAccount( fixture.store , project.ID , 5 , func( membership *models.Membership ) {
		membership.RemoteRole , membership.RemoteExpiresAt , membership.Favorite = role , expires_at , true
	} )
	if err != nil { t.Fatal( err ) }
	return
}

func TestOpenReplacesAnAccountDeletedInTheApp( t *testing.T ) {
	for _ , sample := range []struct{ had string ; gets string }{ { "user" , "user" } , { "viewer" , "viewer" } , { "admin" , "user" } } {
		fixture := newAuthFixture( t )
		app := newLossyApp( t )
		project := lossyProject( t , fixture , app , sample.had , nil )
		alice := fixture.signIn( t , fixture.alice.ID )
		path := "/api/projects/" + idText( project.ID ) + "/open"

		status , reply := send( t , alice , path , fiber.Map{} )
		if status != fiber.StatusOK || strings.HasSuffix( reply[ "login_url" ].( string ) , "/login/new.account" ) == false { t.Fatalf( "%s: open: %d %v" , sample.had , status , reply ) }
		membership , err := models.GetMembership( fixture.store , fixture.alice.ID , project.ID )
		if err != nil || membership.RemoteUserID != 9 || membership.RemoteRole != sample.gets || membership.Favorite == false { t.Fatalf( "%s: membership: %+v %v" , sample.had , membership , err ) }

		// The next one uses the account just made.
		status , reply = send( t , alice , path , fiber.Map{} )
		if status != fiber.StatusOK || strings.HasSuffix( reply[ "login_url" ].( string ) , "/login/fresh.link" ) == false { t.Fatalf( "%s: open again: %d %v" , sample.had , status , reply ) }
		made := app.madeAccounts()
		if len( made ) != 1 || made[ 0 ][ "role" ] != sample.gets || made[ 0 ][ "display_name" ] != "Alice" { t.Fatalf( "%s: made: %v" , sample.had , made ) }
	}
}

func TestJoinAgainReplacesAnAccountDeletedInTheApp( t *testing.T ) {
	fixture := newAuthFixture( t )
	app := newLossyApp( t )
	project := lossyProject( t , fixture , app , "user" , nil )
	if err := models.LeaveProject( fixture.store , fixture.alice.ID , project.ID ); err != nil { t.Fatal( err ) }
	alice := fixture.signIn( t , fixture.alice.ID )

	status , reply := send( t , alice , "/api/projects/" + idText( project.ID ) + "/join" , fiber.Map{} )
	if status != fiber.StatusOK { t.Fatalf( "join: %d %v" , status , reply ) }
	membership , err := models.GetMembership( fixture.store , fixture.alice.ID , project.ID )
	if err != nil || membership.Active() == false || membership.RemoteUserID != 9 { t.Fatalf( "membership: %+v %v" , membership , err ) }
}

// An account that expired there, or is still listed, is not replaced.
func TestOpenDoesNotReplaceWhatIsNotLost( t *testing.T ) {
	past := time.Now().Add( -time.Hour )
	for name , sample := range map[string]struct{ hidden bool ; expires_at *time.Time }{ "expired": { false , &past } , "still listed": { true , nil } } {
		fixture := newAuthFixture( t )
		app := newLossyApp( t )
		app.hidden = sample.hidden
		project := lossyProject( t , fixture , app , "user" , sample.expires_at )
		alice := fixture.signIn( t , fixture.alice.ID )
		status , reply := send( t , alice , "/api/projects/" + idText( project.ID ) + "/open" , fiber.Map{} )
		if status != fiber.StatusFailedDependency || len( app.madeAccounts() ) != 0 { t.Fatalf( "%s: %d %v" , name , status , reply ) }
	}
}
