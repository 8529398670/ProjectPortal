package models

import (
	testing "testing"
)

// Projects are open to everyone until an admin keeps one from a person;
// admins see every live project; unlisted hides one from everyone else.
func TestAProjectIsOpenUntilBlocked( t *testing.T ) {
	store := testStore( t )
	project , err := CreateProject( store , ProjectFields{ Name: "Board" , BaseURL: "https://board.test" , Listed: true } , "" )
	if err != nil { t.Fatal( err ) }
	if CanSee( 7 , false , project ) == false { t.Fatal( "a new project is hidden from someone nobody blocked" ) }
	if CanSee( 7 , true , project ) == false { t.Fatal( "an admin cannot see it" ) }
	if project , err = SetUserAllowed( store , project.ID , 7 , false ); err != nil { t.Fatal( err ) }
	if CanSee( 7 , false , project ) { t.Fatal( "blocked, yet shown" ) }
	if CanSee( 8 , false , project ) == false { t.Fatal( "blocking one person hid it from another" ) }
	if CanSee( 7 , true , project ) == false { t.Fatal( "blocking hid it from an admin" ) }
	project.Listed = false
	if CanSee( 8 , false , project ) { t.Fatal( "unlisted, yet shown" ) }
	project.Listed = true
	if project , err = SetUserAllowed( store , project.ID , 7 , true ); err != nil { t.Fatal( err ) }
	if CanSee( 7 , false , project ) == false { t.Fatal( "switched back on, yet hidden" ) }
	if project.BlockedUserIDs != nil { t.Fatalf( "block list not emptied: %v" , project.BlockedUserIDs ) }
}
