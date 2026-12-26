package models

import (
	errors "errors"
	slices "slices"
	time "time"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
)

// Merging two portal accounts: everything from holds here goes to into, and
// from is deleted, in one transaction. from's browsers and API keys keep
// working and act as into from then on. into keeps its own name, role,
// expiry, username, password, PIN, two-factor, themes, shortcuts and the
// apps it is kept from; from's are dropped with it.
//
// What does not carry over, because it would open into to someone who was
// only ever given from: from's unused login links, its view links with the
// sessions they opened, and a sign-in still waiting on its two-factor code.
//
// An app both are on, as two different accounts there, keeps into's; from's
// is a spare (MergedUser.Spares), left alone here. Copying its data and
// switching it off are the route's, since each app is another server.

var (
	ErrMergeSelf     = errors.New( "you cannot merge away the account you are using" )
	ErrMergeSame     = errors.New( "an account cannot be merged into itself" )
	ErrMergeDisabled = errors.New( "a disabled or expired account cannot be merged: switch it on first" )

	// errMergeDryRun rolls the transaction back once a dry run has counted.
	errMergeDryRun = errors.New( "dry run" )
)

// MergedUser is what a merge did, or on a dry run would do.
type MergedUser struct {
	Into       *User
	From       *User
	Sessions   int
	APIKeys    int
	LoginLinks int
	ViewLinks  int
	// Moved is each project only from was on, now into's. Same is each both
	// were on as one account there.
	Moved []uint64
	Same  []uint64
	// Spares is from's membership on each project where into has another
	// account.
	Spares []*Membership
}

// MergeUsers merges from_id into into_id as actor_id. Both are held to
// duplicableTx: neither is the owner, a seat or a service account, and the
// ladder applies to both. dry_run does all of it and keeps nothing.
func MergeUsers( store *db.Store , actor_id uint64 , into_id uint64 , from_id uint64 , dry_run bool ) ( merged *MergedUser , err error ) {
	if into_id == from_id { return nil , ErrMergeSame }
	if actor_id == from_id { return nil , ErrMergeSelf }
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		merged = &MergedUser{}
		if merged.From , tx_err = duplicableTx( tx , actor_id , from_id ); tx_err != nil { return }
		if merged.Into , tx_err = duplicableTx( tx , actor_id , into_id ); tx_err != nil { return }
		if merged.From.Disabled() || merged.Into.Disabled() { return ErrMergeDisabled }
		if tx_err = mergeSignInsTx( tx , merged ); tx_err != nil { return }
		if tx_err = mergeKeysTx( tx , merged ); tx_err != nil { return }
		if tx_err = mergeInviteLinksTx( tx , merged ); tx_err != nil { return }
		if tx_err = mergeMembershipsTx( tx , merged ); tx_err != nil { return }
		if tx_err = mergePortalPeopleTx( tx , actor_id , merged ); tx_err != nil { return }
		if tx_err = deleteMirrorsForUserTx( tx , from_id ); tx_err != nil { return }
		if tx_err = tx.Delete( db.BucketUsers , encryption.Uint64ToBytes( from_id ) ); tx_err != nil { return }
		if dry_run { tx_err = errMergeDryRun }
		return
	} )
	if dry_run && errors.Is( err , errMergeDryRun ) { err = nil }
	if err != nil { merged = nil }
	return
}

// mergeSignInsTx gives into from's browsers, and ends the ways into from
// that are not one of its own browsers.
func mergeSignInsTx( tx *db.Tx , merged *MergedUser ) ( err error ) {
	from_id := merged.From.ID
	if merged.LoginLinks , err = deletePendingLoginTokens( tx , from_id ); err != nil { return }
	if _ , err = deleteLoginTokensForUser( tx , from_id ); err != nil { return }
	if err = deleteChallengesForUser( tx , from_id ); err != nil { return }
	if merged.ViewLinks , err = tx.DeleteWhere( db.BucketViewLinks , func() any { return &ViewLink{} } , func( _ []byte , item any ) bool {
		return item.( *ViewLink ).UserID == from_id
	} ); err != nil { return }
	if _ , err = tx.DeleteWhere( db.BucketSessions , func() any { return &Session{} } , func( _ []byte , item any ) bool {
		session := item.( *Session )
		return session.UserID == from_id && session.ViewLinkID != ""
	} ); err != nil { return }

	// Collected first and written after: the cursor must not see its bucket
	// change under it. The same below.
	sessions := map[string]*Session{}
	err = tx.ForEach( db.BucketSessions , func() any { return &Session{} } , func( key []byte , item any ) bool {
		if session := item.( *Session ); session.UserID == from_id { sessions[ string( key ) ] = session }
		return true
	} )
	if err != nil { return }
	now := time.Now().UTC()
	for key , session := range sessions {
		session.UserID = merged.Into.ID
		if err = tx.Put( db.BucketSessions , []byte( key ) , session ); err != nil { return }
		if now.Before( session.ExpiresAt ) { merged.Sessions++ }
	}
	return
}

