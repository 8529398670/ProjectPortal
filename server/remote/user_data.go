package remote

import (
	context "context"
	http "net/http"
	strconv "strconv"
)

// CapUserDataCopy: the app copies one account's data to another inside
// itself (POST /api/admin/users/{user_id}/copy-from). See
// plans/PROMPT-user-data-copy.md for the contract.
const CapUserDataCopy = "user_data_copy"

// Name clash modes for CopyUserData.
const (
	ClashSuffix = "suffix"
	ClashMerge  = "merge"
	ClashSkip   = "skip"
)

// DataPart is what one kind of record did in a copy.
type DataPart struct {
	Name    string   `json:"name"`
	Copied  int      `json:"copied"`
	Merged  int      `json:"merged"`
	Skipped int      `json:"skipped"`
	Clashes []string `json:"clashes"`
}

// DataNotCopied is a kind of record the app never copies, and why.
type DataNotCopied struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// DataCopy is the app's answer to a copy, or to its dry run.
type DataCopy struct {
	DryRun    bool            `json:"dry_run"`
	Parts     []DataPart      `json:"parts"`
	NotCopied []DataNotCopied `json:"not_copied"`
}

// CopyUserData copies what from_user_id has in the app to to_user_id (both
// account ids there), made with an admin key. on_name_clash is ClashSuffix,
// ClashMerge or ClashSkip.
func CopyUserData( ctx context.Context , base_url string , admin_key string , to_user_id uint64 , from_user_id uint64 , on_name_clash string , dry_run bool ) ( result *DataCopy , err error ) {
	body := map[string]any{ "from_user_id": from_user_id , "on_name_clash": on_name_clash , "dry_run": dry_run }
	path := "/api/admin/users/" + strconv.FormatUint( to_user_id , 10 ) + "/copy-from"
	reply := &DataCopy{}
	if err = call( ctx , base_url , admin_key , http.MethodPost , path , body , reply ); err != nil { return }
	if reply.Parts == nil { reply.Parts = []DataPart{} }
	if reply.NotCopied == nil { reply.NotCopied = []DataNotCopied{} }
	result = reply
	return
}
