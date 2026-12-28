package portal

import (
	context "context"
	errors "errors"
	sort "sort"
	strings "strings"
	sync "sync"

	db "projectportal/server/db"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
)

// Someone's account here and their accounts in the apps are separate records,
// each with its own name. Renaming the one here renames the others, but only
// those still called what this one was: a different name in an app was chosen
// there, and stays.

// renamesAtOnce is how many apps a rename talks to at a time.
const renamesAtOnce = 8

// AccountRename is one account in an app, and what a rename did to it.
type AccountRename struct {
	ProjectID    uint64 `json:"project_id"`
	App          string `json:"app"`
	RemoteUserID uint64 `json:"remote_user_id"`
	Was          string `json:"was" jsonschema_description:"Its name in the app before."`
	Renamed      bool   `json:"renamed"`
	Skipped      string `json:"skipped,omitempty" jsonschema_description:"Why it was left alone."`
	Error        string `json:"error,omitempty" jsonschema_description:"Why it could not be renamed."`
}

func ( AccountRename ) APIName() ( name string ) { name = "AccountRename"; return }

type renameTarget struct {
	project      *models.Project
	personal_key string // sealed; "" when the portal's key acts
}

// RenameAccounts renames user_id's accounts in the apps from was to name:
// the ones its memberships sign in to, and the ones linked to the same
// person. The person's own name, the label the portal shows beside those
// accounts, follows by the same rule. With dry set it only reports the
// accounts. One app failing does not stop the others.
func RenameAccounts( ctx context.Context , store *db.Store , secret_key string , user_id uint64 , was string , name string , dry bool ) ( rows []AccountRename , err error ) {
	rows = []AccountRename{}
	was , name = strings.TrimSpace( was ) , strings.TrimSpace( name )
	if was == "" || name == "" || was == name { return }
	projects , err := models.ListProjects( store )
	if err != nil { return }
	by_id := map[uint64]*models.Project{}
	for _ , project := range projects { by_id[ project.ID ] = project }

	targets := map[models.Account]renameTarget{}
	memberships , err := models.MembershipsOf( store , user_id )
	if err != nil { return }
	for _ , membership := range memberships {
		project := by_id[ membership.ProjectID ]
		if project == nil || membership.Active() == false || membership.RemoteUserID == 0 { continue }
		targets[ models.Account{ ProjectID: project.ID , RemoteUserID: membership.RemoteUserID } ] = renameTarget{ project: project , personal_key: membership.PersonalKey }
	}
	book , err := models.ReadPeople( store )
	if err != nil { return }
	here := models.Account{ ProjectID: models.PortalProject , RemoteUserID: user_id }
	if link := book.Links[ here.Key() ]; link != nil {
		for _ , account := range book.AccountsOf( link.PersonID ) {
			project := by_id[ account.ProjectID ]
			if _ , known := targets[ account ]; known || project == nil { continue }
			targets[ account ] = renameTarget{ project: project }
		}
		if dry == false { _ , err = models.RenamePersonFrom( store , link.PersonID , was , name ) }
	}
	for account , target := range targets {
		rows = append( rows , AccountRename{ ProjectID: account.ProjectID , App: target.project.Name , RemoteUserID: account.RemoteUserID } )
	}
	sort.Slice( rows , func( a , b int ) bool {
		if rows[ a ].App != rows[ b ].App { return strings.ToLower( rows[ a ].App ) < strings.ToLower( rows[ b ].App ) }
		return rows[ a ].RemoteUserID < rows[ b ].RemoteUserID
	} )

	wait , slots := sync.WaitGroup{} , make( chan struct{} , renamesAtOnce )
	for index := range rows {
		row := &rows[ index ]
		target := targets[ models.Account{ ProjectID: row.ProjectID , RemoteUserID: row.RemoteUserID } ]
		wait.Add( 1 )
		go func() {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if rename_err := renameAccount( ctx , secret_key , target , row , was , name , dry ); rename_err != nil { row.Error = rename_err.Error() }
		}()
	}
	wait.Wait()

	// What the portal remembers of each, so it reads right before the next sync.
	for _ , row := range rows {
		if row.Renamed == false { continue }
		account := models.Account{ ProjectID: row.ProjectID , RemoteUserID: row.RemoteUserID }
		err = errors.Join( err , models.PatchSnapshot( store , account , func( snapshot *models.AccountSnapshot ) { snapshot.DisplayName = name } ) )
		if sealed := targets[ account ].personal_key; sealed != "" {
			err = errors.Join( err , models.SetKeyAccountName( store , user_id , row.ProjectID , sealed , name ) )
		} else {
			err = errors.Join( err , models.SyncRemoteNames( store , row.ProjectID , map[uint64]string{ row.RemoteUserID: name } ) )
		}
	}
	return
}

func renameAccount( ctx context.Context , secret_key string , target renameTarget , row *AccountRename , was string , name string , dry bool ) ( err error ) {
	base_url := target.project.BaseURL
	if target.personal_key != "" {
		key , open_err := models.OpenRemoteKey( secret_key , target.personal_key )
		if open_err != nil { return errors.New( "the person's own key for this app cannot be read" ) }
		me , ask_err := remote.CheckKey( ctx , base_url , key )
		if ask_err != nil { return ask_err }
		row.Was = me.DisplayName
		if me.ID != row.RemoteUserID {
			row.Skipped = "the person's own key is for another account there"
			return
		}
		if leaveName( row , was , name ) || dry { return }
		if err = remote.RenameSelf( ctx , base_url , key , was , name ); err == nil { row.Renamed = true }
		return
	}

	if target.project.AdminKey == "" || target.project.KeyStatus != models.KeyOK { return errors.New( "no working admin key" ) }
	key , err := models.OpenRemoteKey( secret_key , target.project.AdminKey )
	if err != nil { return }
	user , err := RemoteUser( ctx , base_url , key , row.RemoteUserID )
	if err != nil { return }
	switch {
	case user == nil:
		row.Skipped = "the app has no such account"
		return
	case user.Owner || user.Kind == remote.KindOwner:
		row.Skipped = "the app's owner account keeps its name"
		return
	case user.Kind == remote.KindService:
		row.Skipped = "a service account keeps its name"
		return
	}
	row.Was = user.DisplayName
	if leaveName( row , was , name ) || dry { return }
	if user.Role == models.RoleInstanceAdmin {
		err = remote.RenameSignedIn( ctx , base_url , key , user.ID , was , name )
	} else {
		err = remote.RenameUser( ctx , base_url , key , user.ID , was , name )
	}
	if err == nil { row.Renamed = true }
	return
}

// leaveName is whether the account needs no rename: it has the new name
// already, or one that was chosen in the app.
func leaveName( row *AccountRename , was string , name string ) ( leave bool ) {
	leave = row.Was != was
	if leave && row.Was != name { row.Skipped = "it has a name of its own there" }
	return
}

// RemoteUser is one account as the app lists it now, or nil when it is not
// there. A list too long to read to the end is an error, not a nil.
func RemoteUser( ctx context.Context , base_url string , key string , remote_user_id uint64 ) ( found *remote.User , err error ) {
	offset := 0
	for page := 0 ; page < maxUserPages ; page++ {
		users , next , _ , list_err := remote.ListUsers( ctx , base_url , key , "" , offset )
		if list_err != nil { return nil , list_err }
		for index := range users {
			if users[ index ].ID == remote_user_id { return &users[ index ] , nil }
		}
		if next == nil { return }
		offset = *next
	}
	err = errors.New( "the app has too many accounts to look through" )
	return
}
