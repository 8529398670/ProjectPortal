package models

import (
	errors "errors"
	slices "slices"
	sort "sort"
	strings "strings"
	time "time"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
)

// Moving apps and people between groups (portal instances). An app moves as
// its catalog entry: the app instance it points at stays where it is, with
// its accounts and data, and the sealed key goes with the entry as it is,
// because catalog keys are sealed with secret.key, not a group's root key.
// A person moves as a new account in the target group carrying what they
// sign in with; their old account is deleted with every credential it had.
//
// This file is the data side, one database at a time. server/moves runs a
// move across two databases, in the order the journal (GroupMove, in
// control.db) makes safe to resume.

// MovedFrom names the record a moved one was copied from: its group and its
// id there.
type MovedFrom struct {
	IID string `json:"iid"`
	ID  uint64 `json:"id"`
}

const (
	MoveKindApp    = "app"
	MoveKindPerson = "person"

	MovePending = "pending"
	MoveDone    = "done"
	MoveFailed  = "failed"
)

// GroupMove is one move in the journal. FromID and ToID are the project or
// user id on each side; ToID is 0 until the target holds the copy. Parked
// is what stays behind until the other side follows: for an app move, the
// memberships of people who stayed (they come back if that person follows
// the app), and for a person move, their memberships on apps that stayed
// (they come back if that app follows the person). Parked memberships keep
// their source ids.
type GroupMove struct {
	ID         uint64       `json:"id"`
	Kind       string       `json:"kind"`
	State      string       `json:"state"`
	FromIID    string       `json:"from_iid"`
	ToIID      string       `json:"to_iid"`
	FromID     uint64       `json:"from_id"`
	ToID       uint64       `json:"to_id,omitempty"`
	Name       string       `json:"name"`
	Parked     []Membership `json:"parked,omitempty"`
	StartedAt  time.Time    `json:"started_at"`
	FinishedAt *time.Time   `json:"finished_at,omitempty"`
	Note       string       `json:"note,omitempty"`
}

// StartGroupMove journals a move as pending, giving it its id.
func StartGroupMove( control *db.Store , move *GroupMove ) ( err error ) {
	err = control.Write( func( tx *db.Tx ) ( tx_err error ) {
		if move.ID , tx_err = tx.NextSequence( db.BucketGroupMoves ); tx_err != nil { return }
		move.State , move.StartedAt = MovePending , time.Now().UTC()
		tx_err = tx.Put( db.BucketGroupMoves , encryption.Uint64ToBytes( move.ID ) , move )
		return
	} )
	return
}

// SaveGroupMove stores a move as it is now. Done and failed set FinishedAt.
func SaveGroupMove( control *db.Store , move *GroupMove ) ( err error ) {
	if move.State != MovePending && move.FinishedAt == nil {
		now := time.Now().UTC()
		move.FinishedAt = &now
	}
	err = control.Put( db.BucketGroupMoves , encryption.Uint64ToBytes( move.ID ) , move )
	return
}

// ListGroupMoves is the journal, oldest first.
func ListGroupMoves( control *db.Store ) ( moves []*GroupMove , err error ) {
	moves = []*GroupMove{}
	err = control.ForEach( db.BucketGroupMoves , func() any { return &GroupMove{} } , func( _ []byte , item any ) bool {
		moves = append( moves , item.( *GroupMove ) )
		return true
	} )
	sort.Slice( moves , func( a int , b int ) bool { return moves[ a ].ID < moves[ b ].ID } )
	return
}

// AccountMap says where an account in the source group is in the target:
// a project's accounts under its new project id, a portal user's under
// their new user id. An account with no place there does not move.
type AccountMap struct {
	Projects map[uint64]uint64
	Users    map[uint64]uint64
}

func ( mapping AccountMap ) place( account Account ) ( placed Account , ok bool ) {
	if account.ProjectID == PortalProject {
		user_id , found := mapping.Users[ account.RemoteUserID ]
		placed , ok = Account{ ProjectID: PortalProject , RemoteUserID: user_id } , found
		return
	}
	project_id , found := mapping.Projects[ account.ProjectID ]
	placed , ok = Account{ ProjectID: project_id , RemoteUserID: account.RemoteUserID } , found
	return
}

