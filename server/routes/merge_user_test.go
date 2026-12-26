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

	db "projectportal/server/db"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
)

// mergeApp is a catalog app that copies data and switches accounts off, and
// remembers in what order. failCopy makes the real copy fail.
type mergeApp struct {
	server   *httptest.Server
	lock     sync.Mutex
	calls    []string
	failCopy bool
}

func newMergeApp( t *testing.T ) ( app *mergeApp ) {
	t.Helper()
	app = &mergeApp{}
	app.server = httptest.NewServer( http.HandlerFunc( func( writer http.ResponseWriter , request *http.Request ) {
		body := map[string]any{}
		_ = json.NewDecoder( request.Body ).Decode( &body )
		writer.Header().Set( "Content-Type" , "application/json" )
		app.lock.Lock()
		defer app.lock.Unlock()
		if body[ "dry_run" ] != true { app.calls = append( app.calls , request.URL.Path ) }
		if strings.HasSuffix( request.URL.Path , "/copy-from" ) {
			if app.failCopy && body[ "dry_run" ] != true {
				writer.WriteHeader( http.StatusInternalServerError )
				return
			}
			json.NewEncoder( writer ).Encode( map[string]any{ "dry_run": body[ "dry_run" ] , "parts": []map[string]any{ { "name": "files" , "copied": 3 , "merged": 0 , "skipped": 0 , "clashes": []string{} } } , "not_copied": []any{} } )
			return
		}
		json.NewEncoder( writer ).Encode( map[string]any{ "ok": true } )
	} ) )
	t.Cleanup( app.server.Close )
	return
}

func ( app *mergeApp ) asked() ( calls []string ) {
	app.lock.Lock()
	defer app.lock.Unlock()
	calls = append( calls , app.calls... )
	return
}

func mergeProject( t *testing.T , fixture *authFixture , app *mergeApp , name string , accounts map[uint64]uint64 ) ( project *models.Project ) {
	t.Helper()
	sealed , err := models.SealRemoteKey( fixture.cfg.SecretKey , "portalkey.secretsecretsecret" )
	if err != nil { t.Fatal( err ) }
	if project , err = models.CreateProject( fixture.store , models.ProjectFields{ Name: name , BaseURL: app.server.URL , Listed: true } , sealed ); err != nil { t.Fatal( err ) }
	withCapabilities( t , fixture.store , project.ID , remote.CapUserDataCopy )
	for user_id , remote_id := range accounts {
		if _ , err = models.AddMembership( fixture.store , models.Membership{ UserID: user_id , ProjectID: project.ID , RemoteUserID: remote_id , RemoteRole: "user" , Via: models.ViaLinked , Tags: []string{ "t" + idText( user_id ) } } , true ); err != nil { t.Fatal( err ) }
	}
	return
}

func mergePath( user_id uint64 ) ( path string ) {
	path = "/api/admin/users/" + idText( user_id ) + "/merge-from"
	return
}

func newPerson( t *testing.T , fixture *authFixture , name string , role string ) ( user *models.User ) {
	t.Helper()
	user , err := models.CreateUser( fixture.store , name , role )
	if err != nil { t.Fatal( err ) }
	return
}

func whoIs( t *testing.T , client *browser ) ( user_id uint64 ) {
	t.Helper()
	_ , reply := client.do( t , http.MethodGet , "/api/me" , nil )
	id , _ := reply[ "user_id" ].( float64 )
	if id == 0 { id , _ = reply[ "id" ].( float64 ) }
	user_id = uint64( id )
	return
}

