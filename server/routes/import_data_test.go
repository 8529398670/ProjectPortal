package routes

import (
	json "encoding/json"
	http "net/http"
	httptest "net/http/httptest"
	strings "strings"
	sync "sync"
	testing "testing"

	fiber "github.com/gofiber/fiber/v3"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
)

// dataApp is a catalog app that copies data between its accounts
// (user_data_copy) and remembers each copy it was asked for.
type dataApp struct {
	server *httptest.Server
	lock   sync.Mutex
	copies []map[string]any
	paths  []string
}

func newDataApp( t *testing.T ) ( app *dataApp ) {
	t.Helper()
	app = &dataApp{}
	app.server = httptest.NewServer( http.HandlerFunc( func( writer http.ResponseWriter , request *http.Request ) {
		writer.Header().Set( "Content-Type" , "application/json" )
		var reply any = map[string]any{ "ok": true }
		switch {
		case request.Method == http.MethodPost && request.URL.Path == "/api/admin/users":
			writer.WriteHeader( http.StatusCreated )
			reply = map[string]any{ "user_id": 21 , "login_path": "/login/new.account" }
		case request.Method == http.MethodPost && strings.HasSuffix( request.URL.Path , "/copy-from" ):
			body := map[string]any{}
			_ = json.NewDecoder( request.Body ).Decode( &body )
			app.lock.Lock()
			app.copies = append( app.copies , body )
			app.paths = append( app.paths , request.URL.Path )
			app.lock.Unlock()
			reply = map[string]any{
				"dry_run": body[ "dry_run" ],
				"parts": []map[string]any{
					{ "name": "files" , "copied": 1 , "merged": 0 , "skipped": 0 , "clashes": []string{} },
					{ "name": "playlists" , "copied": 2 , "merged": 1 , "skipped": 0 , "clashes": []string{ "Favorites" } },
				},
				"not_copied": []map[string]any{ { "name": "games" , "reason": "shared with other players" } },
			}
		}
		json.NewEncoder( writer ).Encode( reply )
	} ) )
	t.Cleanup( app.server.Close )
	return
}

func ( app *dataApp ) asked() ( copies []map[string]any , paths []string ) {
	app.lock.Lock()
	defer app.lock.Unlock()
	copies , paths = append( copies , app.copies... ) , append( paths , app.paths... )
	return
}

// withCapabilities records what an app said it can do, as a check would.
func withCapabilities( t *testing.T , store *db.Store , project_id uint64 , capabilities ...string ) {
	t.Helper()
	err := store.UpdateValue( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , func() any { return &models.Project{} } , func( item any ) ( mutate_err error ) {
		item.( *models.Project ).Capabilities = capabilities
		return
	} )
	if err != nil { t.Fatal( err ) }
}

// dataProject puts app in the catalog, able to copy data, with alice on it
// as account 5 there.
func dataProject( t *testing.T , fixture *authFixture , app *dataApp , name string ) ( project *models.Project ) {
	t.Helper()
	sealed , err := models.SealRemoteKey( fixture.cfg.SecretKey , "portalkey.secretsecretsecret" )
	if err != nil { t.Fatal( err ) }
	project , err = models.CreateProject( fixture.store , models.ProjectFields{ Name: name , BaseURL: app.server.URL , Listed: true } , sealed )
	if err != nil { t.Fatal( err ) }
	withCapabilities( t , fixture.store , project.ID , remote.CapUserDataCopy )
	_ , err = models.AddMembership( fixture.store , models.Membership{ UserID: fixture.alice.ID , ProjectID: project.ID , RemoteUserID: 5 , RemoteName: "Alice there" , RemoteRole: "user" , Via: models.ViaLinked } , true )
	if err != nil { t.Fatal( err ) }
	return
}

func TestDuplicateCopiesDataWhereTheAppCan( t *testing.T ) {
	fixture := newAuthFixture( t )
	app := newDataApp( t )
	capable := dataProject( t , fixture , app , "Media" )
	older := catalogProject( t , fixture , newFakeApp( t ) )
	withCapabilities( t , fixture.store , older.ID , remote.CapViewerRole )
	owner := fixture.signIn( t , fixture.owner.ID )

	status , reply := send( t , owner , duplicatePath( fixture.alice.ID ) , fiber.Map{ "copy_data": true , "dry_run": true } )
	if status != fiber.StatusOK { t.Fatalf( "dry run: %d %v" , status , reply ) }
	if row := appRow( reply , capable.ID ); row[ "data" ] != dataWillCopy { t.Fatalf( "capable, dry run: %v" , row ) }
	if copies , _ := app.asked(); len( copies ) != 0 { t.Fatal( "a dry run copied data" ) }

	status , reply = send( t , owner , duplicatePath( fixture.alice.ID ) , fiber.Map{ "copy_data": true } )
	if status != fiber.StatusOK { t.Fatalf( "duplicate: %d %v" , status , reply ) }
	row := appRow( reply , capable.ID )
	if row[ "status" ] != duplicateAdded || row[ "data" ] != dataCopied || row[ "data_count" ].( float64 ) != 4 { t.Fatalf( "capable: %v" , row ) }
	if strings.Contains( row[ "data_note" ].( string ) , "games" ) == false { t.Fatalf( "the left-out part is not named: %v" , row ) }
	copies , paths := app.asked()
	if len( copies ) != 1 || paths[ 0 ] != "/api/admin/users/21/copy-from" || copies[ 0 ][ "from_user_id" ].( float64 ) != 5 || copies[ 0 ][ "dry_run" ] != false {
		t.Fatalf( "copy asked: %v %v" , paths , copies )
	}
	if row := appRow( reply , older.ID ); row[ "status" ] != duplicateAdded || row[ "data" ] != dataNotSupported { t.Fatalf( "older app: %v" , row ) }

	// Without copy_data nothing is copied.
	if status , reply = send( t , owner , duplicatePath( fixture.alice.ID ) , fiber.Map{} ); status != fiber.StatusOK || appRow( reply , capable.ID )[ "data" ] != dataOff { t.Fatalf( "no copy_data: %d %v" , status , reply ) }
	if copies , _ := app.asked(); len( copies ) != 1 { t.Fatal( "copied without copy_data" ) }
}