func splitDismissKey( key string ) ( a Account , b Account , ok bool ) {
	first , second , found := strings.Cut( key , "|" )
	if found == false { return }
	a , first_ok := accountOfKey( first )
	b , second_ok := accountOfKey( second )
	ok = first_ok && second_ok
	return
}

// movedPersonTx is the person in this group split off from person_id in
// group from_iid, made now (same name and notes) if there is none yet. All
// of one person's accounts that move to the same group meet there again.
func movedPersonTx( tx *db.Tx , from_iid string , source *Person ) ( person *Person , err error ) {
	tx_err := tx.ForEach( db.BucketPeople , func() any { return &Person{} } , func( _ []byte , item any ) bool {
		candidate := item.( *Person )
		if candidate.MovedFrom != nil && candidate.MovedFrom.IID == from_iid && candidate.MovedFrom.ID == source.ID { person = candidate }
		return person == nil
	} )
	if tx_err != nil || person != nil {
		err = tx_err
		return
	}
	if person , err = newPersonTx( tx , source.DisplayName ); err != nil { return }
	person.Notes , person.MovedFrom = source.Notes , &MovedFrom{ IID: from_iid , ID: source.ID }
	err = tx.Put( db.BucketPeople , encryption.Uint64ToBytes( person.ID ) , person )
	return
}

// accountRows is what the people buckets hold for some accounts.
type accountRows struct {
	Snapshots []*AccountSnapshot
	Links     []*AccountLink
	People    map[uint64]*Person
	Dismissed []string
}

func readAccountRowsTx( tx *db.Tx , match func( account Account ) bool ) ( rows accountRows , err error ) {
	rows.People = map[uint64]*Person{}
	if err = tx.ForEach( db.BucketAccountSnapshots , func() any { return &AccountSnapshot{} } , func( key []byte , item any ) bool {
		if account , ok := accountOfKey( string( key ) ); ok && match( account ) { rows.Snapshots = append( rows.Snapshots , item.( *AccountSnapshot ) ) }
		return true
	} ); err != nil { return }
	if err = tx.ForEach( db.BucketAccountLinks , func() any { return &AccountLink{} } , func( key []byte , item any ) bool {
		if account , ok := accountOfKey( string( key ) ); ok && match( account ) { rows.Links = append( rows.Links , item.( *AccountLink ) ) }
		return true
	} ); err != nil { return }
	for _ , link := range rows.Links {
		if _ , have := rows.People[ link.PersonID ]; have { continue }
		if person , get_err := personTx( tx , link.PersonID ); get_err == nil { rows.People[ person.ID ] = person }
	}
	err = tx.ForEach( db.BucketPeopleDismissed , func() any { return &time.Time{} } , func( key []byte , _ any ) bool {
		if a , b , ok := splitDismissKey( string( key ) ); ok && ( match( a ) || match( b ) ) { rows.Dismissed = append( rows.Dismissed , string( key ) ) }
		return true
	} )
	return
}

// writeAccountRowsTx puts the rows in this group under their new accounts.
// A link goes under the person split off from its old one; a dismissed pair
// moves only when both its accounts have a place here.
func writeAccountRowsTx( tx *db.Tx , from_iid string , rows accountRows , mapping AccountMap ) ( err error ) {
	for _ , snapshot := range rows.Snapshots {
		placed , ok := mapping.place( snapshot.Account )
		if ok == false { continue }
		copied := *snapshot
		copied.Account = placed
		if err = tx.Put( db.BucketAccountSnapshots , []byte( placed.Key() ) , &copied ); err != nil { return }
	}
	for _ , link := range rows.Links {
		placed , ok := mapping.place( link.Account )
		source , known := rows.People[ link.PersonID ]
		if ok == false || known == false { continue }
		person , person_err := movedPersonTx( tx , from_iid , source )
		if person_err != nil {
			err = person_err
			return
		}
		copied := *link
		copied.Account , copied.PersonID , copied.LinkedBy = placed , person.ID , 0
		if err = tx.Put( db.BucketAccountLinks , []byte( placed.Key() ) , &copied ); err != nil { return }
	}
	for _ , key := range rows.Dismissed {
		a , b , _ := splitDismissKey( key )
		placed_a , a_ok := mapping.place( a )
		placed_b , b_ok := mapping.place( b )
		if a_ok == false || b_ok == false { continue }
		if err = tx.Put( db.BucketPeopleDismissed , []byte( dismissKey( placed_a , placed_b ) ) , time.Now().UTC() ); err != nil { return }
	}
	return
}

