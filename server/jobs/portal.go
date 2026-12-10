package jobs

import (
	errors "errors"
	fmt "fmt"
	time "time"

	config "projectportal/server/config"
	db "projectportal/server/db"
	instances "projectportal/server/instances"
	models "projectportal/server/models"
	portal "projectportal/server/portal"
)

const projectHealthInterval = 5 * time.Minute

// Portal registers the portal's own jobs: checking every project in the
// catalog, and clearing out what deleted projects and accounts left behind.
// Each group (instance) has its own catalog, so every job runs once per
// database (PerScope); control.db has none of these records and is a no-op.
func Portal( registry *Registry , manager *instances.Manager , settings *config.Holder ) {
	registry.Register( "project-health" , projectHealthInterval , PerScope( manager , func( store *db.Store ) Func { return projectHealth( store , settings ) } ) )
	registry.Register( "key-rotation" , housekeepingInterval , PerScope( manager , func( store *db.Store ) Func { return keyRotation( store , settings ) } ) )
	registry.Register( "people-sync" , housekeepingInterval , PerScope( manager , func( store *db.Store ) Func { return peopleSync( store , settings ) } ) )
	registry.Register( "portal-purge" , housekeepingInterval , PerScope( manager , portalPurge ) )
}

func projectHealth( store *db.Store , settings *config.Holder ) Func {
	return func() ( note string , err error ) {
		if store.Scope() == instances.ControlScope {
			up , total , control_err := portal.CheckAllControlApps( store , settings.Get().SecretKey )
			note = fmt.Sprintf( "%d of %d control apps up" , up , total )
			err = control_err
			return
		}
		up , total , err := portal.CheckAll( store , settings.Get().SecretKey )
		note = fmt.Sprintf( "%d of %d projects up" , up , total )
		return
	}
}

// keyRotation runs hourly, so a key due today rotates within the hour; each
// key itself rotates every catalog.rotate_key_days.
func keyRotation( store *db.Store , settings *config.Holder ) Func {
	return func() ( note string , err error ) {
		rotated , err := portal.RotateDue( store , settings.Get().SecretKey , settings.Get().Catalog.RotateKeyAfter )
		note = fmt.Sprintf( "rotated %d keys" , rotated )
		return
	}
}

func peopleSync( store *db.Store , settings *config.Holder ) Func {
	return func() ( note string , err error ) {
		accounts , err := portal.SyncPeople( store , settings.Get().SecretKey )
		note = fmt.Sprintf( "%d accounts seen" , accounts )
		return
	}
}

func portalPurge( store *db.Store ) Func {
	return func() ( note string , err error ) {
		projects , projects_err := models.PurgeDeletedProjects( store )
		orphans , orphans_err := models.PurgeOrphanMemberships( store )
		keys_err := models.PurgeLeftKeys( store )
		icons_err := models.PurgeOrphanIcons( store )
		note = fmt.Sprintf( "removed %d deleted projects, %d memberships of deleted accounts" , projects , orphans )
		err = errors.Join( projects_err , orphans_err , keys_err , icons_err )
		return
	}
}
