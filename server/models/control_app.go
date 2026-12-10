package models

import (
	errors "errors"
	sort "sort"
	time "time"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
)

// ControlApp is an app the portal's owner holds a control key for (portal
// contract v4, INST-33): an admin key of the portal's service account in
// the app's control scope. It may list and create the app's instances and
// nothing else. Control apps live only in control.db; each group (portal
// instance) has its own catalog of the app instances made for it.
type ControlApp struct {
	ID           uint64     `json:"id"`
	Name         string     `json:"name"`
	BaseURL      string     `json:"base_url"`
	ControlKey   string     `json:"control_key"` // sealed like Project.AdminKey
	Health       string     `json:"health,omitempty"`
	KeyStatus    string     `json:"key_status,omitempty"`
	CheckNote    string     `json:"check_note,omitempty"`
	CheckedAt    *time.Time `json:"checked_at,omitempty"`
	Version      string     `json:"version,omitempty"`
	Contract     int        `json:"contract,omitempty"`
	Capabilities []string   `json:"capabilities,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// Control key states, beside the KeyOK family Project uses.
const (
	KeyNotControl = "not_control" // works, but is not a control key there
)

var ErrControlAppExists = errors.New( "that app already has a control key here" )

// CreateControlApp adds an app with its sealed control key.
func CreateControlApp( store *db.Store , name string , base_url string , sealed_key string ) ( app *ControlApp , err error ) {
	if validProjectName( name ) == false { return nil , ErrBadProjectName }
	if base_url , err = NormalizeBaseURL( base_url ); err != nil { return }
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		exists := false
		tx_err = tx.ForEach( db.BucketControlApps , func() any { return &ControlApp{} } , func( key []byte , item any ) bool {
			if item.( *ControlApp ).BaseURL == base_url { exists = true }
			return exists == false
		} )
		if tx_err != nil { return }
		if exists { return ErrControlAppExists }
		next_id , tx_err := tx.NextSequence( db.BucketControlApps )
		if tx_err != nil { return }
		now := time.Now().UTC()
		app = &ControlApp{ ID: next_id , Name: name , BaseURL: base_url , ControlKey: sealed_key , CreatedAt: now , UpdatedAt: now }
		tx_err = tx.Put( db.BucketControlApps , encryption.Uint64ToBytes( app.ID ) , app )
		return
	} )
	if err != nil { app = nil }
	return
}

// GetControlApp is one control app, or db.ErrNotFound.
func GetControlApp( store *db.Store , app_id uint64 ) ( app *ControlApp , err error ) {
	app = &ControlApp{}
	if err = store.Get( db.BucketControlApps , encryption.Uint64ToBytes( app_id ) , app ); err != nil { app = nil }
	return
}

// ListControlApps is every control app, by name.
func ListControlApps( store *db.Store ) ( apps []*ControlApp , err error ) {
	apps = []*ControlApp{}
	err = store.ForEach( db.BucketControlApps , func() any { return &ControlApp{} } , func( key []byte , item any ) bool {
		apps = append( apps , item.( *ControlApp ) )
		return true
	} )
	sort.SliceStable( apps , func( i , j int ) bool { return apps[ i ].Name < apps[ j ].Name } )
	return
}

// updateControlApp changes one control app in a write.
func updateControlApp( store *db.Store , app_id uint64 , mutate func( app *ControlApp ) ) ( app *ControlApp , err error ) {
	err = store.UpdateValue( db.BucketControlApps , encryption.Uint64ToBytes( app_id ) , func() any { return &ControlApp{} } , func( item any ) ( mutate_err error ) {
		app = item.( *ControlApp )
		mutate( app )
		app.UpdatedAt = time.Now().UTC()
		return
	} )
	if err != nil { app = nil }
	return
}

// SetControlKey replaces an app's sealed control key.
func SetControlKey( store *db.Store , app_id uint64 , sealed_key string ) ( app *ControlApp , err error ) {
	app , err = updateControlApp( store , app_id , func( app *ControlApp ) {
		app.ControlKey , app.KeyStatus , app.CheckNote = sealed_key , "" , ""
	} )
	return
}

// RecordControlCheck keeps what the last check found.
func RecordControlCheck( store *db.Store , app_id uint64 , health string , key_status string , note string , version string , contract int , capabilities []string ) ( app *ControlApp , err error ) {
	app , err = updateControlApp( store , app_id , func( app *ControlApp ) {
		now := time.Now().UTC()
		app.Health , app.KeyStatus , app.CheckNote , app.CheckedAt = health , key_status , note , &now
		if key_status == KeyOK { app.Version , app.Contract , app.Capabilities = version , contract , capabilities }
	} )
	return
}

// DeleteControlApp forgets an app's control key. The groups' own catalog
// entries for its instances stay as they are.
func DeleteControlApp( store *db.Store , app_id uint64 ) ( err error ) {
	if _ , err = GetControlApp( store , app_id ); err != nil { return }
	err = store.Delete( db.BucketControlApps , encryption.Uint64ToBytes( app_id ) )
	return
}
