package portal

import (
	context "context"
	io "io"
	http "net/http"
	httptest "net/http/httptest"
	strings "strings"
	sync "sync"
	testing "testing"

	models "projectportal/server/models"
)

// renameApp is an app whose accounts are users, and which records the
// accounts it was asked to rename.
func renameApp( t *testing.T , users string ) ( base string , renamed func() string ) {
	t.Helper()
	lock , asked := sync.Mutex{} , []string{}
	server := httptest.NewServer( http.HandlerFunc( func( w http.ResponseWriter , r *http.Request ) {
		w.Header().Set( "Content-Type" , "application/json" )
		switch {
		case r.URL.Path == "/api/me" && r.Header.Get( "Authorization" ) == "Bearer own-key":
			_ , _ = io.WriteString( w , `{"id":9,"display_name":"Old","role":"user","contract":3}` )
		case r.URL.Path == "/api/me":
			_ , _ = io.WriteString( w , `{"id":4,"display_name":"ProjectPortal","role":"admin","contract":3,"kind":"service"}` )
		case r.URL.Path == "/api/admin/users":
			_ , _ = io.WriteString( w , `{"users":[` + users + `],"total":1}` )
		case strings.HasSuffix( r.URL.Path , "/rename" ):
			lock.Lock()
			asked = append( asked , r.URL.Path )
			lock.Unlock()
			_ , _ = io.WriteString( w , `{"ok":true}` )
		default:
			_ , _ = io.WriteString( w , `{"ok":true}` )
		}
	} ) )
	t.Cleanup( server.Close )
	base = server.URL
	renamed = func() string { lock.Lock(); defer lock.Unlock(); return strings.Join( asked , " " ) }
	return
}

func TestRenameAccounts( t *testing.T ) {
	store := checkStore( t )
	person , err := models.CreateUser( store , "New" , models.RoleUser )
	if err != nil { t.Fatal( err ) }
	admin_key , _ := models.SealRemoteKey( testSecret , "admin-key" )
	own_key , _ := models.SealRemoteKey( testSecret , "own-key" )
	asked := map[string]func() string{}
	add := func( name string , users string , personal string , remote_user_id uint64 ) ( project *models.Project ) {
		base , renamed := renameApp( t , users )
		asked[ name ] = renamed
		project , add_err := models.CreateProject( store , models.ProjectFields{ Name: name , BaseURL: base , Icon: "kanban" , Listed: true } , admin_key )
		if add_err != nil { t.Fatal( add_err ) }
		if project , add_err = Check( store , testSecret , project ); add_err != nil { t.Fatal( add_err ) }
		if remote_user_id != 0 {
			membership := models.Membership{ UserID: person.ID , ProjectID: project.ID , RemoteUserID: remote_user_id , RemoteName: "Old" , Via: models.ViaJoined , PersonalKey: personal }
			if _ , add_err = models.AddMembership( store , membership , true ); add_err != nil { t.Fatal( add_err ) }
		}
		return
	}
	joined := add( "Joined" , `{"id":7,"display_name":"Old","role":"user"}` , "" , 7 )
	keyed := add( "Keyed" , `` , own_key , 9 )
	add( "Named there" , `{"id":7,"display_name":"Nickname","role":"user"}` , "" , 7 )
	add( "Already" , `{"id":7,"display_name":"New","role":"user"}` , "" , 7 )
	add( "Owner" , `{"id":7,"display_name":"Old","role":"admin","owner":true}` , "" , 7 )
	add( "Not theirs" , `{"id":7,"display_name":"Old","role":"user"}` , "" , 0 )
	linked := add( "Linked" , `{"id":5,"display_name":"Old","role":"user"}` , "" , 0 )
	pair := []models.Account{ { ProjectID: models.PortalProject , RemoteUserID: person.ID } , { ProjectID: linked.ID , RemoteUserID: 5 } }
	label , err := models.LinkAccounts( store , 0 , 0 , pair )
	if err != nil { t.Fatal( err ) }
	if _ , err = models.EditPerson( store , label.ID , "Old" , "a note" ); err != nil { t.Fatal( err ) }
	labelled := func( want string ) {
		t.Helper()
		book , read_err := models.ReadPeople( store )
		if read_err != nil { t.Fatal( read_err ) }
		for _ , found := range book.People {
			if found.ID == label.ID && ( found.DisplayName != want || found.Notes != "a note" ) { t.Errorf( "the person is %q (%q), want %q" , found.DisplayName , found.Notes , want ) }
		}
	}

	rows , err := RenameAccounts( context.Background() , store , testSecret , person.ID , "Old" , "New" , true )
	if err != nil { t.Fatal( err ) }
	labelled( "Old" )
	if len( rows ) != 6 { t.Fatalf( "dry run: %+v" , rows ) }
	for name , renamed := range asked {
		if renamed() != "" { t.Errorf( "a dry run renamed in %s" , name ) }
	}

	rows , err = RenameAccounts( context.Background() , store , testSecret , person.ID , "Old" , "New" , false )
	if err != nil { t.Fatal( err ) }
	labelled( "New" )
	for _ , row := range rows {
		if row.Error != "" { t.Errorf( "%s: %s" , row.App , row.Error ) }
		if want := row.App == "Joined" || row.App == "Keyed" || row.App == "Linked"; row.Renamed != want { t.Errorf( "%s: renamed %v" , row.App , row.Renamed ) }
	}
	for name , want := range map[string]string{ "Joined": "/api/admin/users/7/rename" , "Keyed": "/api/account/rename" , "Linked": "/api/admin/users/5/rename" , "Named there": "" , "Already": "" , "Owner": "" , "Not theirs": "" } {
		if got := asked[ name ](); got != want { t.Errorf( "%s was asked %q, want %q" , name , got , want ) }
	}
	for _ , project := range []*models.Project{ joined , keyed } {
		membership , get_err := models.GetMembership( store , person.ID , project.ID )
		if get_err != nil || membership.RemoteName != "New" { t.Errorf( "%s: the portal still says %+v (%v)" , project.Name , membership , get_err ) }
	}
}