// dropAccountRowsTx removes the people rows of the matching accounts, and
// each person left with no account and no notes.
func dropAccountRowsTx( tx *db.Tx , match func( account Account ) bool ) ( err error ) {
	rows , err := readAccountRowsTx( tx , match )
	if err != nil { return }
	gone := func( key []byte , _ any ) ( result bool ) {
		account , ok := accountOfKey( string( key ) )
		result = ok && match( account )
		return
	}
	if _ , err = tx.DeleteWhere( db.BucketAccountSnapshots , func() any { return &AccountSnapshot{} } , gone ); err != nil { return }
	if _ , err = tx.DeleteWhere( db.BucketAccountLinks , func() any { return &AccountLink{} } , gone ); err != nil { return }
	for _ , key := range rows.Dismissed {
		if err = tx.Delete( db.BucketPeopleDismissed , []byte( key ) ); err != nil { return }
	}
	still := map[uint64]bool{}
	if err = tx.ForEach( db.BucketAccountLinks , func() any { return &AccountLink{} } , func( _ []byte , item any ) bool {
		still[ item.( *AccountLink ).PersonID ] = true
		return true
	} ); err != nil { return }
	for _ , person := range rows.People {
		if still[ person.ID ] || strings.TrimSpace( person.Notes ) != "" { continue }
		if err = tx.Delete( db.BucketPeople , encryption.Uint64ToBytes( person.ID ) ); err != nil { return }
	}
	return
}

// ---- apps ------------------------------------------------------------------

// ProjectBundle is everything one catalog entry is in its group.
type ProjectBundle struct {
	Project *Project
	Icon    *ProjectIcon
	// Members is every membership on it, left ones too.
	Members []*Membership
	rows    accountRows
}

// ReadProjectBundle reads a live project and everything that goes with it,
// in one consistent look.
func ReadProjectBundle( store *db.Store , project_id uint64 ) ( bundle *ProjectBundle , err error ) {
	bundle = &ProjectBundle{ Project: &Project{} }
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		key := encryption.Uint64ToBytes( project_id )
		if tx_err = tx.Get( db.BucketProjects , key , bundle.Project ); tx_err != nil { return }
		if bundle.Project.Deleted() { return db.ErrNotFound }
		icon := &ProjectIcon{}
		if tx.Get( db.BucketProjectIcons , key , icon ) == nil { bundle.Icon = icon }
		if tx_err = tx.ForEach( db.BucketMemberships , func() any { return &Membership{} } , func( _ []byte , item any ) bool {
			if membership := item.( *Membership ); membership.ProjectID == project_id { bundle.Members = append( bundle.Members , membership ) }
			return true
		} ); tx_err != nil { return }
		bundle.rows , tx_err = readAccountRowsTx( tx , func( account Account ) bool { return account.ProjectID == project_id } )
		return
	} )
	if err != nil { bundle = nil }
	return
}

// FindMovedProject is the live project here copied from from, or nil.
func FindMovedProject( store *db.Store , from MovedFrom ) ( project *Project , err error ) {
	projects , err := ListProjects( store )
	if err != nil { return }
	for _ , candidate := range projects {
		if candidate.MovedFrom != nil && *candidate.MovedFrom == from { project = candidate }
	}
	return
}