// mergeKeysTx gives into from's API keys. A key keeps its own role, cut to
// what from could do with it, so into's higher role never widens one. A key
// that may make sign-in links loses that when into outranks from, and one
// that may make keys for others keeps it only between instance admins, who
// are the ones allowed to turn it on.
func mergeKeysTx( tx *db.Tx , merged *MergedUser ) ( err error ) {
	keys := map[string]*APIKey{}
	err = tx.ForEach( db.BucketAPIKeys , func() any { return &APIKey{} } , func( key []byte , item any ) bool {
		if stored := item.( *APIKey ); stored.UserID == merged.From.ID { keys[ string( key ) ] = stored }
		return true
	} )
	if err != nil { return }
	rises := RoleRank( merged.Into.Role ) > RoleRank( merged.From.Role )
	for key , stored := range keys {
		if stored.Live() { merged.APIKeys++ }
		stored.UserID = merged.Into.ID
		stored.Role = NarrowRole( merged.From.Role , stored.Role )
		if rises { stored.MaySignIn = false }
		if merged.From.IsInstanceAdmin() == false || merged.Into.IsInstanceAdmin() == false { stored.MayMintKeys = false }
		if err = tx.Put( db.BucketAPIKeys , []byte( key ) , stored ); err != nil { return }
	}
	return
}

// mergeInviteLinksTx keeps the invite links from made working: one dies with
// its maker. Only an admin's do work, so one left from when from was an admin
// is not brought back to life.
func mergeInviteLinksTx( tx *db.Tx , merged *MergedUser ) ( err error ) {
	if merged.From.IsAdmin() == false { return }
	links := map[string]*InviteLink{}
	err = tx.ForEach( db.BucketInviteLinks , func() any { return &InviteLink{} } , func( key []byte , item any ) bool {
		if link := item.( *InviteLink ); link.CreatedBy == merged.From.ID { links[ string( key ) ] = link }
		return true
	} )
	if err != nil { return }
	for key , link := range links {
		link.CreatedBy = merged.Into.ID
		if err = tx.Put( db.BucketInviteLinks , []byte( key ) , link ); err != nil { return }
	}
	return
}

// mergeMembershipsTx gives into from's place on each project. Where both
// have one, into's stays, and takes on from's favorite and tags; one into
// left gives way to one from still has.
func mergeMembershipsTx( tx *db.Tx , merged *MergedUser ) ( err error ) {
	theirs , ours := []*Membership{} , map[uint64]*Membership{}
	err = tx.ForEach( db.BucketMemberships , func() any { return &Membership{} } , func( _ []byte , item any ) bool {
		membership := item.( *Membership )
		if membership.UserID == merged.From.ID { theirs = append( theirs , membership ) }
		if membership.UserID == merged.Into.ID { ours[ membership.ProjectID ] = membership }
		return true
	} )
	if err != nil { return }
	for _ , membership := range theirs {
		if err = tx.Delete( db.BucketMemberships , membershipKey( membership.UserID , membership.ProjectID ) ); err != nil { return }
		kept := ours[ membership.ProjectID ]
		switch {
		case kept == nil || ( kept.Active() == false && membership.Active() ):
			if membership.Active() { merged.Moved = append( merged.Moved , membership.ProjectID ) }
			kept = membership
			kept.UserID = merged.Into.ID
		case membership.Active() == false:
			continue
		default:
			if membership.RemoteUserID != 0 && membership.RemoteUserID == kept.RemoteUserID {
				merged.Same = append( merged.Same , membership.ProjectID )
				if kept.PersonalKey == "" { kept.PersonalKey = membership.PersonalKey }
			} else {
				merged.Spares = append( merged.Spares , membership )
			}
			kept.Favorite = kept.Favorite || membership.Favorite
			for _ , tag := range membership.Tags {
				if len( kept.Tags ) < maxTags && slices.Contains( kept.Tags , tag ) == false { kept.Tags = append( kept.Tags , tag ) }
			}
		}
		if err = tx.Put( db.BucketMemberships , membershipKey( kept.UserID , kept.ProjectID ) , kept ); err != nil { return }
	}
	return
}

// mergePortalPeopleTx puts what from's person held under into's, so a spare
// still shows as theirs on the People screen and in the Directory. A spare
// an admin placed with someone else stays there.
func mergePortalPeopleTx( tx *db.Tx , actor_id uint64 , merged *MergedUser ) ( err error ) {
	into := Account{ ProjectID: PortalProject , RemoteUserID: merged.Into.ID }
	from := Account{ ProjectID: PortalProject , RemoteUserID: merged.From.ID }
	accounts := []Account{ into }
	linked := &AccountLink{}
	placed := tx.Get( db.BucketAccountLinks , []byte( into.Key() ) , linked ) == nil
	if tx.Get( db.BucketAccountLinks , []byte( from.Key() ) , &AccountLink{} ) == nil {
		placed = true
		accounts = append( accounts , from )
	}
	for _ , spare := range merged.Spares {
		if spare.RemoteUserID == 0 { continue }
		account := Account{ ProjectID: spare.ProjectID , RemoteUserID: spare.RemoteUserID }
		if tx.Get( db.BucketAccountLinks , []byte( account.Key() ) , &AccountLink{} ) == nil { continue }
		if snapshot := snapshotTx( tx , account ); snapshot != nil && snapshot.Service() { continue }
		accounts = append( accounts , account )
	}
	person_id := linked.PersonID
	// Nobody placed either, and there is nothing to place: no person to make.
	if placed == false && len( accounts ) == 1 {
		err = tx.Delete( db.BucketAccountSnapshots , []byte( from.Key() ) )
		return
	}
	if placed == false {
		person , person_err := newPersonTx( tx , merged.Into.DisplayName )
		if person_err != nil { return person_err }
		person_id = person.ID
	}
	if _ , err = linkAccountsTx( tx , actor_id , person_id , accounts ); err != nil { return }
	if err = tx.Delete( db.BucketAccountLinks , []byte( from.Key() ) ); err != nil { return }
	err = tx.Delete( db.BucketAccountSnapshots , []byte( from.Key() ) )
	return
}
