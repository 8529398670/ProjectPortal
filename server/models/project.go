package models

import (
	errors "errors"
	net_url "net/url"
	slices "slices"
	sort "sort"
	strings "strings"
	time "time"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
)

// Project is one app in the portal's catalog: another go-webserver or
// python-webserver deployment, its address, and the admin API key the portal
// uses there to create accounts and mint login links. Only admins add them.
//
// AdminKey is sealed on its own (PurposeRemoteKeys), like a TOTP secret,
// because server.encrypt_at_rest can be off and a key cannot be hashed: the
// portal has to send it. No route ever hands it back.
type Project struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	BaseURL     string `json:"base_url"`
	Icon        string `json:"icon,omitempty"`
	Color       string `json:"color,omitempty"`
	AdminKey    string `json:"admin_key,omitempty"`
	// Where the project's code and its TodoBoard board live, for admins, and
	// a view-only TodoBoard share link people may follow. BoardShareURL is a
	// bearer link, sealed like AdminKey (PurposeRemoteKeys).
	GitHubURL     string `json:"github_url,omitempty"`
	BoardURL      string `json:"board_url,omitempty"`
	BoardShareURL string `json:"board_share_url,omitempty"`
	// Listed is whether people see it at all; BlockedUserIDs are the people
	// an admin kept it from. It is open to everyone else while it is listed,
	// so a new project needs no per-person setup.
	Listed         bool     `json:"listed"`
	BlockedUserIDs []uint64 `json:"blocked_user_ids,omitempty"`
	Position        int      `json:"position"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	// What the last check found (the project-health job, or Check now).
	Health    string     `json:"health,omitempty"`     // up, down
	KeyStatus string     `json:"key_status,omitempty"` // ok, invalid, not_admin, missing
	CheckNote string     `json:"check_note,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	// IconHash names the favicon the project serves, stored in
	// BucketProjectIcons (empty: none found, so its chosen icon shows), and
	// IconCheckedAt is when the portal last looked for one.
	IconHash      string     `json:"icon_hash,omitempty"`
	IconCheckedAt *time.Time `json:"icon_checked_at,omitempty"`
	// What the app said it supports, from /api/me with the admin key at the
	// last check that got that far (portal contract v2: 0 and none before it).
	Version      string   `json:"version,omitempty"`
	Contract     int      `json:"contract,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	// Who the admin key is there and what it may do (contract v3), from the
	// same check; zero on an older app. KeyRotatedAt is when the portal last
	// stored or rotated that key, for the key-rotation job.
	KeyFacts     KeyFacts   `json:"key_facts,omitzero"`
	KeyRotatedAt *time.Time `json:"key_rotated_at,omitempty"`
	// MovedFrom is the entry this one was moved from, in another group
	// (group_move.go); nil for one made here.
	MovedFrom *MovedFrom `json:"moved_from,omitempty"`
	SoftDelete
}

// KeyFacts is what /api/me says about the portal's admin key on an app.
// Grants is whether the app reported the key's grants (key_grants); the
// May* and ExpiresAt fields mean nothing without it.
type KeyFacts struct {
	AccountID   uint64     `json:"account_id,omitempty"`
	Owner       bool       `json:"owner,omitempty"`
	Kind        string     `json:"kind,omitempty"`
	Grants      bool       `json:"grants,omitempty"`
	KeyID       string     `json:"key_id,omitempty"`
	KeyName     string     `json:"key_name,omitempty"`
	MayMintKeys bool       `json:"may_mint_keys,omitempty"`
	MaySignIn   bool       `json:"may_sign_in,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	Skill       string     `json:"skill,omitempty"`
	SkillCommit string     `json:"skill_commit,omitempty"`
	// Contract v4: the app instance the key belongs to (Scope is its id),
	// with its name when the app says it, and whether the key is a two-part
	// one from before instances, which stops working once the app's owner
	// turns legacy credentials off.
	Scope        string `json:"scope,omitempty"`
	InstanceName string `json:"instance_name,omitempty"`
	LegacyKey    bool   `json:"legacy_key,omitempty"`
}

const (
	HealthUp   = "up"
	HealthDown = "down"

	KeyOK       = "ok"
	KeyInvalid  = "invalid"
	KeyNotAdmin = "not_admin"
	KeyMissing  = "missing"
)

var (
	ErrBadBaseURL    = errors.New( "the address must be http:// or https:// with a host, and nothing after the host but a path" )
	ErrBadProjectName = errors.New( "name must be 1-80 characters" )
	ErrBadLinkURL     = errors.New( "links must be http:// or https:// with a host, and no query, fragment or password" )
)