func TestMergeKeepsBothSignedInAndFollowsEachAppsChoice( t *testing.T ) {
	fixture := newAuthFixture( t )
	alice , bo := fixture.alice , newPerson( t , fixture , "Bo" , models.RoleUser )
	only , kept , off , same := newMergeApp( t ) , newMergeApp( t ) , newMergeApp( t ) , newMergeApp( t )
	only_bo := mergeProject( t , fixture , only , "Only" , map[uint64]uint64{ bo.ID: 7 } )
	keeps := mergeProject( t , fixture , kept , "Keeps" , map[uint64]uint64{ alice.ID: 5 , bo.ID: 7 } )
	switches := mergeProject( t , fixture , off , "Switches" , map[uint64]uint64{ alice.ID: 5 , bo.ID: 7 } )
	shared := mergeProject( t , fixture , same , "Shared" , map[uint64]uint64{ alice.ID: 5 , bo.ID: 5 } )
	if _ , err := models.LinkMemberships( fixture.store ); err != nil { t.Fatal( err ) }
	owner , as_alice , as_bo := fixture.signIn( t , fixture.owner.ID ) , fixture.signIn( t , alice.ID ) , fixture.signIn( t , bo.ID )
	key , _ , err := models.IssueAPIKey( fixture.store , bo.ID , "script" , models.RoleUser , time.Hour )
	if err != nil { t.Fatal( err ) }
	unused := fixture.link( t , bo.ID )

	// The dry run says it all and changes nothing.
	status , plan := send( t , owner , mergePath( alice.ID ) , fiber.Map{ "from_user_id": bo.ID , "dry_run": true } )
	if status != fiber.StatusOK { t.Fatalf( "dry run: %d %v" , status , plan ) }
	if plan[ "sessions" ].( float64 ) != 1 || plan[ "api_keys" ].( float64 ) != 1 || plan[ "login_links" ].( float64 ) != 1 || plan[ "role_rises" ] != false { t.Fatalf( "dry run counts: %v" , plan ) }
	if row := appRow( plan , switches.ID ); row[ "status" ] != mergeBoth || row[ "data" ] != importWillCopy || row[ "data_count" ].( float64 ) != 3 || row[ "can_switch_off" ] != true { t.Fatalf( "both, dry run: %v" , row ) }
	if appRow( plan , only_bo.ID )[ "status" ] != mergeMoves || appRow( plan , shared.ID )[ "status" ] != mergeShared { t.Fatalf( "dry run apps: %v" , plan[ "apps" ] ) }
	if whoIs( t , as_bo ) != bo.ID || len( off.asked() ) != 0 { t.Fatal( "a dry run changed something" ) }
	if _ , err = models.GetMembership( fixture.store , bo.ID , only_bo.ID ); err != nil { t.Fatal( "a dry run moved a membership" ) }

	// Only a spare can be switched off, and saying otherwise changes nothing.
	for _ , project_id := range []uint64{ only_bo.ID , shared.ID , 999 } {
		if status , reply := send( t , owner , mergePath( alice.ID ) , fiber.Map{ "from_user_id": bo.ID , "switch_off_project_ids": []uint64{ project_id } } ); status != fiber.StatusBadRequest { t.Fatalf( "switch off on %d: %d %v" , project_id , status , reply ) }
	}

	status , done := send( t , owner , mergePath( alice.ID ) , fiber.Map{ "from_user_id": bo.ID , "switch_off_project_ids": []uint64{ switches.ID } } )
	if status != fiber.StatusOK { t.Fatalf( "merge: %d %v" , status , done ) }
	if whoIs( t , as_bo ) != alice.ID || whoIs( t , as_alice ) != alice.ID { t.Fatal( "both browsers should be signed in as alice" ) }
	if status , reply := fixture.withKey( t , key , http.MethodGet , "/api/me" , nil ); status != fiber.StatusOK { t.Fatalf( "bo's key: %d %v" , status , reply ) }
	if fixture.loginWith( t , "/login/" + unused ) { t.Fatal( "bo's unused login link still signs in" ) }
	if _ , err = models.GetUser( fixture.store , bo.ID ); err == nil { t.Fatal( "bo is still there" ) }

	moved , err := models.GetMembership( fixture.store , alice.ID , only_bo.ID )
	if err != nil || moved.RemoteUserID != 7 { t.Fatalf( "the app only bo was on: %v %v" , moved , err ) }
	stays , err := models.GetMembership( fixture.store , alice.ID , keeps.ID )
	if err != nil || stays.RemoteUserID != 5 || len( stays.Tags ) != 2 { t.Fatalf( "the app both were on: %v %v" , stays , err ) }
	if left , _ := models.MembershipsOf( fixture.store , bo.ID ); len( left ) != 0 { t.Fatalf( "bo's memberships: %v" , left ) }

	if row := appRow( done , only_bo.ID ); row[ "status" ] != mergeMoved { t.Fatalf( "moved: %v" , row ) }
	if row := appRow( done , keeps.ID ); row[ "spare" ] != spareKept || row[ "data" ] != importCopied { t.Fatalf( "kept: %v" , row ) }
	if row := appRow( done , switches.ID ); row[ "spare" ] != spareOff { t.Fatalf( "switched off: %v" , row ) }
	if calls := kept.asked(); strings.Join( calls , " " ) != "/api/admin/users/5/copy-from" { t.Fatalf( "kept app asked: %v" , calls ) }
	if calls := off.asked(); strings.Join( calls , " " ) != "/api/admin/users/5/copy-from /api/admin/users/7/disabled" { t.Fatalf( "switched-off app asked: %v" , calls ) }
	if len( only.asked() ) != 0 || len( same.asked() ) != 0 { t.Fatal( "an app with no spare was asked something" ) }

	// The spare still shows as this person's.
	book , err := models.ReadPeople( fixture.store )
	if err != nil { t.Fatal( err ) }
	spare , into := book.Links[ models.Account{ ProjectID: keeps.ID , RemoteUserID: 7 }.Key() ] , book.Links[ models.Account{ RemoteUserID: alice.ID }.Key() ]
	if spare == nil || into == nil || spare.PersonID != into.PersonID { t.Fatalf( "the spare's person: %v, alice's: %v" , spare , into ) }
	if book.Links[ models.Account{ RemoteUserID: bo.ID }.Key() ] != nil { t.Fatal( "bo's portal account is still linked" ) }
}

