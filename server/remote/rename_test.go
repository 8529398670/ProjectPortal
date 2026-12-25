package remote

import (
	context "context"
	io "io"
	http "net/http"
	strings "strings"
	testing "testing"
)

// signInApp is an app with one instance admin, #2, whose login link is
// "i7.t.secret". login is what redeeming it answers. calls is what it was
// asked to do, in order.
func signInApp( t *testing.T , login string , rename func( http.ResponseWriter , *http.Request ) ) ( base string , calls *[]string ) {
	t.Helper()
	calls = &[]string{}
	session := func( next func( http.ResponseWriter , *http.Request ) ) func( http.ResponseWriter , *http.Request ) {
		return func( w http.ResponseWriter , r *http.Request ) {
			*calls = append( *calls , r.URL.Path )
			cookie , err := r.Cookie( "app_session" )
			if err != nil || cookie.Value != "i7.s.secret" || r.Header.Get( "Authorization" ) != "" {
				answer( 401 , `{"error":"no session"}` )( w , r )
				return
			}
			if r.Method == http.MethodPost {
				raw , _ := io.ReadAll( r.Body )
				if strings.Contains( string( raw ) , `"csrf_token":"csrf-1"` ) == false {
					answer( 403 , `{"error":"invalid csrf token"}` )( w , r )
					return
				}
				if r.URL.Path == "/api/account/rename" && ( strings.Contains( string( raw ) , `"display_name":"New"` ) == false || strings.Contains( string( raw ) , `"expect":"Old"` ) == false ) {
					t.Errorf( "rename body %s" , raw )
				}
			}
			next( w , r )
		}
	}
	base = fakeApp( t , map[string]func( http.ResponseWriter , *http.Request ){
		"POST /api/admin/users/2/reissue-login": answer( 200 , `{"login_path":"/login/i7.t.secret"}` ),
		"POST /api/login": func( w http.ResponseWriter , r *http.Request ) {
			raw , _ := io.ReadAll( r.Body )
			if string( raw ) != `{"credential":"i7.t.secret"}` { t.Errorf( "login body %s" , raw ) }
			if strings.Contains( login , "challenge" ) == false { http.SetCookie( w , &http.Cookie{ Name: "app_session" , Value: "i7.s.secret" , Secure: true , HttpOnly: true } ) }
			answer( 200 , login )( w , r )
		},
		"GET /api/me":              session( answer( 200 , `{"id":2,"csrf_token":"csrf-1"}` ) ),
		"POST /api/account/rename": session( rename ),
		"POST /api/logout":         session( answer( 200 , `{"ok":true}` ) ),
	} )
	return
}

func TestRenameSignedIn( t *testing.T ) {
	base , calls := signInApp( t , `{"ok":true}` , answer( 200 , `{"ok":true}` ) )
	if err := RenameSignedIn( context.Background() , base , "key" , 2 , "Old" , "New" ); err != nil { t.Fatal( err ) }
	if got := strings.Join( *calls , " " ); got != "/api/me /api/account/rename /api/logout" { t.Fatalf( "calls %q" , got ) }
}

func TestRenameSignedInSignsOutWhenTheRenameIsRefused( t *testing.T ) {
	base , calls := signInApp( t , `{"ok":true}` , answer( 409 , `{"error":"it is called Other","code":"conflict"}` ) )
	if err := RenameSignedIn( context.Background() , base , "key" , 2 , "Old" , "New" ); CodeOf( err ) != CodeConflict { t.Fatalf( "err %v" , err ) }
	if got := strings.Join( *calls , " " ); strings.HasSuffix( got , "/api/logout" ) == false { t.Fatalf( "calls %q" , got ) }
}

func TestRenameSignedInStopsAtTwoFactor( t *testing.T ) {
	base , calls := signInApp( t , `{"two_factor":true,"challenge":"abc"}` , answer( 200 , `{"ok":true}` ) )
	err := RenameSignedIn( context.Background() , base , "key" , 2 , "Old" , "New" )
	if err == nil || strings.Contains( err.Error() , "two-factor" ) == false { t.Fatalf( "err %v" , err ) }
	if len( *calls ) != 0 { t.Fatalf( "calls %v" , *calls ) }
}
