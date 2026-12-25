package routes

import (
	testing "testing"

	fiber "github.com/gofiber/fiber/v3"

	models "projectportal/server/models"
)

// The owner renames an instance's own account from the Directory: the person
// it is linked to follows while still called the old name, and the owner seat
// and service accounts keep theirs.
func TestRenamePortalUser( t *testing.T ) {
	fixture := newAuthFixture( t )
	owner := controlOwner( t , fixture )
	family , err := fixture.handlers.Instances.Create( "Family" )
	if err != nil { t.Fatal( err ) }
	store , release , err := fixture.handlers.Instances.Acquire( family.IID )
	if err != nil { t.Fatal( err ) }
	defer release()
	seat_id , err := models.OwnerID( store )
	if err != nil || seat_id == 0 { t.Fatalf( "seat %d %v" , seat_id , err ) }
	user , err := models.CreateUser( store , "Deb" , models.RoleInstanceAdmin )
	if err != nil { t.Fatal( err ) }
	person , err := models.LinkAccounts( store , 0 , 0 , []models.Account{ { ProjectID: models.PortalProject , RemoteUserID: user.ID } } )
	if err != nil { t.Fatal( err ) }
	if _ , err = models.EditPerson( store , person.ID , "Deb" , "" ); err != nil { t.Fatal( err ) }
	path := func( id uint64 ) ( result string ) { return "/api/owner/instances/" + family.IID + "/directory/users/" + idText( id ) + "/rename" }
	names := func( want string , label string ) {
		t.Helper()
		now , get_err := models.GetUser( store , user.ID )
		if get_err != nil || now.DisplayName != want { t.Errorf( "the account is %+v (%v), want %q" , now , get_err , want ) }
		book , read_err := models.ReadPeople( store )
		if read_err != nil { t.Fatal( read_err ) }
		if got := book.People[ person.ID ].DisplayName; got != label { t.Errorf( "the person is %q, want %q" , got , label ) }
	}

	if status , reply := send( t , owner , path( user.ID ) , fiber.Map{ "display_name": "Debbie" , "expect": "Someone" } ); status != fiber.StatusConflict || reply[ "display_name" ] != "Deb" { t.Fatalf( "stale: %d %v" , status , reply ) }
	if status , reply := send( t , owner , path( user.ID ) , fiber.Map{ "display_name": "  " } ); status != fiber.StatusBadRequest { t.Fatalf( "blank: %d %v" , status , reply ) }
	if status , reply := send( t , owner , path( seat_id ) , fiber.Map{ "display_name": "Seat" } ); status != fiber.StatusConflict { t.Fatalf( "seat: %d %v" , status , reply ) }
	if status , _ := send( t , owner , path( 9999 ) , fiber.Map{ "display_name": "Nobody" } ); status != fiber.StatusNotFound { t.Fatalf( "missing: %d" , status ) }
	names( "Deb" , "Deb" )

	if status , reply := send( t , owner , path( user.ID ) , fiber.Map{ "display_name": "Debbie" , "expect": "Deb" } ); status != fiber.StatusOK || reply[ "display_name" ] != "Debbie" { t.Fatalf( "rename: %d %v" , status , reply ) }
	names( "Debbie" , "Debbie" )

	if _ , err = models.EditPerson( store , person.ID , "Deborah" , "" ); err != nil { t.Fatal( err ) }
	if status , reply := send( t , owner , path( user.ID ) , fiber.Map{ "display_name": "D" } ); status != fiber.StatusOK { t.Fatalf( "rename again: %d %v" , status , reply ) }
	names( "D" , "Deborah" )
}