// NormalizeBaseURL is the address the portal calls and sends people to:
// scheme and host, an optional path, never a query, a fragment or a password.
func NormalizeBaseURL( raw string ) ( result string , err error ) {
	parsed , parse_err := net_url.Parse( strings.TrimSpace( raw ) )
	if parse_err != nil || ( parsed.Scheme != "http" && parsed.Scheme != "https" ) || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		err = ErrBadBaseURL
		return
	}
	result = parsed.Scheme + "://" + strings.ToLower( parsed.Host ) + strings.TrimRight( parsed.Path , "/" )
	return
}

// NormalizeLinkURL checks a link an admin keeps on a project (GitHub, a
// board, a share link). Empty is fine. The path keeps its case: a share
// link's secret is in it.
func NormalizeLinkURL( raw string ) ( result string , err error ) {
	trimmed := strings.TrimSpace( raw )
	if trimmed == "" { return }
	parsed , parse_err := net_url.Parse( trimmed )
	if parse_err != nil || ( parsed.Scheme != "http" && parsed.Scheme != "https" ) || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		err = ErrBadLinkURL
		return
	}
	result = parsed.Scheme + "://" + strings.ToLower( parsed.Host ) + parsed.EscapedPath()
	return
}

func validProjectName( name string ) ( result bool ) {
	trimmed := strings.TrimSpace( name )
	result = len( trimmed ) >= 1 && len( trimmed ) <= 80
	return
}

// SealRemoteKey and OpenRemoteKey seal an API key of another project for
// storing, and open it again to send.
func SealRemoteKey( secret_key string , plain string ) ( sealed string , err error ) {
	if plain == "" { return }
	sealed , err = encryption.ChaChaEncryptString( encryption.SubKey( secret_key , encryption.PurposeRemoteKeys ) , plain )
	return
}

func OpenRemoteKey( secret_key string , sealed string ) ( plain string , err error ) {
	if sealed == "" { return }
	plain , err = encryption.ChaChaDecryptBase64String( encryption.SubKey( secret_key , encryption.PurposeRemoteKeys ) , sealed )
	return
}

// ProjectFields is what an admin sets on a project, for create and edit.
type ProjectFields struct {
	Name        string
	Description string
	BaseURL     string
	Icon        string
	Color       string
	Listed      bool
	GitHubURL   string
	BoardURL    string
	// BoardShareURL is plain here; the caller seals it into SealedShare
	// after check() has normalized it.
	BoardShareURL string
	SealedShare   string
}

func ( fields *ProjectFields ) check() ( err error ) {
	if validProjectName( fields.Name ) == false {
		err = ErrBadProjectName
		return
	}
	fields.Name = strings.TrimSpace( fields.Name )
	fields.Description = strings.TrimSpace( fields.Description )
	if fields.BaseURL , err = NormalizeBaseURL( fields.BaseURL ); err != nil { return }
	if fields.GitHubURL , err = NormalizeLinkURL( fields.GitHubURL ); err != nil { return }
	if fields.BoardURL , err = NormalizeLinkURL( fields.BoardURL ); err != nil { return }
	fields.BoardShareURL , err = NormalizeLinkURL( fields.BoardShareURL )
	return
}

// Check validates and normalizes the fields, for a caller that has to seal
// the share link before saving.
func ( fields *ProjectFields ) Check() ( err error ) {
	err = fields.check()
	return
}

func CreateProject( store *db.Store , fields ProjectFields , sealed_key string ) ( project *Project , err error ) {
	if err = fields.check(); err != nil { return }
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		next_id , tx_err := tx.NextSequence( db.BucketProjects )
		if tx_err != nil { return }
		now := time.Now().UTC()
		project = &Project{
			ID: next_id , Name: fields.Name , Description: fields.Description , BaseURL: fields.BaseURL ,
			Icon: fields.Icon , Color: fields.Color , Listed: fields.Listed , AdminKey: sealed_key ,
			GitHubURL: fields.GitHubURL , BoardURL: fields.BoardURL , BoardShareURL: fields.SealedShare ,
			Position: int( next_id ) , CreatedAt: now , UpdatedAt: now ,
		}
		if sealed_key == "" { project.KeyStatus = KeyMissing }
		tx_err = tx.Put( db.BucketProjects , encryption.Uint64ToBytes( project.ID ) , project )
		return
	} )
	if err != nil { project = nil }
	return
}

// GetProject is a project that is not deleted.
func GetProject( store *db.Store , project_id uint64 ) ( project *Project , err error ) {
	project = &Project{}
	if err = store.Get( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , project ); err != nil {
		project = nil
		return
	}
	if project.Deleted() {
		project = nil
		err = db.ErrNotFound
	}
	return
}