func TestImportDataCopiesBetweenTwoPeople( t *testing.T ) {
	fixture := newAuthFixture( t )
	app := newDataApp( t )
	shared := dataProject( t , fixture , app , "Media" )
	only_alice := dataProject( t , fixture , newDataApp( t ) , "Notes" )
	older := catalogProject( t , fixture , newFakeApp( t ) )
	bo , err := models.CreateUser( fixture.store , "Bo" , models.RoleUser )
	if err != nil { t.Fatal( err ) }
	for _ , project_id := range []uint64{ shared.ID , older.ID } {
		if _ , err = models.AddMembership( fixture.store , models.Membership{ UserID: bo.ID , ProjectID: project_id , RemoteUserID: 7 , RemoteRole: "user" , Via: models.ViaLinked } , true ); err != nil { t.Fatal( err ) }
	}
	path := "/api/admin/users/" + idText( bo.ID ) + "/import-from"
	owner := fixture.signIn( t , fixture.owner.ID )

	status , reply := send( t , owner , path , fiber.Map{ "from_user_id": fixture.alice.ID , "dry_run": true , "on_name_clash": "merge" } )
	if status != fiber.StatusOK { t.Fatalf( "dry run: %d %v" , status , reply ) }
	if row := appRow( reply , shared.ID ); row[ "status" ] != importWillCopy || len( row[ "parts" ].( []any ) ) != 2 { t.Fatalf( "shared, dry run: %v" , row ) }
	copies , paths := app.asked()
	if len( copies ) != 1 || copies[ 0 ][ "dry_run" ] != true || copies[ 0 ][ "on_name_clash" ] != "merge" || paths[ 0 ] != "/api/admin/users/7/copy-from" { t.Fatalf( "dry run asked: %v %v" , paths , copies ) }

	status , reply = send( t , owner , path , fiber.Map{ "from_user_id": fixture.alice.ID } )
	if status != fiber.StatusOK { t.Fatalf( "import: %d %v" , status , reply ) }
	if row := appRow( reply , shared.ID ); row[ "status" ] != importCopied { t.Fatalf( "shared: %v" , row ) }
	if copies , _ = app.asked(); len( copies ) != 2 || copies[ 1 ][ "dry_run" ] != false || copies[ 1 ][ "on_name_clash" ] != "suffix" { t.Fatalf( "import asked: %v" , copies ) }
	if row := appRow( reply , only_alice.ID ); row[ "status" ] != importSkipped || strings.Contains( row[ "note" ].( string ) , "not on this app" ) == false { t.Fatalf( "only alice's: %v" , row ) }
	if row := appRow( reply , older.ID ); row[ "status" ] != importSkipped || strings.Contains( row[ "note" ].( string ) , "upgrade" ) == false { t.Fatalf( "older app: %v" , row ) }

	// Refusals.
	if status , reply := send( t , owner , path , fiber.Map{ "from_user_id": bo.ID } ); status != fiber.StatusBadRequest { t.Fatalf( "from itself: %d %v" , status , reply ) }
	if status , reply := send( t , owner , path , fiber.Map{ "from_user_id": fixture.alice.ID , "on_name_clash": "replace" } ); status != fiber.StatusBadRequest { t.Fatalf( "a bad clash mode: %d %v" , status , reply ) }
	if status , reply := send( t , owner , path , fiber.Map{ "from_user_id": fixture.owner.ID } ); status != fiber.StatusConflict { t.Fatalf( "from the owner: %d %v" , status , reply ) }
	if status , reply := send( t , owner , path , fiber.Map{ "from_user_id": 9999 } ); status != fiber.StatusNotFound { t.Fatalf( "no such source: %d %v" , status , reply ) }
	as_bo := fixture.signIn( t , bo.ID )
	if status , reply := send( t , as_bo , path , fiber.Map{ "from_user_id": fixture.alice.ID } ); status != fiber.StatusForbidden && status != fiber.StatusNotFound { t.Fatalf( "a user: %d %v" , status , reply ) }
	if copies , _ = app.asked(); len( copies ) != 2 { t.Fatal( "a refused import reached the app" ) }
}
