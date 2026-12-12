package models

// What copying or mirroring one account into another (user_data.go) does with
// the portal's own records. None of them is one person's data that can be
// copied as it is, so each is listed as not copied, with the reason the
// Copy and Mirrors screens show.
//
// Never registered at all: BucketControlApps (the owner's control keys for
// other apps) and the keys sealed in projects and memberships. Credentials
// are never copied.
//
// Not listed: BucketGroupMoves (the owner's journal in control.db, nobody's
// personal data) and BucketProjectIcons (part of the catalog).
func init() {
	RegisterUserDataNotCopied( "memberships" , "each is the person's own account on another app, and may hold their own key there: Duplicate or Import data on the Users screen makes the new account its own on each app" )
	RegisterUserDataNotCopied( "projects" , "the catalog is the portal's, shared by everyone on it" )
	RegisterUserDataNotCopied( "people" , "the people book is shared by the portal's admins, not one person's" )
}
