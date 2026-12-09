package db

import (
	testing "testing"

	encryption "projectportal/server/encryption"
)

// Migration 2: every allow list goes, so every project is open to everyone,
// and nothing else in the record changes.
func TestTheAllowListBecomesOpenToAll( t *testing.T ) {
	store , err := Open( sealingConfig( t ) )
	if err != nil { t.Fatal( err ) }
	defer store.Close()
	project := func( id uint64 , allowed []uint64 ) {
		record := map[string]any{ "id": id , "name": "P" , "listed": true , "base_url": "https://x.test" }
		if allowed != nil { record[ "allowed_user_ids" ] = allowed }
		if put_err := store.Put( BucketProjects , encryption.Uint64ToBytes( id ) , record ); put_err != nil { t.Fatal( put_err ) }
	}
	project( 1 , []uint64{ 2 , 4 } )
	project( 2 , nil )

	if err = store.Write( func( tx *Tx ) error { return migrateOpenToAll( tx ) } ); err != nil { t.Fatal( err ) }

	for _ , id := range []uint64{ 1 , 2 } {
		got := map[string]any{}
		if get_err := store.Get( BucketProjects , encryption.Uint64ToBytes( id ) , &got ); get_err != nil { t.Fatal( get_err ) }
		if _ , has := got[ "allowed_user_ids" ]; has { t.Fatalf( "project %d kept its allow list: %v" , id , got ) }
		if _ , has := got[ "blocked_user_ids" ]; has { t.Fatalf( "project %d got a block list: %v" , id , got ) }
		if got[ "name" ] != "P" || got[ "listed" ] != true { t.Fatalf( "project %d changed: %v" , id , got ) }
	}
}
