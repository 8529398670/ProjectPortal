package portal

import (
	io "io"
	http "net/http"
	httptest "net/http/httptest"
	filepath "path/filepath"
	testing "testing"

	config "projectportal/server/config"
	db "projectportal/server/db"
	models "projectportal/server/models"
)

// A rename on the app reaches the name on the portal's tile: through the
// account list for one the portal signs in, through /api/me for one with a
// key of their own. An app that gives no answer leaves the names alone.
func TestSyncPeopleRefreshesRemoteNames( t *testing.T ) {
	down := false
	server := httptest.NewServer( http.HandlerFunc( func( w http.ResponseWriter , r *http.Request ) {
		w.Header().Set( "Content-Type" , "application/json" )
		own := r.Header.Get( "Authorization" ) == "Bearer own-key-1"
		switch {
		case down:
			w.WriteHeader( http.StatusBadGateway )
		case r.URL.Path == "/api/me" && own:
			_ , _ = io.WriteString( w , `{"id":9,"display_name":"Key Person","role":"admin","contract":3}` )
		case r.URL.Path == "/api/me":
			_ , _ = io.WriteString( w , `{"id":4,"display_name":"ProjectPortal","role":"admin","contract":3,"kind":"service"}` )
		case r.URL.Path == "/api/admin/users" && own == false:
			_ , _ = io.WriteString( w , `{"users":[{"id":7,"display_name":"New Name","role":"user"},{"id":8,"display_name":"Not Theirs","role":"user"}],"total":2}` )
		default:
			_ , _ = io.WriteString( w , `{"ok":true}` )
		}
	} ) )
	defer server.Close()
	store , err := db.Open( &config.Config{ DatabasePath: filepath.Join( t.TempDir() , "test.db" ) } )
	if err != nil { t.Fatal( err ) }
	defer store.Close()
	admin_key , _ := models.SealRemoteKey( testSecret , "admin-key-1" )
	own_key , _ := models.SealRemoteKey( testSecret , "own-key-1" )
	project , err := models.CreateProject( store , models.ProjectFields{ Name: "App" , BaseURL: server.URL , Icon: "kanban" , Listed: true } , admin_key )
	if err != nil { t.Fatal( err ) }
	if project , err = Check( store , testSecret , project ); err != nil { t.Fatal( err ) }

	plain , _ := models.CreateUser( store , "Plain" , models.RoleUser )
	keyed , _ := models.CreateUser( store , "Keyed" , models.RoleUser )
	for _ , membership := range []models.Membership{
		{ UserID: plain.ID , ProjectID: project.ID , RemoteUserID: 7 , RemoteName: "Old Name" , Via: models.ViaJoined } ,
		{ UserID: keyed.ID , ProjectID: project.ID , RemoteUserID: 8 , RemoteName: "Old Key Name" , Via: models.ViaLinked , PersonalKey: own_key } ,
	} {
		if _ , err = models.AddMembership( store , membership , true ); err != nil { t.Fatal( err ) }
	}
	expect := func( when string ) {
		t.Helper()
		for user_id , want := range map[uint64]string{ plain.ID: "New Name" , keyed.ID: "Key Person" } {
			membership , get_err := models.GetMembership( store , user_id , project.ID )
			if get_err != nil { t.Fatal( get_err ) }
			if membership.RemoteName != want { t.Errorf( "%s: name is %q, want %q" , when , membership.RemoteName , want ) }
		}
	}
	if _ , err = SyncPeople( store , testSecret ); err != nil { t.Fatal( err ) }
	expect( "after a sync" )
	account := models.Account{ ProjectID: project.ID , RemoteUserID: 7 }
	if name := models.AccountNameOr( store , account , "fallback" ); name != "New Name" { t.Errorf( "AccountNameOr: %q" , name ) }
	account.RemoteUserID = 99
	if name := models.AccountNameOr( store , account , "fallback" ); name != "fallback" { t.Errorf( "AccountNameOr, unseen: %q" , name ) }
	down = true
	_ , _ = SyncPeople( store , testSecret )
	expect( "with the app down" )
}
