package models

import (
	json "encoding/json"
	strings "strings"
	testing "testing"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
)

// Catalog keys stay sealed with secret.key whatever database holds them: a
// database moving to another root (an instance made from the old app.db)
// moves its two-factor secrets and leaves the catalog's keys as they are.
func TestMovingToAnotherRootLeavesTheCatalogKeysOnSecretKey( t *testing.T ) {
	secret_key , root := strings.Repeat( "ab" , 32 ) , strings.Repeat( "cd" , 32 )
	admin_key , _ := SealRemoteKey( secret_key , "app.key" )
	totp , _ := encryption.ChaChaEncryptString( encryption.SubKey( secret_key , encryption.PurposeTOTP ) , "SECRET" )
	rewrite := RekeyInstanceRecord( secret_key , root , secret_key , secret_key )

	raw , _ := json.Marshal( Project{ ID: 1 , Name: "App" , AdminKey: admin_key } )
	moved , err := rewrite( db.BucketProjects , raw )
	if err != nil { t.Fatal( err ) }
	project := Project{}
	_ = json.Unmarshal( moved , &project )
	if plain , open_err := OpenRemoteKey( secret_key , project.AdminKey ); open_err != nil || plain != "app.key" { t.Fatalf( "catalog key: %q %v" , plain , open_err ) }

	raw , _ = json.Marshal( User{ ID: 1 , TOTPSecret: totp } )
	moved , err = rewrite( db.BucketUsers , raw )
	if err != nil { t.Fatal( err ) }
	user := User{}
	_ = json.Unmarshal( moved , &user )
	if plain , open_err := encryption.ChaChaDecryptBase64String( encryption.SubKey( root , encryption.PurposeTOTP ) , user.TOTPSecret ); open_err != nil || plain != "SECRET" {
		t.Fatalf( "two-factor secret: %q %v" , plain , open_err )
	}

	// A new secret.key moves the catalog's keys too.
	new_key := strings.Repeat( "ef" , 32 )
	raw , _ = json.Marshal( Project{ ID: 1 , Name: "App" , AdminKey: admin_key } )
	if moved , err = RekeyInstanceRecord( root , root , secret_key , new_key )( db.BucketProjects , raw ); err != nil { t.Fatal( err ) }
	_ = json.Unmarshal( moved , &project )
	if plain , open_err := OpenRemoteKey( new_key , project.AdminKey ); open_err != nil || plain != "app.key" { t.Fatalf( "rotated catalog key: %q %v" , plain , open_err ) }
}

// What the first instance's move did to its catalog keys (sealed with its
// root) is put back on secret.key; good keys and unknown ones stay.
func TestRepairPutsRootSealedKeysBackOnSecretKey( t *testing.T ) {
	store := testStore( t )
	secret_key , root := strings.Repeat( "ab" , 32 ) , strings.Repeat( "cd" , 32 )
	wrong , _ := SealRemoteKey( root , "app.key" )
	share , _ := SealRemoteKey( root , "https://board.example/s/x" )
	good , _ := SealRemoteKey( secret_key , "good.key" )
	broken , _ := SealRemoteKey( strings.Repeat( "99" , 32 ) , "lost.key" )
	first , err := CreateProject( store , ProjectFields{ Name: "One" , BaseURL: "http://one.example" , SealedShare: share } , wrong )
	if err != nil { t.Fatal( err ) }
	second , _ := CreateProject( store , ProjectFields{ Name: "Two" , BaseURL: "http://two.example" } , good )
	third , _ := CreateProject( store , ProjectFields{ Name: "Three" , BaseURL: "http://three.example" } , broken )
	personal , _ := SealRemoteKey( root , "own.key" )
	if _ , err = AddMembership( store , Membership{ UserID: 5 , ProjectID: first.ID , PersonalKey: personal , Via: ViaOwnKey } , false ); err != nil { t.Fatal( err ) }

	repaired , err := RepairRemoteSeals( store , secret_key , []string{ strings.Repeat( "11" , 32 ) , root } )
	if err != nil || repaired != 3 { t.Fatalf( "repaired %d: %v" , repaired , err ) }
	for project_id , want := range map[uint64]string{ first.ID: "app.key" , second.ID: "good.key" } {
		project , _ := GetProject( store , project_id )
		if plain , open_err := OpenRemoteKey( secret_key , project.AdminKey ); open_err != nil || plain != want { t.Fatalf( "project %d: %q %v" , project_id , plain , open_err ) }
	}
	project , _ := GetProject( store , first.ID )
	if plain , _ := OpenRemoteKey( secret_key , project.BoardShareURL ); plain != "https://board.example/s/x" { t.Fatalf( "share link: %q" , plain ) }
	if project , _ = GetProject( store , third.ID ); project.AdminKey != broken { t.Fatal( "a key that opens with nothing was changed" ) }
	membership , _ := GetMembership( store , 5 , first.ID )
	if plain , _ := OpenRemoteKey( secret_key , membership.PersonalKey ); plain != "own.key" { t.Fatalf( "personal key: %q" , plain ) }
	if again , _ := RepairRemoteSeals( store , secret_key , []string{ root } ); again != 0 { t.Fatalf( "a second repair changed %d" , again ) }
}