func TestRenamePersonFromKeepsAChosenName( t *testing.T ) {
	store := checkStore( t )
	person , err := models.CreateUser( store , "New" , models.RoleUser )
	if err != nil { t.Fatal( err ) }
	label , err := models.LinkAccounts( store , 0 , 0 , []models.Account{ { ProjectID: models.PortalProject , RemoteUserID: person.ID } } )
	if err != nil { t.Fatal( err ) }
	if _ , err = models.EditPerson( store , label.ID , "Chosen" , "" ); err != nil { t.Fatal( err ) }
	if renamed , rename_err := models.RenamePersonFrom( store , label.ID , "Old" , "New" ); renamed || rename_err != nil { t.Fatalf( "%v %v" , renamed , rename_err ) }
	if renamed , rename_err := models.RenamePersonFrom( store , label.ID , "Chosen" , "New" ); renamed == false || rename_err != nil { t.Fatalf( "%v %v" , renamed , rename_err ) }
}

func TestRenameAccountsReportsAnAppThatIsDown( t *testing.T ) {
	store := checkStore( t )
	person , _ := models.CreateUser( store , "New" , models.RoleUser )
	admin_key , _ := models.SealRemoteKey( testSecret , "admin-key" )
	for _ , name := range []string{ "Down" , "Up" } {
		base , _ := renameApp( t , `{"id":7,"display_name":"Old","role":"user"}` )
		project , err := models.CreateProject( store , models.ProjectFields{ Name: name , BaseURL: base , Icon: "kanban" , Listed: true } , admin_key )
		if err != nil { t.Fatal( err ) }
		if name == "Up" { _ , err = Check( store , testSecret , project ) }
		if err != nil { t.Fatal( err ) }
		if _ , err = models.AddMembership( store , models.Membership{ UserID: person.ID , ProjectID: project.ID , RemoteUserID: 7 , Via: models.ViaJoined } , true ); err != nil { t.Fatal( err ) }
	}
	rows , err := RenameAccounts( context.Background() , store , testSecret , person.ID , "Old" , "New" , false )
	if err != nil || len( rows ) != 2 { t.Fatalf( "%+v %v" , rows , err ) }
	if rows[ 0 ].Error == "" || rows[ 0 ].Renamed || rows[ 1 ].Renamed == false { t.Fatalf( "%+v" , rows ) }
}