// WriteMovedProject copies a bundle into this group under a new id, in one
// transaction: the entry (key and all), its icon, the memberships carried
// (each already under its user's id here), and its people rows. mapping
// places other accounts (portal users, other moved apps); this project's
// own are added here. Blocked people stay blocked when they moved, and drop
// off when they did not. A copy already made (a resumed move) is answered
// as it is.
func WriteMovedProject( store *db.Store , from_iid string , bundle *ProjectBundle , carried []Membership , mapping AccountMap ) ( project *Project , err error ) {
	from := MovedFrom{ IID: from_iid , ID: bundle.Project.ID }
	if project , err = FindMovedProject( store , from ); err != nil || project != nil { return }
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		next_id , tx_err := tx.NextSequence( db.BucketProjects )
		if tx_err != nil { return }
		copied := *bundle.Project
		copied.ID , copied.Position , copied.MovedFrom , copied.UpdatedAt = next_id , int( next_id ) , &from , time.Now().UTC()
		copied.BlockedUserIDs = nil
		for _ , blocked := range bundle.Project.BlockedUserIDs {
			if user_id , ok := mapping.Users[ blocked ]; ok { copied.BlockedUserIDs = append( copied.BlockedUserIDs , user_id ) }
		}
		key := encryption.Uint64ToBytes( next_id )
		if tx_err = tx.Put( db.BucketProjects , key , &copied ); tx_err != nil { return }
		if bundle.Icon != nil {
			icon := *bundle.Icon
			icon.ProjectID = next_id
			if tx_err = tx.Put( db.BucketProjectIcons , key , &icon ); tx_err != nil { return }
		}
		for _ , membership := range carried {
			membership.ProjectID = next_id
			if tx_err = tx.Put( db.BucketMemberships , membershipKey( membership.UserID , next_id ) , &membership ); tx_err != nil { return }
		}
		projects := map[uint64]uint64{ bundle.Project.ID: next_id }
		for source , target := range mapping.Projects { projects[ source ] = target }
		tx_err = writeAccountRowsTx( tx , from_iid , bundle.rows , AccountMap{ Projects: projects , Users: mapping.Users } )
		project = &copied
		return
	} )
	if err != nil { project = nil }
	return
}

// DropProject removes a project from this group for good, with its
// memberships, icon and people rows: after a move they live in the target.
// A project already gone is no error.
func DropProject( store *db.Store , project_id uint64 ) ( err error ) {
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		key := encryption.Uint64ToBytes( project_id )
		if tx_err = tx.Delete( db.BucketProjects , key ); tx_err != nil { return }
		if tx_err = tx.Delete( db.BucketProjectIcons , key ); tx_err != nil { return }
		if _ , tx_err = tx.DeleteWhere( db.BucketMemberships , func() any { return &Membership{} } , func( _ []byte , item any ) bool {
			return item.( *Membership ).ProjectID == project_id
		} ); tx_err != nil { return }
		tx_err = dropAccountRowsTx( tx , func( account Account ) bool { return account.ProjectID == project_id } )
		return
	} )
	return
}

// ---- people ----------------------------------------------------------------

// UserBundle is one portal account and its people rows.
type UserBundle struct {
	User *User
	// Members is every membership of theirs, left ones too.
	Members []Membership
	rows    accountRows
}

// ReadUserBundle reads an account and the people rows of its portal account.
func ReadUserBundle( store *db.Store , user_id uint64 ) ( bundle *UserBundle , err error ) {
	bundle = &UserBundle{ User: &User{} }
	own := Account{ ProjectID: PortalProject , RemoteUserID: user_id }
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		if tx_err = tx.Get( db.BucketUsers , encryption.Uint64ToBytes( user_id ) , bundle.User ); tx_err != nil { return }
		if tx_err = tx.ForEach( db.BucketMemberships , func() any { return &Membership{} } , func( _ []byte , item any ) bool {
			if membership := item.( *Membership ); membership.UserID == user_id { bundle.Members = append( bundle.Members , *membership ) }
			return true
		} ); tx_err != nil { return }
		bundle.rows , tx_err = readAccountRowsTx( tx , func( account Account ) bool { return account == own } )
		return
	} )
	if err != nil { bundle = nil }
	return
}

// FindMovedUser is the account here copied from from, or nil.
func FindMovedUser( store *db.Store , from MovedFrom ) ( user *User , err error ) {
	users , err := ListUsers( store )
	if err != nil { return }
	for _ , candidate := range users {
		if candidate.MovedFrom != nil && *candidate.MovedFrom == from { user = candidate }
	}
	return
}

