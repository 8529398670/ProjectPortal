package remote

import (
	context "context"
	json "encoding/json"
	io "io"
	http "net/http"
	strconv "strconv"
	strings "strings"
	time "time"
)

// Moving one account to another instance (webserver-spec AUTH-79 to AUTH-89
// and INST-42 to INST-46). Inside one container the app does it itself
// (MoveAccount, with the control key); across two containers the portal
// relays the bundle from one export into one import (RelayAccount) and then
// deletes the source as moved.
const (
	CapAccountTransfer = "account_transfer"
	CapAccountMove     = "account_move"
)

// TransferPart is what one kind of record did in an import or a move.
type TransferPart struct {
	Name     string   `json:"name"`
	Imported int      `json:"imported"`
	Merged   int      `json:"merged"`
	Skipped  int      `json:"skipped"`
	Clashes  []string `json:"clashes"`
}

// NotTransferred is a kind of record that stayed behind, and why.
type NotTransferred struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Moved is the app's answer to a move (INST-46) or, for a relay, the
// import's answer (AUTH-86) with the receiving account filled in here.
type Moved struct {
	DryRun         bool             `json:"dry_run"`
	UserID         uint64           `json:"user_id"`
	Created        bool             `json:"created"`
	SourceDeleted  bool             `json:"source_deleted"`
	Parts          []TransferPart   `json:"parts"`
	NotTransferred []NotTransferred `json:"not_transferred"`
}

func ( moved *Moved ) fill() {
	if moved.Parts == nil { moved.Parts = []TransferPart{} }
	if moved.NotTransferred == nil { moved.NotTransferred = []NotTransferred{} }
}

// IIDOf is the instance an instance-scoped credential belongs to: the
// first of its three dot-separated parts (contract v4), or "" for a key
// without one.
func IIDOf( credential string ) ( iid string ) {
	parts := strings.Split( credential , "." )
	if len( parts ) == 3 { iid = parts[ 0 ] }
	return
}

// MoveAccount moves remote_user_id of instance from_iid into instance
// to_iid of the same app container, with the app's control key (INST-42).
// into_user_id 0 makes a new account there.
func MoveAccount( ctx context.Context , base_url string , control_key string , from_iid string , remote_user_id uint64 , to_iid string , into_user_id uint64 , on_name_clash string , dry_run bool ) ( moved *Moved , err error ) {
	body := map[string]any{ "to_iid": to_iid , "on_name_clash": on_name_clash , "dry_run": dry_run }
	if into_user_id != 0 { body[ "into_user_id" ] = into_user_id }
	path := "/api/owner/instances/" + from_iid + "/users/" + strconv.FormatUint( remote_user_id , 10 ) + "/move"
	reply := &Moved{}
	if err = call( ctx , base_url , control_key , http.MethodPost , path , body , reply ); err != nil { return }
	reply.fill()
	moved = reply
	return
}

// transferClient carries a bundle, which may be large and slow: no overall
// deadline beyond the caller's context, and still no redirects.
var transferClient = &http.Client{
	CheckRedirect: func( *http.Request , []*http.Request ) error { return http.ErrUseLastResponse },
}

// RelayAccount streams from_user_id's export from one app into
// to_user_id's import in another (AUTH-79), never holding the bundle: the
// export's body is the import's body. It does not delete the source.
func RelayAccount( ctx context.Context , from_url string , from_key string , from_user_id uint64 , to_url string , to_key string , to_user_id uint64 , on_name_clash string , dry_run bool ) ( moved *Moved , err error ) {
	export , err := http.NewRequestWithContext( ctx , http.MethodPost , from_url + userPath( from_user_id , "export" ) , strings.NewReader( "{}" ) )
	if err != nil { return nil , &Error{ Message: "the project's address is not usable" } }
	export.Header.Set( "Authorization" , "Bearer " + from_key )
	export.Header.Set( "Content-Type" , "application/json" )
	exported , err := transferClient.Do( export )
	if err != nil { return nil , &Error{ Message: "could not reach the project: " + reachFailure( err ) } }
	defer exported.Body.Close()
	if exported.StatusCode != http.StatusOK {
		raw , _ := io.ReadAll( io.LimitReader( exported.Body , maxReplyBytes ) )
		return nil , refusal( exported.StatusCode , raw )
	}
	query := "?on_name_clash=" + on_name_clash + "&dry_run=" + strconv.FormatBool( dry_run )
	upload , err := http.NewRequestWithContext( ctx , http.MethodPost , to_url + userPath( to_user_id , "import" ) + query , exported.Body )
	if err != nil { return nil , &Error{ Message: "the project's address is not usable" } }
	upload.Header.Set( "Authorization" , "Bearer " + to_key )
	upload.Header.Set( "Content-Type" , "application/x-transfer+gzip" )
	upload.Header.Set( "Accept" , "application/json" )
	imported , err := transferClient.Do( upload )
	if err != nil { return nil , &Error{ Message: "could not reach the project: " + reachFailure( err ) } }
	defer imported.Body.Close()
	raw , err := io.ReadAll( io.LimitReader( imported.Body , maxReplyBytes ) )
	if err != nil { return nil , &Error{ Status: imported.StatusCode , Message: "the project's reply was cut off" } }
	if imported.StatusCode != http.StatusOK { return nil , refusal( imported.StatusCode , raw ) }
	reply := &Moved{}
	if json.Unmarshal( raw , reply ) != nil {
		return nil , &Error{ Status: imported.StatusCode , Message: "the project answered something that is not its API (is the address right?)" }
	}
	reply.UserID = to_user_id
	reply.fill()
	moved = reply
	return
}

// DeleteMovedUser deletes an account that a relay moved away (AUTH-89):
// the app removes what the move carried and hands on what it shared.
func DeleteMovedUser( ctx context.Context , base_url string , admin_key string , remote_user_id uint64 ) ( err error ) {
	err = call( ctx , base_url , admin_key , http.MethodPost , userPath( remote_user_id , "delete" ) , map[string]any{ "moved": true } , nil )
	return
}

// TransferTimeout bounds one move or relay: long enough for a large
// account's files.
const TransferTimeout = 30 * time.Minute
