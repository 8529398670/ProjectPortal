package portal

import (
	io "io"
	http "net/http"
	httptest "net/http/httptest"
	filepath "path/filepath"
	slices "slices"
	strings "strings"
	testing "testing"
	time "time"

	config "projectportal/server/config"
	db "projectportal/server/db"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
)

func TestControlKeyRefusal( t *testing.T ) {
	cases := []struct {
		name string
		me   *remote.Me
		want string
	}{
		{ "no instances capability" , &remote.Me{ Role: "admin" , Scope: "c" , Capabilities: []string{ remote.CapKeyMinting } } , "does not hold instances" },
		{ "an instance's key" , &remote.Me{ Role: "admin" , Scope: "iabcdefghijk" , Capabilities: []string{ remote.CapInstances } } , "not in the app's control scope" },
		{ "a v3 key with no scope" , &remote.Me{ Role: "admin" , Capabilities: []string{ remote.CapInstances } } , "not in the app's control scope" },
		{ "not an admin" , &remote.Me{ Role: "user" , Scope: "c" , Capabilities: []string{ remote.CapInstances } } , "not an admin" },
		{ "a control key" , &remote.Me{ Role: "admin" , Scope: "c" , Capabilities: []string{ remote.CapInstances } } , "" },
	}
	for _ , each := range cases {
		got := ControlKeyRefusal( each.me )
		if each.want == "" && got != "" || each.want != "" && strings.Contains( got , each.want ) == false {
			t.Errorf( "%s: %q, want %q" , each.name , got , each.want )
		}
	}
}

// scopedApp is a v4 app whose /api/me answers a fixed scope and contract.
func scopedApp( t *testing.T , scope string , contract string ) ( base string ) {
	t.Helper()
	server := httptest.NewServer( http.HandlerFunc( func( w http.ResponseWriter , r *http.Request ) {
		switch r.URL.Path {
		case "/api/health":
			_ , _ = io.WriteString( w , `{"ok":true}` )
		case "/api/me":
			w.Header().Set( "Content-Type" , "application/json" )
			_ , _ = io.WriteString( w , `{"id":4,"role":"admin","contract":` + contract + `,"kind":"service","version":"v","capabilities":["instances"],
				"scope":"` + scope + `","instance":{"id":"` + scope + `","name":"Lab"}}` )
		default:
			w.WriteHeader( http.StatusNotFound )
		}
	} ) )
	t.Cleanup( server.Close )
	base = server.URL
	return
}

func checkStore( t *testing.T ) ( store *db.Store ) {
	t.Helper()
	store , err := db.Open( &config.Config{ DatabasePath: filepath.Join( t.TempDir() , "test.db" ) } )
	if err != nil { t.Fatal( err ) }
	t.Cleanup( func() { store.Close() } )
	return
}

func checkWithKey( t *testing.T , store *db.Store , base string , key string ) ( project *models.Project ) {
	t.Helper()
	sealed , err := models.SealRemoteKey( testSecret , key )
	if err != nil { t.Fatal( err ) }
	project , err = models.CreateProject( store , models.ProjectFields{ Name: "App" , BaseURL: base , Listed: true } , sealed )
	if err != nil { t.Fatal( err ) }
	if project , err = Check( store , testSecret , project ); err != nil { t.Fatal( err ) }
	return
}

func TestCheckRefusesAControlKeyOnAProject( t *testing.T ) {
	store := checkStore( t )
	project := checkWithKey( t , store , scopedApp( t , "c" , "4" ) , "c.id.secret" )
	if project.KeyStatus != models.KeyNotAdmin || project.CheckNote != ControlKeyNote { t.Fatalf( "control key: %q %q" , project.KeyStatus , project.CheckNote ) }
	if project.Contract != 0 { t.Fatalf( "a control key's facts were recorded: %+v" , project.KeyFacts ) }
}

func TestCheckFlagsALegacyKeyOnAV4App( t *testing.T ) {
	now := time.Now()
	store := checkStore( t )
	legacy := checkWithKey( t , store , scopedApp( t , "iabcdefghijk" , "4" ) , "id.secret" )
	if legacy.KeyStatus != models.KeyOK || legacy.KeyFacts.LegacyKey == false || legacy.KeyFacts.Scope != "iabcdefghijk" || legacy.KeyFacts.InstanceName != "Lab" {
		t.Fatalf( "two-part key: %q %+v" , legacy.KeyStatus , legacy.KeyFacts )
	}
	if slices.Contains( KeyWarnings( legacy , now ) , WarnLegacyKey ) == false { t.Fatalf( "no legacy_key warning: %v" , KeyWarnings( legacy , now ) ) }

	store = checkStore( t )
	modern := checkWithKey( t , store , scopedApp( t , "iabcdefghijk" , "4" ) , "iabcdefghijk.id.secret" )
	if modern.KeyStatus != models.KeyOK || modern.KeyFacts.LegacyKey { t.Fatalf( "three-part key: %q %+v" , modern.KeyStatus , modern.KeyFacts ) }
	if slices.Contains( KeyWarnings( modern , now ) , WarnLegacyKey ) { t.Fatalf( "legacy_key on a three-part key: %v" , KeyWarnings( modern , now ) ) }

	// A two-part key on an app from before contract 4 is simply how keys were.
	store = checkStore( t )
	old := checkWithKey( t , store , scopedApp( t , "" , "3" ) , "id.secret" )
	if old.KeyFacts.LegacyKey || slices.Contains( KeyWarnings( old , now ) , WarnLegacyKey ) { t.Fatalf( "legacy_key on a v3 app: %+v" , old.KeyFacts ) }
}

func TestIsLegacyKey( t *testing.T ) {
	for key , want := range map[ string ]bool{ "id.secret": true , " id.secret ": true , "c.id.secret": false , "secret": false , "": false } {
		if IsLegacyKey( key ) != want { t.Errorf( "IsLegacyKey(%q) != %v" , key , want ) }
	}
}

func TestCheckControlApp( t *testing.T ) {
	store := checkStore( t )
	sealed , err := models.SealRemoteKey( testSecret , "c.id.secret" )
	if err != nil { t.Fatal( err ) }
	good , err := models.CreateControlApp( store , "Good" , scopedApp( t , "c" , "4" ) , sealed )
	if err != nil { t.Fatal( err ) }
	checked , err := CheckControlApp( store , testSecret , good )
	if err != nil || checked.KeyStatus != models.KeyOK || checked.Health != models.HealthUp || checked.Contract != 4 || remote.Has( checked.Capabilities , remote.CapInstances ) == false {
		t.Fatalf( "control app: %+v %v" , checked , err )
	}

	inside , err := models.CreateControlApp( store , "Inside" , scopedApp( t , "iabcdefghijk" , "4" ) , sealed )
	if err != nil { t.Fatal( err ) }
	if checked , err = CheckControlApp( store , testSecret , inside ); err != nil || checked.KeyStatus != models.KeyNotControl || checked.CheckNote == "" {
		t.Fatalf( "instance key as a control key: %+v %v" , checked , err )
	}

	none , err := models.CreateControlApp( store , "None" , scopedApp( t , "c" , "4" ) , "" )
	if err != nil { t.Fatal( err ) }
	if checked , err = CheckControlApp( store , testSecret , none ); err != nil || checked.KeyStatus != models.KeyMissing { t.Fatalf( "no key: %+v %v" , checked , err ) }
}
