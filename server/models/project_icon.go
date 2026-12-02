package models

import (
	sha256 "crypto/sha256"
	hex "encoding/hex"
	errors "errors"
	time "time"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
)

// ProjectIcon is the favicon a project serves, as the portal last fetched
// it. A tile shows it in place of the project's chosen icon.
type ProjectIcon struct {
	ProjectID   uint64 `json:"project_id"`
	ContentType string `json:"content_type"`
	Data        []byte `json:"data"`
	Hash        string `json:"hash"`
}

// IconRefresh is how often the portal looks again for a project's favicon.
const IconRefresh = 6 * time.Hour

// IconDue is whether it is time to look for the project's favicon again.
func ( project *Project ) IconDue( now time.Time ) ( due bool ) {
	due = project.IconCheckedAt == nil || now.Sub( *project.IconCheckedAt ) >= IconRefresh
	return
}

// RecordIcon keeps the favicon found for a project, or forgets the one it
// had when data is nil (it serves none now).
func RecordIcon( store *db.Store , project_id uint64 , content_type string , data []byte ) ( err error ) {
	key := encryption.Uint64ToBytes( project_id )
	hash := ""
	if data != nil {
		sum := sha256.Sum256( append( []byte( content_type + "\n" ) , data... ) )
		hash = hex.EncodeToString( sum[ :8 ] )
	}
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		project := &Project{}
		if tx_err = tx.Get( db.BucketProjects , key , project ); tx_err != nil { return }
		now := time.Now().UTC()
		switch {
		case data == nil:
			tx_err = tx.Delete( db.BucketProjectIcons , key )
		case project.IconHash != hash:
			tx_err = tx.Put( db.BucketProjectIcons , key , &ProjectIcon{ ProjectID: project_id , ContentType: content_type , Data: data , Hash: hash } )
		}
		if tx_err != nil { return }
		project.IconHash , project.IconCheckedAt = hash , &now
		tx_err = tx.Put( db.BucketProjects , key , project )
		return
	} )
	return
}

// GetProjectIcon is the favicon kept for a project; db.ErrNotFound when
// there is none.
func GetProjectIcon( store *db.Store , project_id uint64 ) ( icon *ProjectIcon , err error ) {
	icon = &ProjectIcon{}
	if err = store.Get( db.BucketProjectIcons , encryption.Uint64ToBytes( project_id ) , icon ); err != nil { icon = nil }
	return
}

// PurgeOrphanIcons removes the favicons of projects that are gone.
func PurgeOrphanIcons( store *db.Store ) ( err error ) {
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		_ , tx_err = tx.DeleteWhere( db.BucketProjectIcons , func() any { return &ProjectIcon{} } , func( key []byte , item any ) bool {
			missing := tx.Get( db.BucketProjects , key , &Project{} )
			return errors.Is( missing , db.ErrNotFound )
		} )
		return
	} )
	return
}
