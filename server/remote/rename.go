package remote

import (
	context "context"
	net_url "net/url"
	http "net/http"
	strings "strings"
	time "time"
)

// signOutTimeout is for ending the session a rename used, which happens even
// when the rename itself ran out of time.
const signOutTimeout = 5 * time.Second

func renameBody( was string , name string ) ( body map[string]any ) {
	body = map[string]any{ "display_name": name , "expect": was }
	return
}

// RenameUser renames an account there from was, with an admin key. The app
// refuses (409) when the account is not called was.
func RenameUser( ctx context.Context , base_url string , admin_key string , remote_user_id uint64 , was string , name string ) ( err error ) {
	err = call( ctx , base_url , admin_key , http.MethodPost , userPath( remote_user_id , "rename" ) , renameBody( was , name ) , nil )
	return
}

// RenameSelf renames the account a key belongs to.
func RenameSelf( ctx context.Context , base_url string , key string , was string , name string ) ( err error ) {
	err = call( ctx , base_url , key , http.MethodPost , "/api/account/rename" , renameBody( was , name ) , nil )
	return
}

// RenameSignedIn renames an account the portal's key may sign in but not
// change, which is an instance admin: only the owner acts on one, and anyone
// renames themselves. It makes the account a one-time login link, signs in
// with it, renames the account as itself, and signs out. A link the account
// had and never used stops working; its other sessions are untouched.
func RenameSignedIn( ctx context.Context , base_url string , admin_key string , remote_user_id uint64 , was string , name string ) ( err error ) {
	link , err := ReissueLogin( ctx , base_url , admin_key , remote_user_id )
	if err != nil { return }
	credential := strings.TrimPrefix( link.URL , base_url + "/login/" )
	if unescaped , escape_err := net_url.PathUnescape( credential ); escape_err == nil { credential = unescaped }
	signed := struct {
		TwoFactor bool `json:"two_factor"`
	}{}
	cookies , err := exchange( ctx , base_url , "" , nil , http.MethodPost , "/api/login" , map[string]any{ "credential": credential } , &signed )
	if err != nil { return }
	if signed.TwoFactor {
		err = &Error{ Message: "that account has two-factor sign-in on, so only its owner can sign in: change the name in the app" }
		return
	}
	if len( cookies ) == 0 {
		err = &Error{ Message: "the project signed the account in without a session" }
		return
	}
	me := struct {
		ID        uint64 `json:"id"`
		CSRFToken string `json:"csrf_token"`
	}{}
	defer func() {
		// Its own deadline, so a rename that timed out still signs out.
		end , cancel := context.WithTimeout( context.WithoutCancel( ctx ) , signOutTimeout )
		defer cancel()
		_ , _ = exchange( end , base_url , "" , cookies , http.MethodPost , "/api/logout" , map[string]any{ "csrf_token": me.CSRFToken } , nil )
	}()
	if _ , err = exchange( ctx , base_url , "" , cookies , http.MethodGet , "/api/me" , nil , &me ); err != nil { return }
	if me.ID != remote_user_id {
		err = &Error{ Message: "the project signed in a different account" }
		return
	}
	body := renameBody( was , name )
	body[ "csrf_token" ] = me.CSRFToken
	_ , err = exchange( ctx , base_url , "" , cookies , http.MethodPost , "/api/account/rename" , body , nil )
	return
}
