package models

import (
	errors "errors"
	testing "testing"

	db "projectportal/server/db"
)

func TestControlAppCRUD( t *testing.T ) {
	store := testStore( t )
	app , err := CreateControlApp( store , "Board" , "HTTP://Board.Example.com/" , "sealed1" )
	if err != nil { t.Fatal( err ) }
	if app.ID == 0 || app.BaseURL != "http://board.example.com" || app.ControlKey != "sealed1" { t.Fatalf( "app: %+v" , app ) }

	if _ , err = CreateControlApp( store , "Again" , "http://board.example.com" , "sealed2" ); errors.Is( err , ErrControlAppExists ) == false {
		t.Fatalf( "duplicate base_url: %v" , err )
	}
	if _ , err = CreateControlApp( store , "" , "http://other.example.com" , "k" ); errors.Is( err , ErrBadProjectName ) == false { t.Fatalf( "blank name: %v" , err ) }
	if _ , err = CreateControlApp( store , "Bad" , "ftp://other.example.com" , "k" ); err == nil { t.Fatal( "bad url taken" ) }

	if _ , err = CreateControlApp( store , "Aardvark" , "http://aardvark.example.com" , "sealed3" ); err != nil { t.Fatal( err ) }
	list , err := ListControlApps( store )
	if err != nil || len( list ) != 2 || list[ 0 ].Name != "Aardvark" || list[ 1 ].Name != "Board" { t.Fatalf( "list: %+v %v" , list , err ) }

	if app , err = SetControlKey( store , app.ID , "sealed9" ); err != nil || app.ControlKey != "sealed9" { t.Fatalf( "set key: %+v %v" , app , err ) }
	app , err = RecordControlCheck( store , app.ID , HealthUp , KeyOK , "" , "v1" , 4 , []string{ "instances" } )
	if err != nil || app.KeyStatus != KeyOK || app.Contract != 4 || app.CheckedAt == nil || len( app.Capabilities ) != 1 { t.Fatalf( "check: %+v %v" , app , err ) }
	// A failed check keeps what a good one found.
	app , err = RecordControlCheck( store , app.ID , HealthUp , KeyNotControl , "no" , "" , 0 , nil )
	if err != nil || app.KeyStatus != KeyNotControl || app.Contract != 4 || app.CheckNote != "no" { t.Fatalf( "failed check: %+v %v" , app , err ) }
	// Replacing the key forgets the verdict on the old one.
	if app , err = SetControlKey( store , app.ID , "sealed10" ); err != nil || app.KeyStatus != "" || app.CheckNote != "" { t.Fatalf( "reset: %+v %v" , app , err ) }

	if err = DeleteControlApp( store , app.ID ); err != nil { t.Fatal( err ) }
	if _ , err = GetControlApp( store , app.ID ); errors.Is( err , db.ErrNotFound ) == false { t.Fatalf( "still there: %v" , err ) }
	if err = DeleteControlApp( store , app.ID ); errors.Is( err , db.ErrNotFound ) == false { t.Fatalf( "deleted twice: %v" , err ) }
}
