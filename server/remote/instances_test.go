package remote

import (
	context "context"
	io "io"
	http "net/http"
	strings "strings"
	testing "testing"
)

func TestCheckKeyReadsContractV4Scope( t *testing.T ) {
	base := fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
		"GET /api/me": answer( 200 , `{"id":3,"role":"admin","contract":4,"capabilities":["instances"],"kind":"service",
			"scope":"c","instance":null}` ),
	} )
	me , err := CheckKey( context.Background() , base , "c.k.secret" )
	if err != nil { t.Fatal( err ) }
	if me.Scope != ScopeControl || me.InControl() == false || me.Instance != nil {
		t.Fatalf( "control scope not read: %+v" , me )
	}

	base = fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
		"GET /api/me": answer( 200 , `{"id":3,"role":"admin","contract":4,"scope":"i7","instance":{"id":"i7","name":"Lab"}}` ),
	} )
	me , err = CheckKey( context.Background() , base , "i7.k.secret" )
	if err != nil { t.Fatal( err ) }
	if me.InControl() || me.Scope != "i7" || me.Instance == nil || me.Instance.ID != "i7" || me.Instance.Name != "Lab" {
		t.Fatalf( "instance scope not read: %+v" , me )
	}

	var nobody *Me
	if nobody.InControl() { t.Fatal( "nil Me is in control" ) }
	if ( &Me{} ).InControl() { t.Fatal( "a v3 Me is in control" ) }
}

func TestCreateInstance( t *testing.T ) {
	var sent , auth string
	base := fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
		"POST /api/owner/instances": func( w http.ResponseWriter , r *http.Request ) {
			auth = r.Header.Get( "Authorization" )
			raw , _ := io.ReadAll( r.Body )
			sent = string( raw )
			answer( 201 , `{"iid":"i9","admin_user_id":12,"login_path":"/login/abc","portal_key":{"id":"k2","credential":"i9.k2.secret"}}` )( w , r )
		},
	} )
	made , err := CreateInstance( context.Background() , base , "c.k.secret" , "Lab" , "Ada" )
	if err != nil { t.Fatal( err ) }
	if made.IID != "i9" || made.AdminUserID != 12 || made.PortalKey == nil || made.PortalKey.Credential != "i9.k2.secret" || made.PortalKey.ID != "k2" {
		t.Fatalf( "reply not read: %+v" , made )
	}
	if made.AdminLink != base + "/login/abc" { t.Fatalf( "admin link %q" , made.AdminLink ) }
	if auth != "Bearer c.k.secret" { t.Fatalf( "sent %q" , auth ) }
	if strings.Contains( sent , `"name":"Lab"` ) == false || strings.Contains( sent , `"admin_name":"Ada"` ) == false { t.Fatalf( "body %s" , sent ) }
}

func TestCreateInstanceOddLoginPathGivesNoLink( t *testing.T ) {
	base := fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
		"POST /api/owner/instances": answer( 201 , `{"iid":"i9","admin_user_id":12,"login_path":"//evil.example/x","portal_key":{"id":"k2","credential":"c"}}` ),
	} )
	made , err := CreateInstance( context.Background() , base , "k" , "Lab" , "" )
	if err != nil { t.Fatal( err ) }
	if made.AdminLink != "" { t.Fatalf( "link made from an odd path: %q" , made.AdminLink ) }
}

func TestCreateInstanceWithoutPortalKeyFails( t *testing.T ) {
	for _ , body := range []string{
		`{"iid":"i9","admin_user_id":12,"login_path":"/login/abc"}` ,
		`{"iid":"i9","portal_key":{"id":"k2","credential":""}}` ,
		`{"portal_key":{"id":"k2","credential":"c"}}` ,
	} {
		base := fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
			"POST /api/owner/instances": answer( 201 , body ),
		} )
		made , err := CreateInstance( context.Background() , base , "k" , "Lab" , "" )
		if err == nil || made != nil { t.Errorf( "%s: taken: %+v %v" , body , made , err ) }
	}
}

func TestCreateInstanceRefusalCarriesCode( t *testing.T ) {
	base := fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
		"POST /api/owner/instances": answer( 409 , `{"error":"full","code":"instance_full"}` ),
	} )
	_ , err := CreateInstance( context.Background() , base , "k" , "Lab" , "" )
	if CodeOf( err ) != CodeInstanceFull { t.Fatalf( "code %q: %v" , CodeOf( err ) , err ) }
}

func TestListInstances( t *testing.T ) {
	base := fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
		"GET /api/owner/instances": answer( 200 , `{"instances":[{"iid":"i1","name":"One","status":"active","accounts":3,"created_at":"2026-11-01T10:00:00Z"},
			{"iid":"i2","name":"Two","status":"archived","accounts":0,"created_at":"2026-11-02T10:00:00Z","archived_at":"2026-11-03T10:00:00Z"}]}` ),
	} )
	list , err := ListInstances( context.Background() , base , "k" )
	if err != nil { t.Fatal( err ) }
	if len( list ) != 2 || list[ 0 ].IID != "i1" || list[ 0 ].Accounts != 3 || list[ 0 ].ArchivedAt != nil || list[ 1 ].ArchivedAt == nil {
		t.Fatalf( "instances: %+v" , list )
	}

	base = fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
		"GET /api/owner/instances": answer( 200 , `{}` ),
	} )
	list , err = ListInstances( context.Background() , base , "k" )
	if err != nil || list == nil || len( list ) != 0 { t.Fatalf( "empty list: %#v %v" , list , err ) }
}

func TestInstanceRefusalsAreWorded( t *testing.T ) {
	cases := []struct {
		code string
		want string
	}{
		{ CodeInstanceFull , "account limit" },
		{ CodeInstanceQuota , "storage limit" },
		{ CodeInstanceOffline , "restored" },
		{ CodeInstancePurged , "deleted for good" },
		{ CodeOwnerSeat , "owner's seat" },
		{ CodeTwoFactorNeeded , "two-factor" },
	}
	for _ , each := range cases {
		base := fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
			"POST /api/admin/users/3/role": answer( 409 , `{"error":"x","code":"` + each.code + `"}` ),
		} )
		err := SetRole( context.Background() , base , "k" , 3 , "user" )
		if CodeOf( err ) != each.code { t.Errorf( "%s: code %q" , each.code , CodeOf( err ) ) }
		if err == nil || strings.Contains( err.Error() , each.want ) == false {
			t.Errorf( "%s: message %v, want %q" , each.code , err , each.want )
		}
	}
}

func TestRenameInstance( t *testing.T ) {
	var sent , auth string
	base := fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
		"POST /api/owner/instances/i9/rename": func( w http.ResponseWriter , r *http.Request ) {
			auth = r.Header.Get( "Authorization" )
			raw , _ := io.ReadAll( r.Body )
			sent = string( raw )
			answer( 200 , `{"ok":true}` )( w , r )
		},
	} )
	if err := RenameInstance( context.Background() , base , "c.k.secret" , "i9" , "Family" ); err != nil { t.Fatal( err ) }
	if auth != "Bearer c.k.secret" || strings.Contains( sent , `"name":"Family"` ) == false { t.Fatalf( "sent %q %s" , auth , sent ) }
}