// ListProjects is every project not deleted, in catalog order.
func ListProjects( store *db.Store ) ( projects []*Project , err error ) {
	projects = []*Project{}
	err = store.ForEach( db.BucketProjects , func() any { return &Project{} } , func( key []byte , item any ) bool {
		project := item.( *Project )
		if project.Deleted() == false { projects = append( projects , project ) }
		return true
	} )
	sort.SliceStable( projects , func( i , j int ) bool {
		if projects[ i ].Position != projects[ j ].Position { return projects[ i ].Position < projects[ j ].Position }
		return projects[ i ].ID < projects[ j ].ID
	} )
	return
}

// updateProject changes a live project. A deleted one is not found.
func updateProject( store *db.Store , project_id uint64 , mutate func( project *Project ) error ) ( project *Project , err error ) {
	err = store.UpdateValue( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , func() any { return &Project{} } , func( item any ) ( mutate_err error ) {
		project = item.( *Project )
		if project.Deleted() {
			mutate_err = db.ErrNotFound
			return
		}
		if mutate_err = mutate( project ); mutate_err != nil { return }
		project.UpdatedAt = time.Now().UTC()
		return
	} )
	if err != nil { project = nil }
	return
}

// EditProject changes what an admin set. A new address is another app, so
// every key stored for the old one is dropped with it, the admin key and each
// member's own: otherwise the next call would send them to whatever the new
// address is. moved says that happened.
func EditProject( store *db.Store , project_id uint64 , fields ProjectFields ) ( project *Project , moved bool , err error ) {
	if err = fields.check(); err != nil { return }
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		project = &Project{}
		if tx_err = tx.Get( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , project ); tx_err != nil { return }
		if project.Deleted() {
			tx_err = db.ErrNotFound
			return
		}
		if project.BaseURL != fields.BaseURL {
			moved = true
			project.AdminKey , project.KeyStatus , project.Health , project.CheckNote , project.CheckedAt = "" , KeyMissing , "" , "" , nil
			project.KeyFacts , project.KeyRotatedAt = KeyFacts{} , nil
			// The next check looks for the new address's favicon.
			project.IconHash , project.IconCheckedAt = "" , nil
			if tx_err = clearPersonalKeysTx( tx , func( membership *Membership ) bool { return membership.ProjectID == project_id } ); tx_err != nil { return }
		}
		project.Name , project.Description , project.BaseURL = fields.Name , fields.Description , fields.BaseURL
		project.Icon , project.Color , project.Listed = fields.Icon , fields.Color , fields.Listed
		project.GitHubURL , project.BoardURL , project.BoardShareURL = fields.GitHubURL , fields.BoardURL , fields.SealedShare
		project.UpdatedAt = time.Now().UTC()
		tx_err = tx.Put( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , project )
		return
	} )
	if err != nil { project , moved = nil , false }
	return
}

// SetProjectKey stores a new admin key, already checked against the project,
// with the role the project reported for it.
func SetProjectKey( store *db.Store , project_id uint64 , sealed_key string ) ( project *Project , err error ) {
	project , err = updateProject( store , project_id , func( project *Project ) ( mutate_err error ) {
		now := time.Now().UTC()
		project.AdminKey = sealed_key
		project.KeyStatus , project.CheckNote = KeyOK , ""
		project.KeyFacts , project.KeyRotatedAt = KeyFacts{} , &now
		if sealed_key == "" { project.KeyStatus , project.KeyRotatedAt = KeyMissing , nil }
		return
	} )
	return
}

// SetProjectGitHub stores where the project's code lives; empty clears it.
func SetProjectGitHub( store *db.Store , project_id uint64 , raw string ) ( project *Project , err error ) {
	link , err := NormalizeLinkURL( raw )
	if err != nil { return }
	project , err = updateProject( store , project_id , func( project *Project ) ( mutate_err error ) {
		project.GitHubURL = link
		project.UpdatedAt = time.Now().UTC()
		return
	} )
	return
}

// ErrKeyChanged is a rotated key arriving for a project whose key was
// replaced while it rotated.
var ErrKeyChanged = errors.New( "the project's key was changed meanwhile" )

// RecordRotatedKey stores a rotated key in place of old_sealed, the key it
// was rotated from, and notes when. ErrKeyChanged when the project no longer
// holds old_sealed.
func RecordRotatedKey( store *db.Store , project_id uint64 , old_sealed string , new_sealed string ) ( project *Project , err error ) {
	project , err = updateProject( store , project_id , func( project *Project ) ( mutate_err error ) {
		if project.AdminKey != old_sealed || old_sealed == "" { return ErrKeyChanged }
		now := time.Now().UTC()
		project.AdminKey , project.KeyRotatedAt = new_sealed , &now
		return
	} )
	return
}

