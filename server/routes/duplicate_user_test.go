package routes

import (
	testing "testing"
	time "time"

	fiber "github.com/gofiber/fiber/v3"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
	models "projectportal/server/models"
)

func duplicatePath( user_id uint64 ) ( path string ) {
	path = "/api/admin/users/" + idText( user_id ) + "/duplicate"
	return
}

func appRow( reply map[string]any , project_id uint64 ) ( row map[string]any ) {
	apps , _ := reply[ "apps" ].( []any )
	for _ , item := range apps {
		found , _ := item.( map[string]any )
		if id , _ := found[ "project_id" ].( float64 ); uint64( id ) == project_id { row = found }
	}
	return
}

func userCount( t *testing.T , store *db.Store ) ( count int ) {
	t.Helper()
	users , err := models.ListUsers( store )
	if err != nil { t.Fatal( err ) }
	count = len( users )
	return
}

func TestDuplicateCopiesTheAccountAndItsApps( t *testing.T ) {
	fixture := newAuthFixture( t )
	app := newFakeApp( t )
	project := catalogProject( t , fixture , app )
	if _ , err := models.SetFavorite( fixture.store , fixture.alice.ID , project.ID , true ); err != nil { t.Fatal( err ) }
	shortcuts := map[string]string{ "search": "Mod+k" }
	if err := models.SetShortcuts( fixture.store , fixture.alice.ID , shortcuts ); err != nil { t.Fatal( err ) }
	expires := time.Now().UTC().Add( 48 * time.Hour ).Truncate( time.Second )
	if _ , err := models.SetUserExpiry( fixture.store , fixture.alice.ID , fixture.owner.ID , &expires ); err != nil { t.Fatal( err ) }
	// A project alice is kept from: the copy is kept from it too.
	sealed , _ := models.SealRemoteKey( fixture.cfg.SecretKey , "otherkey.secretsecretsecret" )
	kept , err := models.CreateProject( fixture.store , models.ProjectFields{ Name: "Kept" , BaseURL: "http://127.0.0.1:1" , Listed: true } , sealed )
	if err != nil { t.Fatal( err ) }
	if _ , err = models.SetUserAllowed( fixture.store , kept.ID , fixture.alice.ID , false ); err != nil { t.Fatal( err ) }

	owner := fixture.signIn( t , fixture.owner.ID )
	status , reply := send( t , owner , duplicatePath( fixture.alice.ID ) , fiber.Map{} )
	if status != fiber.StatusOK { t.Fatalf( "duplicate: %d %v" , status , reply ) }
	if reply[ "display_name" ] != "Alice (copy)" || reply[ "role" ] != models.RoleUser { t.Fatalf( "name or role: %v" , reply ) }
	if credentialOf( reply ) == "" { t.Fatalf( "no login link: %v" , reply ) }
	row := appRow( reply , project.ID )
	if row == nil || row[ "status" ] != duplicateAdded { t.Fatalf( "board row: %v" , reply ) }
	if app.called( "POST /api/admin/users" ) == false { t.Fatal( "the app was not asked for an account" ) }

	copy_id := uint64( reply[ "user_id" ].( float64 ) )
	copied , err := models.GetUser( fixture.store , copy_id )
	if err != nil { t.Fatal( err ) }
	if copied.Shortcuts[ "search" ] != "Mod+k" { t.Fatalf( "shortcuts: %v" , copied.Shortcuts ) }
	if copied.ExpiresAt == nil || copied.ExpiresAt.Equal( expires ) == false { t.Fatalf( "expiry: %v" , copied.ExpiresAt ) }
	if copied.HasPassword() || copied.Username != "" || copied.PinHash != "" || copied.TwoFactorOn() { t.Fatal( "a sign-in credential was copied" ) }
	membership , err := models.GetMembership( fixture.store , copy_id , project.ID )
	if err != nil { t.Fatal( err ) }
	if membership.RemoteUserID != 9 || membership.RemoteRole != "user" || membership.Favorite == false { t.Fatalf( "membership: %+v" , membership ) }
	if kept , err = models.GetProject( fixture.store , kept.ID ); err != nil { t.Fatal( err ) }
	if kept.Allows( copy_id ) { t.Fatal( "the copy may use a project alice is kept from" ) }
	if fixture.loginWith( t , reply[ "login_path" ].( string ) ) == false { t.Fatal( "the copy's link does not sign in" ) }
}

func TestDuplicateDryRunChangesNothing( t *testing.T ) {
	fixture := newAuthFixture( t )
	app := newFakeApp( t )
	project := catalogProject( t , fixture , app )
	before := userCount( t , fixture.store )

	owner := fixture.signIn( t , fixture.owner.ID )
	status , reply := send( t , owner , duplicatePath( fixture.alice.ID ) , fiber.Map{ "dry_run": true , "display_name": "Alice two" } )
	if status != fiber.StatusOK { t.Fatalf( "dry run: %d %v" , status , reply ) }
	if reply[ "user_id" ].( float64 ) != 0 || reply[ "login_path" ] != "" || reply[ "display_name" ] != "Alice two" { t.Fatalf( "dry run reply: %v" , reply ) }
	if row := appRow( reply , project.ID ); row == nil || row[ "status" ] != duplicateWillAdd { t.Fatalf( "board row: %v" , reply ) }
	if userCount( t , fixture.store ) != before { t.Fatal( "a dry run made an account" ) }
	if app.called( "POST /api/admin/users" ) { t.Fatal( "a dry run made an account on the app" ) }
}