func TestMergeLeavesASpareOnWhenItsDataDidNotCopy( t *testing.T ) {
	fixture := newAuthFixture( t )
	bo := newPerson( t , fixture , "Bo" , models.RoleUser )
	app := newMergeApp( t )
	app.failCopy = true
	project := mergeProject( t , fixture , app , "Media" , map[uint64]uint64{ fixture.alice.ID: 5 , bo.ID: 7 } )
	status , done := send( t , fixture.signIn( t , fixture.owner.ID ) , mergePath( fixture.alice.ID ) , fiber.Map{ "from_user_id": bo.ID , "switch_off_project_ids": []uint64{ project.ID } } )
	if status != fiber.StatusOK { t.Fatalf( "merge: %d %v" , status , done ) }
	if row := appRow( done , project.ID ); row[ "data" ] != importFailed || row[ "spare" ] != spareFailed { t.Fatalf( "row: %v" , row ) }
	for _ , call := range app.asked() { if strings.HasSuffix( call , "/disabled" ) { t.Fatal( "switched off a spare whose data was not copied" ) } }
}

// What was only ever a way to look at, or act as, the lower account does not
// become one into the higher.
func TestMergeDoesNotWidenKeysOrViewLinks( t *testing.T ) {
	fixture := newAuthFixture( t )
	bo , boss := newPerson( t , fixture , "Bo" , models.RoleAdmin ) , newPerson( t , fixture , "Boss" , models.RoleAdmin )
	_ , key , err := models.IssueAPIKey( fixture.store , bo.ID , "old admin key" , models.RoleAdmin , time.Hour )
	if err != nil { t.Fatal( err ) }
	if _ , err = models.SetAPIKeySignIn( fixture.store , key.ID , bo.ID , true ); err != nil { t.Fatal( err ) }
	if _ , err = models.SetUserRole( fixture.store , bo.ID , 0 , models.RoleUser ); err != nil { t.Fatal( err ) }
	err = fixture.store.Write( func( tx *db.Tx ) ( tx_err error ) {
		if tx_err = tx.Put( db.BucketViewLinks , []byte( "look" ) , &models.ViewLink{ ID: "look" , UserID: bo.ID } ); tx_err != nil { return }
		tx_err = tx.Put( db.BucketSessions , []byte( "looking" ) , &models.Session{ UserID: bo.ID , ViewLinkID: "look" , ExpiresAt: time.Now().Add( time.Hour ) } )
		return
	} )
	if err != nil { t.Fatal( err ) }

	status , done := send( t , fixture.signIn( t , fixture.owner.ID ) , mergePath( boss.ID ) , fiber.Map{ "from_user_id": bo.ID } )
	if status != fiber.StatusOK || done[ "role_rises" ] != true || done[ "view_links" ].( float64 ) != 1 { t.Fatalf( "merge: %d %v" , status , done ) }
	got , err := models.GetAPIKey( fixture.store , key.ID )
	if err != nil || got.UserID != boss.ID || got.Role != models.RoleUser || got.MaySignIn { t.Fatalf( "key: %+v %v" , got , err ) }
	if sessions := fixture.sessionsOf( t , boss.ID ); len( sessions ) != 0 { t.Fatalf( "a view link's session carried over: %v" , sessions ) }
	if fixture.store.Get( db.BucketViewLinks , []byte( "look" ) , &models.ViewLink{} ) == nil { t.Fatal( "the view link is still there" ) }
}