// SetUserAllowed keeps one project from one person (allowed false), or
// opens it to them again (allowed true).
func SetUserAllowed( store *db.Store , project_id uint64 , user_id uint64 , allowed bool ) ( project *Project , err error ) {
	project , err = updateProject( store , project_id , func( project *Project ) ( mutate_err error ) {
		project.BlockedUserIDs = slices.DeleteFunc( project.BlockedUserIDs , func( id uint64 ) bool { return id == user_id } )
		if allowed == false { project.BlockedUserIDs = append( project.BlockedUserIDs , user_id ) }
		slices.Sort( project.BlockedUserIDs )
		if len( project.BlockedUserIDs ) == 0 { project.BlockedUserIDs = nil }
		return
	} )
	return
}

// RecordCheck is what a check found.
func RecordCheck( store *db.Store , project_id uint64 , health string , key_status string , note string ) ( project *Project , err error ) {
	err = store.UpdateValue( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , func() any { return &Project{} } , func( item any ) ( mutate_err error ) {
		project = item.( *Project )
		now := time.Now().UTC()
		project.Health , project.KeyStatus , project.CheckNote , project.CheckedAt = health , key_status , note , &now
		return
	} )
	if err != nil { project = nil }
	return
}

// RecordContract keeps what an app said it is and supports.
func RecordContract( store *db.Store , project_id uint64 , version string , contract int , capabilities []string , facts KeyFacts ) ( err error ) {
	err = store.UpdateValue( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , func() any { return &Project{} } , func( item any ) ( mutate_err error ) {
		project := item.( *Project )
		project.Version , project.Contract , project.Capabilities = version , contract , slices.Clone( capabilities )
		project.KeyFacts = facts
		return
	} )
	return
}

// OrderProjects puts the catalog in the order given; ids left out keep
// their place after the ones named.
func OrderProjects( store *db.Store , ids []uint64 ) ( err error ) {
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		for position , project_id := range ids {
			project := &Project{}
			if get_err := tx.Get( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , project ); get_err != nil { continue }
			project.Position = position - len( ids )
			if tx_err = tx.Put( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , project ); tx_err != nil { return }
		}
		return
	} )
	return
}

func DeleteProject( store *db.Store , project_id uint64 , actor_id uint64 ) ( err error ) {
	err = store.UpdateValue( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , func() any { return &Project{} } , func( item any ) ( mutate_err error ) {
		project := item.( *Project )
		if project.markDeleted( actor_id ) == false { mutate_err = db.ErrNotFound }
		return
	} )
	return
}

func RestoreProject( store *db.Store , project_id uint64 , actor_id uint64 ) ( err error ) {
	owner_id , err := OwnerID( store )
	if err != nil { return }
	err = store.UpdateValue( db.BucketProjects , encryption.Uint64ToBytes( project_id ) , func() any { return &Project{} } , func( item any ) ( mutate_err error ) {
		mutate_err = item.( *Project ).unmarkDeleted( actor_id , true , owner_id )
		return
	} )
	if errors.Is( err , db.ErrNotFound ) { err = ErrRestoreGone }
	return
}

// PurgeDeletedProjects removes projects past their undo window, with every
// membership of theirs.
func PurgeDeletedProjects( store *db.Store ) ( removed int , err error ) {
	gone := []uint64{}
	err = store.Write( func( tx *db.Tx ) ( tx_err error ) {
		removed , tx_err = tx.DeleteWhere( db.BucketProjects , func() any { return &Project{} } , func( key []byte , item any ) bool {
			project := item.( *Project )
			if project.deletedLongAgo() == false { return false }
			gone = append( gone , project.ID )
			return true
		} )
		if tx_err != nil || len( gone ) == 0 { return }
		_ , tx_err = tx.DeleteWhere( db.BucketMemberships , func() any { return &Membership{} } , func( key []byte , item any ) bool {
			return slices.Contains( gone , item.( *Membership ).ProjectID )
		} )
		return
	} )
	return
}

// Allows is whether this person may use the project: everyone may, unless
// an admin kept it from them.
func ( project *Project ) Allows( user_id uint64 ) ( result bool ) {
	result = slices.Contains( project.BlockedUserIDs , user_id ) == false
	return
}

// CanSee is the one access rule: a project is open to someone when it is
// listed and no admin kept it from them (it is open to everyone by default). is_admin is the caller's effective role (an
// admin's user-scoped key is a user here): admins see every live project, so
// they can manage and test it.
func CanSee( user_id uint64 , is_admin bool , project *Project ) ( result bool ) {
	if project == nil || project.Deleted() { return }
	if is_admin {
		result = true
		return
	}
	result = project.Listed && project.Allows( user_id )
	return
}