// UsernameTaken is whether another account here signs in with username.
func UsernameTaken( store *db.Store , username string ) ( taken bool , err error ) {
	if username == "" { return }
	taken = findByUsername( store , username ) != nil
	return
}

// resealTOTP opens a field sealed with one group's root key and seals it
// with another's.
func resealTOTP( sealed string , from_root string , to_root string ) ( result string , err error ) {
	if sealed == "" { return }
	plain , err := encryption.ChaChaDecryptBase64String( encryption.SubKey( from_root , encryption.PurposeTOTP ) , sealed )
	if err != nil { return }
	result , err = encryption.ChaChaEncryptString( encryption.SubKey( to_root , encryption.PurposeTOTP ) , plain )
	return
}

var ErrCannotMove = errors.New( "the owner seat and service accounts never move" )

// WriteMovedUser makes the account in this group, in one transaction, with
// what the person signs in with and has chosen (name, role, expiry, PIN,
// username and password, two-factor with its recovery codes, shortcuts and
// themes), and the memberships carried (on apps that moved here before
// them). Two-factor is sealed again with this group's root key, so the
// person's authenticator app keeps working. A copy already made (a resumed
// move) is answered as it is.
func WriteMovedUser( store *db.Store , from_iid string , source_root string , bundle *UserBundle , carried []Membership ) ( user *User , err error ) {
	if bundle.User.IsSeat() || bundle.User.IsService() {
		err = ErrCannotMove
		return
	}
	from := MovedFrom{ IID: from_iid , ID: bundle.User.ID }
	if user , err = FindMovedUser( store , from ); err != nil || user != nil { return }
	if taken , taken_err := UsernameTaken( store , bundle.User.Username ); taken_err != nil || taken {
		err = taken_err
		if taken { err = ErrUsernameTaken }
		return
	}
	copied := *bundle.User
	if copied.TOTPSecret , err = resealTOTP( bundle.User.TOTPSecret , source_root , store.Root() ); err != nil { return }
	if copied.TOTPPending , err = resealTOTP( bundle.User.TOTPPending , source_root , store.Root() ); err != nil { return }
	copied.MovedFrom , copied.SignsInOwner = &from , false
	copied.RecoveryHashes = slices.Clone( bundle.User.RecoveryHashes )
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		if copied.ID , tx_err = tx.NextSequence( db.BucketUsers ); tx_err != nil { return }
		if tx_err = tx.Put( db.BucketUsers , encryption.Uint64ToBytes( copied.ID ) , &copied ); tx_err != nil { return }
		for _ , membership := range carried {
			membership.UserID = copied.ID
			if tx_err = tx.Put( db.BucketMemberships , membershipKey( copied.ID , membership.ProjectID ) , &membership ); tx_err != nil { return }
		}
		snapshot := AccountSnapshot{
			Account: Account{ ProjectID: PortalProject , RemoteUserID: copied.ID } ,
			DisplayName: copied.DisplayName , Role: copied.Role , Kind: copied.KindOrPerson() , Disabled: copied.DisabledAt != nil ,
			Devices: []Device{} , SyncedAt: time.Now().UTC() ,
		}
		if tx_err = tx.Put( db.BucketAccountSnapshots , []byte( snapshot.Account.Key() ) , &snapshot ); tx_err != nil { return }
		mapping := AccountMap{ Users: map[uint64]uint64{ bundle.User.ID: copied.ID } }
		tx_err = writeAccountRowsTx( tx , from_iid , accountRows{ Links: bundle.rows.Links , People: bundle.rows.People } , mapping )
		return
	} )
	if err != nil {
		user = nil
		return
	}
	user = &copied
	return
}

// DropUser deletes an account that moved: every session, login link and
// API key it had ends (DeleteUser), its memberships go, and so do the
// people rows of its portal account. An account already gone is no error.
func DropUser( store *db.Store , user_id uint64 ) ( err error ) {
	if _ , err = DeleteUser( store , user_id , 0 ); err != nil && errors.Is( err , db.ErrNotFound ) == false { return }
	own := Account{ ProjectID: PortalProject , RemoteUserID: user_id }
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		tx_err = dropAccountRowsTx( tx , func( account Account ) bool { return account == own } )
		return
	} )
	return
}
