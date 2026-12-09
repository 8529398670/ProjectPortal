package portal

import (
	io "io"
	http "net/http"
	httptest "net/http/httptest"
	filepath "path/filepath"
	slices "slices"
	sync "sync"
	testing "testing"
	time "time"

	config "projectportal/server/config"
	db "projectportal/server/db"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
)

func v3Project( facts models.KeyFacts , capabilities ...string ) ( project *models.Project ) {
	project = &models.Project{ AdminKey: "sealed" , KeyStatus: models.KeyOK , Contract: 3 , Capabilities: capabilities , KeyFacts: facts }
	return
}

func TestKeyWarnings( t *testing.T ) {
	now := time.Date( 2026 , 11 , 22 , 0 , 0 , 0 , 0 , time.UTC )
	soon , later , gone := now.Add( 10 * 24 * time.Hour ) , now.Add( 200 * 24 * time.Hour ) , now.Add( -time.Hour )
	all := []string{ remote.CapServiceAccounts , remote.CapKeyMinting , remote.CapKeyGrants }
	cases := []struct {
		name    string
		project *models.Project
		want    []string
	}{
		{ "connect key, healthy" , v3Project( models.KeyFacts{ Kind: "service" , Grants: true , MayMintKeys: true , ExpiresAt: &later } , all... ) , []string{} },
		{ "owner's key" , v3Project( models.KeyFacts{ Owner: true , Kind: "person" , Grants: true , MayMintKeys: true } , all... ) , []string{ WarnOwnerKey } },
		{ "hand-made admin" , v3Project( models.KeyFacts{ Kind: "person" , Grants: true , MayMintKeys: true } , all... ) , []string{ WarnNotService } },
		{ "cannot mint" , v3Project( models.KeyFacts{ Kind: "service" , Grants: true } , all... ) , []string{ WarnCannotMint } },
		{ "no minting in app" , v3Project( models.KeyFacts{ Kind: "service" , Grants: true } , remote.CapServiceAccounts ) , []string{} },
		{ "expires soon" , v3Project( models.KeyFacts{ Kind: "service" , Grants: true , MayMintKeys: true , ExpiresAt: &soon } , all... ) , []string{ WarnExpiresSoon } },
		{ "expired" , v3Project( models.KeyFacts{ Kind: "service" , Grants: true , MayMintKeys: true , ExpiresAt: &gone } , all... ) , []string{ WarnExpired } },
		{ "v2 app" , &models.Project{ AdminKey: "sealed" , KeyStatus: models.KeyOK , Contract: 2 } , []string{} },
		{ "broken key" , &models.Project{ AdminKey: "sealed" , KeyStatus: models.KeyInvalid , Contract: 3 , KeyFacts: models.KeyFacts{ Owner: true } } , []string{} },
	}
	for _ , each := range cases {
		if got := KeyWarnings( each.project , now ); slices.Equal( got , each.want ) == false {
			t.Errorf( "%s: %v, want %v" , each.name , got , each.want )
		}
	}
}

func TestFactsOf( t *testing.T ) {
	expires := time.Now().Add( time.Hour )
	facts := FactsOf( &remote.Me{ ID: 9 , IsOwner: false , Kind: "service" , Skill: "go-webserver" , SkillCommit: "abc1234" ,
		Key: &remote.KeyGrant{ ID: "k" , Name: "ProjectPortal" , MayMintKeys: true , ExpiresAt: &expires } } )
	if facts.AccountID != 9 || facts.Grants == false || facts.MayMintKeys == false || facts.ExpiresAt == nil || facts.SkillCommit != "abc1234" {
		t.Fatalf( "facts: %+v" , facts )
	}
	if FactsOf( &remote.Me{ IsOwner: true } ).Owner == false { t.Fatal( "is_owner not read as owner" ) }
	if FactsOf( &remote.Me{} ).Grants { t.Fatal( "grants without a key" ) }
}

// iconApp is a v3 app whose version and favicon the test changes, as a
// redeploy would.
type iconApp struct {
	mutex   sync.Mutex
	version string
	icon    []byte
}

func ( app *iconApp ) ServeHTTP( w http.ResponseWriter , r *http.Request ) {
	app.mutex.Lock()
	defer app.mutex.Unlock()
	switch r.URL.Path {
	case "/api/health":
		_ , _ = io.WriteString( w , `{"ok":true}` )
	case "/api/me":
		w.Header().Set( "Content-Type" , "application/json" )
		_ , _ = io.WriteString( w , `{"id":4,"role":"admin","contract":3,"kind":"service","version":"` + app.version + `"}` )
	case "/favicon.ico":
		_ , _ = w.Write( app.icon )
	default:
		w.WriteHeader( http.StatusNotFound )
	}
}

func TestCheckRefetchesIconAfterRedeploy( t *testing.T ) {
	ico := func( mark byte ) []byte { return []byte{ 0 , 0 , 1 , 0 , mark } }
	app := &iconApp{ version: "2026.12.08-1200" , icon: ico( 'a' ) }
	server := httptest.NewServer( app )
	t.Cleanup( server.Close )
	store , err := db.Open( &config.Config{ DatabasePath: filepath.Join( t.TempDir() , "test.db" ) } )
	if err != nil { t.Fatal( err ) }
	t.Cleanup( func() { store.Close() } )
	sealed , err := models.SealRemoteKey( testSecret , "secret" )
	if err != nil { t.Fatal( err ) }
	project , err := models.CreateProject( store , models.ProjectFields{ Name: "App" , BaseURL: server.URL , Icon: "kanban" , Listed: true } , sealed )
	if err != nil { t.Fatal( err ) }
	stored := func() byte {
		icon , get_err := models.GetProjectIcon( store , project.ID )
		if get_err != nil { t.Fatal( get_err ) }
		return icon.Data[ len( icon.Data ) - 1 ]
	}
	if project , err = Check( store , testSecret , project ); err != nil { t.Fatal( err ) }
	if stored() != 'a' { t.Fatal( "first check did not keep the icon" ) }

	app.mutex.Lock()
	app.icon = ico( 'b' )
	app.mutex.Unlock()
	if project , err = Check( store , testSecret , project ); err != nil { t.Fatal( err ) }
	if stored() != 'a' { t.Fatal( "icon fetched again with no redeploy, before IconRefresh" ) }

	app.mutex.Lock()
	app.version = "2026.12.08-2358"
	app.mutex.Unlock()
	if project , err = Check( store , testSecret , project ); err != nil { t.Fatal( err ) }
	if stored() != 'b' { t.Fatal( "new version did not fetch the icon again" ) }
}
