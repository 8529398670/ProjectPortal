package models

import (
	errors "errors"
	maps "maps"
	slices "slices"
	strings "strings"
	time "time"
	utf8 "unicode/utf8"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
)

// Duplicating a person: a new account here with what the source has chosen
// (role, expiry, shortcuts, themes) and nothing they sign in with (no
// password, username, PIN, two-factor, session, key or login link). Their
// accounts on the apps are made by the route, one app at a time, since each
// is another server. See plans/PLAN-duplicate-users.md.

// ErrCannotDuplicate is the owner seat, a service account, or the owner.
var ErrCannotDuplicate = errors.New( "the owner and service accounts cannot be duplicated" )

// DuplicateName is the name a copy gets when none is given: "<name> (copy)",
// cut, on a character boundary, to the 80 bytes ValidDisplayName allows.
func DuplicateName( source string ) ( name string ) {
	const suffix = " (copy)"
	base := strings.TrimSpace( source )
	for len( base ) > 80 - len( suffix ) {
		_ , size := utf8.DecodeLastRuneInString( base )
		base = base[ :len( base ) - size ]
	}
	name = strings.TrimSpace( base ) + suffix
	return
}

// duplicableTx is the source account, refused when it may not be copied by
// actor_id: the owner, a seat or a service account never; anyone else under
// the owner rule (mayActOnTx), the same as any other action on them.
func duplicableTx( tx *db.Tx , actor_id uint64 , source_id uint64 ) ( source *User , err error ) {
	source = &User{}
	if err = tx.Get( db.BucketUsers , encryption.Uint64ToBytes( source_id ) , source ); err != nil {
		source = nil
		return
	}
	owner_id , err := ownerIDTx( tx )
	if err != nil { return }
	if source.ID == owner_id || source.IsSeat() || source.IsService() {
		err = ErrCannotDuplicate
		return
	}
	err = mayActOnTx( tx , actor_id , source )
	return
}

// CheckDuplicate is whether actor_id may duplicate source_id, and the source
// account when they may. It writes nothing (the store has write transactions only).
func CheckDuplicate( store *db.Store , actor_id uint64 , source_id uint64 ) ( source *User , err error ) {
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		source , tx_err = duplicableTx( tx , actor_id , source_id )
		return
	} )
	if err != nil { source = nil }
	return
}

// DuplicateRole is the role a copy gets: the source's, except that only the
// owner makes an instance admin, so anyone else's copy of one is an admin.
func DuplicateRole( source_role string , by_owner bool ) ( role string ) {
	role = source_role
	if role == RoleInstanceAdmin && by_owner == false { role = RoleAdmin }
	return
}

// DuplicateUser makes the copy, in one transaction: the account, and a place
// on every project's block list the source is on, so the copy is kept from
// what the source is kept from. An expiry already past is not copied.
func DuplicateUser( store *db.Store , actor_id uint64 , source_id uint64 , display_name string ) ( user *User , err error ) {
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		source , tx_err := duplicableTx( tx , actor_id , source_id )
		if tx_err != nil { return }
		owner_id , tx_err := ownerIDTx( tx )
		if tx_err != nil { return }
		next_id , tx_err := tx.NextSequence( db.BucketUsers )
		if tx_err != nil { return }
		user = &User{
			ID:             next_id,
			DisplayName:    strings.TrimSpace( display_name ),
			Role:           DuplicateRole( source.Role , actor_id == owner_id ),
			CreatedAt:      time.Now().UTC(),
			Kind:           KindPerson,
			Shortcuts:      maps.Clone( source.Shortcuts ),
			Themes:         slices.Clone( source.Themes ),
			ThemesBuiltIns: source.ThemesBuiltIns,
			ThemeID:        source.ThemeID,
			ThemeShareOff:  source.ThemeShareOff,
		}
		if source.ExpiresAt != nil && source.ExpiresAt.After( time.Now() ) {
			at := *source.ExpiresAt
			user.ExpiresAt = &at
		}
		if tx_err = tx.Put( db.BucketUsers , encryption.Uint64ToBytes( user.ID ) , user ); tx_err != nil { return }
		tx_err = blockLikeTx( tx , source.ID , user.ID )
		return
	} )
	if err != nil { user = nil }
	return
}

// blockLikeTx adds user_id to every project's block list that holds like_id.
func blockLikeTx( tx *db.Tx , like_id uint64 , user_id uint64 ) ( err error ) {
	blocked := []*Project{}
	err = tx.ForEach( db.BucketProjects , func() any { return &Project{} } , func( key []byte , item any ) bool {
		project := item.( *Project )
		if slices.Contains( project.BlockedUserIDs , like_id ) { blocked = append( blocked , project ) }
		return true
	} )
	if err != nil { return }
	for _ , project := range blocked {
		project.BlockedUserIDs = append( project.BlockedUserIDs , user_id )
		slices.Sort( project.BlockedUserIDs )
		if err = tx.Put( db.BucketProjects , encryption.Uint64ToBytes( project.ID ) , project ); err != nil { return }
	}
	return
}
