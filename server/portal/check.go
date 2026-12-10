// Package portal is what the portal does with a project beyond storing it:
// checking it is up and its key still works. The routes' Check now and the
// project-health job share it, so both record the same findings.
package portal

import (
	context "context"
	strconv "strconv"
	strings "strings"
	errors "errors"
	sync "sync"
	time "time"

	db "projectportal/server/db"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
)

const checkTimeout = 15 * time.Second

// iconsFetched holds the projects whose icon this run of the portal has
// fetched. The first check after a start fetches it whatever IconDue says,
// so a portal deploy that changes how icons are found shows the result at
// once rather than up to IconRefresh later.
var iconsFetched sync.Map

// Check asks the project whether it is up and whether its admin key still
// works at admin, and records the answer on the project.
func Check( store *db.Store , secret_key string , project *models.Project ) ( checked *models.Project , err error ) {
	ctx , cancel := context.WithTimeout( context.Background() , checkTimeout )
	defer cancel()
	health , key_status , note := models.HealthUp , models.KeyMissing , ""
	// redeployed is a project whose version changed since the last check: a
	// new build may serve a new icon, so it is fetched again now rather than
	// when IconRefresh runs out.
	redeployed := false
	if health_err := remote.Health( ctx , project.BaseURL ); health_err != nil {
		health , note = models.HealthDown , health_err.Error()
	}
	if project.AdminKey != "" && health == models.HealthUp {
		key , open_err := models.OpenRemoteKey( secret_key , project.AdminKey )
		if open_err != nil { return nil , open_err }
		me , key_err := remote.CheckKey( ctx , project.BaseURL , key )
		var remote_err *remote.Error
		switch {
		case key_err == nil && me.InControl():
			key_status , note = models.KeyNotAdmin , ControlKeyNote
		case key_err == nil && me.Role == models.RoleAdmin:
			key_status = models.KeyOK
			redeployed = project.Version != "" && me.Version != project.Version
			facts := FactsOf( me )
			facts.LegacyKey = me.Contract >= 4 && IsLegacyKey( key )
			if err = models.RecordContract( store , project.ID , me.Version , me.Contract , me.Capabilities , facts ); err != nil { return }
		case key_err == nil:
			key_status , note = models.KeyNotAdmin , "the key works, but only at role "+me.Role
		case errors.As( key_err , &remote_err ) && remote_err.Unauthorized():
			key_status , note = models.KeyInvalid , key_err.Error()
		default:
			// Up but not answering for keys: say what it said, keep what was known.
			key_status , note = project.KeyStatus , key_err.Error()
		}
	} else if project.AdminKey != "" {
		key_status = project.KeyStatus
	}
	checked , err = models.RecordCheck( store , project.ID , health , key_status , note )
	icon_key := store.Scope() + ":" + strconv.FormatUint( project.ID , 10 )
	_ , fetched := iconsFetched.Load( icon_key )
	if err == nil && health == models.HealthUp && ( redeployed || fetched == false || checked.IconDue( time.Now() ) ) {
		iconsFetched.Store( icon_key , true )
		RefreshIcon( store , checked )
	}
	return
}

// iconTimeout bounds looking for one project's favicon.
const iconTimeout = 20 * time.Second

// RefreshIcon looks for the favicon the project serves and keeps it, or
// forgets the one it had when it serves none now. Not reaching the project
// keeps what it had. It changes project in place to match what it recorded.
func RefreshIcon( store *db.Store , project *models.Project ) {
	ctx , cancel := context.WithTimeout( context.Background() , iconTimeout )
	defer cancel()
	data , content_type , err := remote.Favicon( ctx , project.BaseURL )
	if err != nil && errors.Is( err , remote.ErrNoIcon ) == false { return }
	if models.RecordIcon( store , project.ID , content_type , data ) != nil { return }
	if fresh , get_err := models.GetProject( store , project.ID ); get_err == nil {
		project.IconHash , project.IconCheckedAt = fresh.IconHash , fresh.IconCheckedAt
	}
}

// FactsOf is what me says about the key that asked.
func FactsOf( me *remote.Me ) ( facts models.KeyFacts ) {
	facts = models.KeyFacts{
		AccountID: me.ID , Owner: me.Owner || me.IsOwner , Kind: me.Kind ,
		Skill: me.Skill , SkillCommit: me.SkillCommit , Scope: me.Scope ,
	}
	if me.Instance != nil { facts.InstanceName = me.Instance.Name }
	if me.Key != nil {
		facts.Grants , facts.KeyID , facts.KeyName = true , me.Key.ID , me.Key.Name
		facts.MayMintKeys , facts.MaySignIn , facts.ExpiresAt = me.Key.MayMintKeys , me.Key.MaySignIn , me.Key.ExpiresAt
	}
	return
}

// Key warnings, as the Catalog row lists them.
const (
	WarnOwnerKey    = "owner_key"    // works, but it is the owner's own key: Connect instead
	WarnNotService  = "not_service"  // a person's admin key, not the portal's service account
	WarnCannotMint  = "cannot_mint"  // the app makes keys, but this key may not
	WarnExpiresSoon = "expires_soon" // under ExpiryWarning left
	WarnExpired     = "expired"
	WarnLegacyKey   = "legacy_key"   // a two-part key from before the app moved to instances
)

// ControlKeyNote is why a control key is no good on a group's project: it
// acts on no instance (INST-33), so it belongs under Control, Apps.
const ControlKeyNote = "this is the app's control key: it can only list and create instances, so add it under Control, Apps, and give this group the app's instance key"

// IsLegacyKey is a two-part key (<id>.<secret>) from before the app moved
// to instances; every key made since has three parts (<scope>.<id>.<secret>).
func IsLegacyKey( key string ) ( result bool ) {
	result = strings.Count( strings.TrimSpace( key ) , "." ) == 1
	return
}

// ExpiryWarning is how long before a key's expiry the portal starts saying so.
const ExpiryWarning = 30 * 24 * time.Hour

// KeyWarnings is what is wrong, or about to be, with a project's working
// admin key, from its last check. None before contract v3.
func KeyWarnings( project *models.Project , now time.Time ) ( warnings []string ) {
	warnings = []string{}
	facts := project.KeyFacts
	if project.AdminKey == "" || project.KeyStatus != models.KeyOK || project.Contract < 3 { return }
	if facts.Owner { warnings = append( warnings , WarnOwnerKey ) }
	if facts.Owner == false && facts.Kind != "" && facts.Kind != remote.KindService && remote.Has( project.Capabilities , remote.CapServiceAccounts ) {
		warnings = append( warnings , WarnNotService )
	}
	if facts.Grants && facts.MayMintKeys == false && remote.Has( project.Capabilities , remote.CapKeyMinting ) {
		warnings = append( warnings , WarnCannotMint )
	}
	if facts.LegacyKey { warnings = append( warnings , WarnLegacyKey ) }
	if facts.Grants && facts.ExpiresAt != nil {
		switch left := facts.ExpiresAt.Sub( now ); {
		case left <= 0:
			warnings = append( warnings , WarnExpired )
		case left < ExpiryWarning:
			warnings = append( warnings , WarnExpiresSoon )
		}
	}
	return
}

// CheckAll checks every project, one at a time, and answers how many are up.
func CheckAll( store *db.Store , secret_key string ) ( up int , total int , err error ) {
	projects , err := models.ListProjects( store )
	if err != nil { return }
	for _ , project := range projects {
		checked , check_err := Check( store , secret_key , project )
		if check_err != nil {
			err = errors.Join( err , check_err )
			continue
		}
		total++
		if checked.Health == models.HealthUp { up++ }
	}
	return
}
