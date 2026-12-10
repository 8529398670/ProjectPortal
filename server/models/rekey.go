package models

import (
	json "encoding/json"
	fmt "fmt"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
)

// rootFields is every field sealed on its own with the database's root key
// (store.Root()), by bucket, with the purpose whose subkey seals it.
var rootFields = map[string]map[string]string{
	db.BucketUsers: { "totp_secret": encryption.PurposeTOTP , "totp_pending": encryption.PurposeTOTP },
}

// secretFields is every field sealed on its own with secret.key itself,
// whatever database holds it: the keys and links the portal sends to other
// apps (SealRemoteKey). They are not tied to one group, so a catalog entry
// can move between groups with its key as it is. Only a new secret.key
// moves them; a database moving to another root (an instance made from the
// old app.db, an instance restored) leaves them as they are.
var secretFields = map[string]map[string]string{
	db.BucketProjects:    { "admin_key": encryption.PurposeRemoteKeys , "board_share_url": encryption.PurposeRemoteKeys },
	db.BucketMemberships: { "personal_key": encryption.PurposeRemoteKeys },
}

// db.Open brings a database sealed the old way up to date with this.
func init() {
	db.FieldRekey = RekeyRecord
}

// RekeyRecord is RekeyInstanceRecord for a database whose root is secret.key
// itself (control.db, and app.db from before instances): both kinds of
// field move from old_key to new_key.
func RekeyRecord( old_key string , new_key string ) ( rewrite func( bucket string , plain []byte ) ( []byte , error ) ) {
	rewrite = RekeyInstanceRecord( old_key , new_key , old_key , new_key )
	return
}

// RekeyInstanceRecord is what moving a database to a new key has to do beyond
// the record's own encryption: a field sealed on its own has to be opened
// with the old key and sealed with the new one. Root-sealed fields (two-factor
// secrets) move from old_root to new_root; secret-sealed ones (the catalog's
// keys) from old_secret to new_secret, and stay as they are when that is the
// same key. Anything else that encrypts a field on its own belongs in one of
// the two lists, or that field is lost at the next rotation.
//
// The record is edited as raw JSON so that fields this code never touches
// come back exactly as they went in.
func RekeyInstanceRecord( old_root string , new_root string , old_secret string , new_secret string ) ( rewrite func( bucket string , plain []byte ) ( []byte , error ) ) {
	rewrite = func( bucket string , plain []byte ) ( result []byte , err error ) {
		result = plain
		if result , err = rekeyFields( result , rootFields[ bucket ] , old_root , new_root ); err != nil { return }
		if old_secret != new_secret {
			result , err = rekeyFields( result , secretFields[ bucket ] , old_secret , new_secret )
		}
		return
	}
	return
}

func rekeyFields( plain []byte , fields map[string]string , old_key string , new_key string ) ( result []byte , err error ) {
	result = plain
	if len( fields ) == 0 { return }
	record := map[string]json.RawMessage{}
	if err = json.Unmarshal( plain , &record ); err != nil { return }
	changed := false
	for field , purpose := range fields {
		raw , present := record[ field ]
		if present == false { continue }
		var sealed string
		if err = json.Unmarshal( raw , &sealed ); err != nil { return }
		if sealed == "" { continue }
		// A field sealed the old way, with the key itself, opens with that:
		// this is also how an old database is brought up to date.
		secret , open_err := encryption.ChaChaDecryptBase64String( encryption.SubKey( old_key , purpose ) , sealed )
		if open_err != nil {
			secret , open_err = encryption.ChaChaDecryptBase64String( old_key , sealed )
		}
		if open_err != nil {
			err = fmt.Errorf( "%s: %w" , field , open_err )
			return
		}
		if sealed , err = encryption.ChaChaEncryptString( encryption.SubKey( new_key , purpose ) , secret ); err != nil { return }
		if record[ field ] , err = json.Marshal( sealed ); err != nil { return }
		changed = true
	}
	if changed {
		result , err = json.Marshal( record )
	}
	return
}

// RepairRemoteSeals re-seals, with secret.key, each catalog key, share link
// and personal key in this database that does not open with it but opens
// with one of roots: what making an instance from the old app.db did to
// them before RekeyInstanceRecord kept them apart, and what a move between
// groups carried along. It answers how many it re-sealed; one that opens
// with nothing is left as it is.
func RepairRemoteSeals( store *db.Store , secret_key string , roots []string ) ( repaired int , err error ) {
	fix := func( sealed *string ) {
		if *sealed == "" { return }
		if _ , open_err := OpenRemoteKey( secret_key , *sealed ); open_err == nil { return }
		for _ , root := range roots {
			plain , open_err := encryption.ChaChaDecryptBase64String( encryption.SubKey( root , encryption.PurposeRemoteKeys ) , *sealed )
			if open_err != nil { continue }
			if resealed , seal_err := SealRemoteKey( secret_key , plain ); seal_err == nil {
				*sealed = resealed
				repaired++
			}
			return
		}
	}
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		projects := []*Project{}
		if tx_err = tx.ForEach( db.BucketProjects , func() any { return &Project{} } , func( _ []byte , item any ) bool {
			projects = append( projects , item.( *Project ) )
			return true
		} ); tx_err != nil { return }
		for _ , project := range projects {
			before := repaired
			fix( &project.AdminKey )
			fix( &project.BoardShareURL )
			if repaired == before { continue }
			if tx_err = tx.Put( db.BucketProjects , encryption.Uint64ToBytes( project.ID ) , project ); tx_err != nil { return }
		}
		memberships := []*Membership{}
		if tx_err = tx.ForEach( db.BucketMemberships , func() any { return &Membership{} } , func( _ []byte , item any ) bool {
			memberships = append( memberships , item.( *Membership ) )
			return true
		} ); tx_err != nil { return }
		for _ , membership := range memberships {
			before := repaired
			fix( &membership.PersonalKey )
			if repaired == before { continue }
			if tx_err = tx.Put( db.BucketMemberships , membershipKey( membership.UserID , membership.ProjectID ) , membership ); tx_err != nil { return }
		}
		return
	} )
	return
}
