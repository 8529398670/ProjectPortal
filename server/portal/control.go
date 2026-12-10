package portal

import (
	context "context"
	errors "errors"

	db "projectportal/server/db"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
)

// ControlKeyRefusal says why me is no control key the portal can use, or ""
// when it is one: an admin key in the app's control scope, on an app that
// holds instances (INST-33).
func ControlKeyRefusal( me *remote.Me ) ( reason string ) {
	switch {
	case remote.Has( me.Capabilities , remote.CapInstances ) == false:
		reason = "that app does not hold instances yet: it needs the webserver-upgrade (instances)"
	case me.InControl() == false:
		reason = "that key works inside one instance, not in the app's control scope: in the app, sign in as its owner in control (not inside an instance) and use Connect there"
	case me.Role != models.RoleAdmin:
		reason = "that key is not an admin's there"
	}
	return
}

// CheckControlApp asks the app whether it is up and whether the control key
// still works as one, and records the answer.
func CheckControlApp( store *db.Store , secret_key string , app *models.ControlApp ) ( checked *models.ControlApp , err error ) {
	ctx , cancel := context.WithTimeout( context.Background() , checkTimeout )
	defer cancel()
	health , key_status , note := models.HealthUp , models.KeyMissing , ""
	version , contract , capabilities := app.Version , app.Contract , app.Capabilities
	if health_err := remote.Health( ctx , app.BaseURL ); health_err != nil {
		health , note = models.HealthDown , health_err.Error()
	}
	if app.ControlKey != "" && health == models.HealthUp {
		key , open_err := models.OpenRemoteKey( secret_key , app.ControlKey )
		if open_err != nil { return nil , open_err }
		me , key_err := remote.CheckKey( ctx , app.BaseURL , key )
		var remote_err *remote.Error
		switch {
		case key_err == nil && ControlKeyRefusal( me ) == "":
			key_status = models.KeyOK
			version , contract , capabilities = me.Version , me.Contract , me.Capabilities
		case key_err == nil:
			key_status , note = models.KeyNotControl , ControlKeyRefusal( me )
		case errors.As( key_err , &remote_err ) && remote_err.Unauthorized():
			key_status , note = models.KeyInvalid , key_err.Error()
		default:
			key_status , note = app.KeyStatus , key_err.Error()
		}
	} else if app.ControlKey != "" {
		key_status = app.KeyStatus
	}
	checked , err = models.RecordControlCheck( store , app.ID , health , key_status , note , version , contract , capabilities )
	return
}

// CheckAllControlApps checks every control app in store (control.db; an
// instance's database has none).
func CheckAllControlApps( store *db.Store , secret_key string ) ( up int , total int , err error ) {
	apps , err := models.ListControlApps( store )
	if err != nil { return }
	for _ , app := range apps {
		checked , check_err := CheckControlApp( store , secret_key , app )
		if check_err != nil {
			err = errors.Join( err , check_err )
			continue
		}
		total++
		if checked.Health == models.HealthUp { up++ }
	}
	return
}
