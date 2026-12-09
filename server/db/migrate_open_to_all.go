package db

// migrateOpenToAll is migration 2. Projects were off for everyone, with a
// per-project list of people allowed (allowed_user_ids), so every new project
// had to be switched on for every person. They are now open to everyone, with
// a per-project list of people an admin kept them from (blocked_user_ids).
// Every project starts open to everyone: the allow list is dropped and the
// block list starts empty.
func migrateOpenToAll( tx *Tx ) ( err error ) {
	err = tx.EachRecord( BucketProjects , func( key []byte , record map[string]any ) ( changed bool , visit_err error ) {
		if _ , has := record[ "allowed_user_ids" ]; has {
			delete( record , "allowed_user_ids" )
			changed = true
		}
		return
	} )
	return
}