func TestDuplicateSkipsAndReportsAppsThatFail( t *testing.T ) {
	fixture := newAuthFixture( t )
	board := catalogProject( t , fixture , newFakeApp( t ) )
	offline_app := newFakeApp( t )
	offline := catalogProject( t , fixture , offline_app )
	offline_app.server.Close()
	left_out := catalogProject( t , fixture , newFakeApp( t ) )

	owner := fixture.signIn( t , fixture.owner.ID )
	status , reply := send( t , owner , duplicatePath( fixture.alice.ID ) , fiber.Map{ "skip_project_ids": []uint64{ left_out.ID } } )
	if status != fiber.StatusOK { t.Fatalf( "duplicate: %d %v" , status , reply ) }
	if row := appRow( reply , board.ID ); row[ "status" ] != duplicateAdded { t.Fatalf( "board: %v" , row ) }
	if row := appRow( reply , offline.ID ); row[ "status" ] != duplicateFailed || row[ "note" ] == "" { t.Fatalf( "offline: %v" , row ) }
	if row := appRow( reply , left_out.ID ); row[ "status" ] != duplicateSkipped { t.Fatalf( "left out: %v" , row ) }
	copy_id := uint64( reply[ "user_id" ].( float64 ) )
	if _ , err := models.GetMembership( fixture.store , copy_id , offline.ID ); err == nil { t.Fatal( "a membership on the offline app" ) }
	if _ , err := models.GetMembership( fixture.store , copy_id , left_out.ID ); err == nil { t.Fatal( "a membership on a skipped app" ) }
}

func TestDuplicateRefusals( t *testing.T ) {
	fixture := newAuthFixture( t )
	bob , err := models.CreateUser( fixture.store , "Bob" , models.RoleAdmin )
	if err != nil { t.Fatal( err ) }
	cy , err := models.CreateUser( fixture.store , "Cy" , models.RoleAdmin )
	if err != nil { t.Fatal( err ) }
	service := &models.User{ DisplayName: "Portal" , Role: models.RoleAdmin , Kind: models.KindService , CreatedAt: time.Now().UTC() }
	err = fixture.store.Write( func( tx *db.Tx ) ( tx_err error ) {
		if service.ID , tx_err = tx.NextSequence( db.BucketUsers ); tx_err != nil { return }
		tx_err = tx.Put( db.BucketUsers , encryption.Uint64ToBytes( service.ID ) , service )
		return
	} )
	if err != nil { t.Fatal( err ) }
	before := userCount( t , fixture.store )

	owner := fixture.signIn( t , fixture.owner.ID )
	if status , reply := send( t , owner , duplicatePath( fixture.owner.ID ) , fiber.Map{} ); status != fiber.StatusConflict { t.Fatalf( "the owner: %d %v" , status , reply ) }
	if status , reply := send( t , owner , duplicatePath( service.ID ) , fiber.Map{} ); status != fiber.StatusConflict { t.Fatalf( "a service account: %d %v" , status , reply ) }
	if status , reply := send( t , owner , duplicatePath( 9999 ) , fiber.Map{} ); status != fiber.StatusNotFound { t.Fatalf( "no such user: %d %v" , status , reply ) }
	if status , reply := send( t , owner , duplicatePath( fixture.alice.ID ) , fiber.Map{ "display_name": string( make( []byte , 81 ) ) } ); status != fiber.StatusBadRequest { t.Fatalf( "a long name: %d %v" , status , reply ) }

	as_bob := fixture.signIn( t , bob.ID )
	if status , reply := send( t , as_bob , duplicatePath( cy.ID ) , fiber.Map{} ); status != fiber.StatusForbidden { t.Fatalf( "an admin by an admin: %d %v" , status , reply ) }
	as_alice := fixture.signIn( t , fixture.alice.ID )
	if status , reply := send( t , as_alice , duplicatePath( fixture.alice.ID ) , fiber.Map{} ); status != fiber.StatusForbidden && status != fiber.StatusNotFound { t.Fatalf( "a user: %d %v" , status , reply ) }
	if userCount( t , fixture.store ) != before { t.Fatal( "a refused duplicate made an account" ) }

	// An admin may duplicate a user.
	if status , reply := send( t , as_bob , duplicatePath( fixture.alice.ID ) , fiber.Map{} ); status != fiber.StatusOK { t.Fatalf( "a user by an admin: %d %v" , status , reply ) }
}

func TestOnlyTheOwnerCopiesAnInstanceAdmin( t *testing.T ) {
	if models.DuplicateRole( models.RoleInstanceAdmin , true ) != models.RoleInstanceAdmin { t.Fatal( "the owner's copy" ) }
	if models.DuplicateRole( models.RoleInstanceAdmin , false ) != models.RoleAdmin { t.Fatal( "an instance admin's own copy" ) }
	if models.DuplicateRole( models.RoleViewer , false ) != models.RoleViewer { t.Fatal( "a viewer" ) }
	long := string( make( []rune , 0 ) )
	for len( []rune( long ) ) < 90 { long += "é" }
	if name := models.DuplicateName( long ); models.ValidDisplayName( name ) == false { t.Fatalf( "long name: %d bytes" , len( name ) ) }
}