func TestMergeRefusals( t *testing.T ) {
	fixture := newAuthFixture( t )
	alice , bo := fixture.alice , newPerson( t , fixture , "Bo" , models.RoleUser )
	admin , other := newPerson( t , fixture , "Admin" , models.RoleAdmin ) , newPerson( t , fixture , "Other" , models.RoleAdmin )
	off := newPerson( t , fixture , "Off" , models.RoleUser )
	if err := models.SetUserDisabled( fixture.store , off.ID , true ); err != nil { t.Fatal( err ) }
	owner , as_admin , as_bo := fixture.signIn( t , fixture.owner.ID ) , fixture.signIn( t , admin.ID ) , fixture.signIn( t , bo.ID )
	before := userCount( t , fixture.store )
	for _ , each := range []struct {
		what   string
		client *browser
		into   uint64
		from   uint64
		status int
	}{
		{ "into itself" , owner , alice.ID , alice.ID , 400 },
		{ "the owner away" , owner , alice.ID , fixture.owner.ID , 400 },
		{ "into the owner" , owner , fixture.owner.ID , alice.ID , 409 },
		{ "the owner, by an admin" , as_admin , alice.ID , fixture.owner.ID , 409 },
		{ "a disabled account" , owner , alice.ID , off.ID , 409 },
		{ "into a disabled account" , owner , off.ID , alice.ID , 409 },
		{ "an admin merging themself away" , as_admin , alice.ID , admin.ID , 400 },
		{ "an admin merging into another admin" , as_admin , other.ID , alice.ID , 403 },
		{ "an admin merging another admin" , as_admin , alice.ID , other.ID , 403 },
		{ "no such account" , owner , alice.ID , 9999 , 404 },
		{ "a user" , as_bo , bo.ID , alice.ID , 403 },
	} {
		if status , reply := send( t , each.client , mergePath( each.into ) , fiber.Map{ "from_user_id": each.from } ); status != each.status { t.Errorf( "%s: %d %v, want %d" , each.what , status , reply , each.status ) }
	}
	if after := userCount( t , fixture.store ); after != before { t.Fatalf( "%d accounts, were %d" , after , before ) }
	// An admin may merge a user into their own account.
	if status , reply := send( t , as_admin , mergePath( admin.ID ) , fiber.Map{ "from_user_id": bo.ID } ); status != fiber.StatusOK { t.Fatalf( "into their own: %d %v" , status , reply ) }
}
