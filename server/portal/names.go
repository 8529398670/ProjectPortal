package portal

import (
	context "context"
	sort "sort"
	strings "strings"
	sync "sync"
	time "time"

	instances "projectportal/server/instances"
	models "projectportal/server/models"
	remote "projectportal/server/remote"
)

// A group is one portal instance plus one instance in each app of its
// catalog, and it has one name: the portal instance's. Renaming the group
// renames the app instances after it, and SyncNames puts back any that
// drifted (renamed before the portal did this, or by hand in the app).

const namesTimeout = 20 * time.Second

// NameSync is one app instance of a group, and what syncing its name did.
type NameSync struct {
	IID     string `json:"iid"`
	Group   string `json:"group"`
	App     string `json:"app"`
	BaseURL string `json:"base_url"`
	Scope   string `json:"scope"`
	Was     string `json:"was"`
	Renamed bool   `json:"renamed"`
	Skipped string `json:"skipped,omitempty"`
	Error   string `json:"error,omitempty"`
}

// InSync is whether the app instance already had the group's name.
func ( row *NameSync ) InSync() ( result bool ) {
	result = row.Error == "" && row.Skipped == "" && row.Renamed == false && row.Was == row.Group
	return
}

type appInstances struct {
	app   *models.ControlApp
	key   string
	names map[string]string
	err   string
}

func trimURL( base_url string ) ( result string ) {
	result = strings.TrimRight( strings.TrimSpace( base_url ) , "/" )
	return
}

// SyncNames gives every app instance of the groups named by iids (all
// active ones when iids is empty) its group's name, through each app's
// control key. With dry set it only reports. An app instance two groups
// both claim is left alone and reported, since either name would be wrong
// for the other.
func SyncNames( manager *instances.Manager , secret_key string , iids []string , dry bool ) ( rows []NameSync , err error ) {
	rows = []NameSync{}
	control_apps , err := models.ListControlApps( manager.Control() )
	if err != nil { return }
	apps := map[string]*appInstances{}
	for _ , app := range control_apps {
		apps[ trimURL( app.BaseURL ) ] = &appInstances{ app: app }
	}

	// Every group's app instances, so a scope two groups claim is seen
	// whichever group was asked about.
	all := []NameSync{}
	for _ , instance := range manager.Active() {
		store , release , acquire_err := manager.Acquire( instance.IID )
		if acquire_err != nil { continue }
		projects , list_err := models.ListProjects( store )
		release()
		if list_err != nil { continue }
		for _ , project := range projects {
			if project.KeyFacts.Scope == "" { continue }
			all = append( all , NameSync{ IID: instance.IID , Group: instance.Name , App: project.Name , BaseURL: trimURL( project.BaseURL ) , Scope: project.KeyFacts.Scope } )
		}
	}
	claims := map[string][]string{}
	for _ , row := range all {
		at := row.BaseURL + "|" + row.Scope
		claims[ at ] = append( claims[ at ] , row.Group )
	}

	wanted := map[string]bool{}
	for _ , iid := range iids { wanted[ iid ] = true }
	for _ , row := range all {
		if len( wanted ) > 0 && wanted[ row.IID ] == false { continue }
		rows = append( rows , row )
	}

	// Each app's instance names, one list call per app.
	wait := sync.WaitGroup{}
	for _ , row := range rows {
		entry := apps[ row.BaseURL ]
		if entry == nil || entry.names != nil || entry.err != "" { continue }
		key , open_err := models.OpenRemoteKey( secret_key , entry.app.ControlKey )
		if entry.app.ControlKey == "" || open_err != nil {
			entry.err = "no usable control key for this app"
			continue
		}
		entry.key , entry.names = key , map[string]string{}
		wait.Add( 1 )
		go func( entry *appInstances ) {
			defer wait.Done()
			ctx , cancel := context.WithTimeout( context.Background() , namesTimeout )
			defer cancel()
			list , list_err := remote.ListInstances( ctx , entry.app.BaseURL , entry.key )
			if list_err != nil {
				entry.err = list_err.Error()
				return
			}
			for _ , listed := range list { entry.names[ listed.IID ] = listed.Name }
		}( entry )
	}
	wait.Wait()

	for index := range rows {
		row := &rows[ index ]
		entry := apps[ row.BaseURL ]
		switch {
		case entry == nil:
			row.Skipped = "the app is not under the portal's control"
			continue
		case entry.err != "":
			row.Error = entry.err
			continue
		}
		was , found := entry.names[ row.Scope ]
		if found == false {
			row.Skipped = "the app has no such instance"
			continue
		}
		row.Was = was
		if others := claims[ row.BaseURL + "|" + row.Scope ]; len( others ) > 1 {
			row.Skipped = "more than one group uses this app instance: " + strings.Join( others , ", " )
			continue
		}
		if was == row.Group || dry { continue }
		ctx , cancel := context.WithTimeout( context.Background() , namesTimeout )
		rename_err := remote.RenameInstance( ctx , entry.app.BaseURL , entry.key , row.Scope , row.Group )
		cancel()
		if rename_err != nil {
			row.Error = rename_err.Error()
			continue
		}
		row.Renamed = true
	}
	sort.SliceStable( rows , func( a , b int ) bool {
		if rows[ a ].Group != rows[ b ].Group { return rows[ a ].Group < rows[ b ].Group }
		return strings.ToLower( rows[ a ].App ) < strings.ToLower( rows[ b ].App )
	} )
	return
}
