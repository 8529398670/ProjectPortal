package manage

import (
	bufio "bufio"
	flag "flag"
	fmt "fmt"
	io "io"
	os "os"

	config "projectportal/server/config"
	control "projectportal/server/control"
)

// `manage list-projects`, `manage set-project-github` and `manage
// set-project-key`: the catalog from the shell. None is on the backend interface, which is the template's; they
// take whichever way in the command found (the control socket, or the
// database when the server is stopped).

func commandListProjects( back backend ) ( err error ) {
	var rows []control.ProjectResponse
	switch b := back.( type ) {
	case *controlBackend:
		rows , err = b.client.ListProjects()
	case *directBackend:
		rows , err = control.ListProjectRows( b.store )
	default:
		err = fmt.Errorf( "list-projects: no way in" )
	}
	if err != nil { return }
	for _ , row := range rows {
		key := "no key"
		if row.HasKey { key = "key " + row.KeyStatus }
		fmt.Printf( "%-4d %-32s %-48s %-12s %s\n" , row.ID , row.Name , row.BaseURL , key , row.GitHubURL )
	}
	return
}

// commandSetProjectKey reads the key from stdin, so it can be piped from
// another app's `manage portal-connect` without ever being shown.
func commandSetProjectKey( back backend , cfg *config.Config , arguments []string ) ( err error ) {
	set := flag.NewFlagSet( "set-project-key" , flag.ExitOnError )
	which := set.String( "project" , "" , "the project's id, name or address (manage list-projects)" )
	set.Parse( arguments )
	if *which == "" {
		err = fmt.Errorf( "-project is required; the key is read from stdin" )
		return
	}
	line , read_err := bufio.NewReader( io.LimitReader( os.Stdin , 4096 ) ).ReadString( '\n' )
	if read_err != nil && read_err != io.EOF {
		err = read_err
		return
	}
	var row control.ProjectResponse
	switch b := back.( type ) {
	case *controlBackend:
		row , err = b.client.SetProjectKey( *which , line )
	case *directBackend:
		row , err = control.SetProjectKey( b.store , cfg.SecretKey , *which , line )
	default:
		err = fmt.Errorf( "set-project-key: no way in" )
	}
	if err != nil { return }
	fmt.Printf( "admin key set for #%d %s (%s)\n" , row.ID , row.Name , row.BaseURL )
	return
}

// commandSetProjectGitHub stores where a project's code lives, the link its
// tile menu shows. An empty -url takes the link off.
func commandSetProjectGitHub( back backend , arguments []string ) ( err error ) {
	set := flag.NewFlagSet( "set-project-github" , flag.ExitOnError )
	which := set.String( "project" , "" , "the project's id, name or address (manage list-projects)" )
	link := set.String( "url" , "" , "the repository's address; empty removes the link" )
	set.Parse( arguments )
	given := false
	set.Visit( func( f *flag.Flag ) { if f.Name == "url" { given = true } } )
	if *which == "" || given == false {
		err = fmt.Errorf( "set-project-github needs -project and -url" )
		return
	}
	var row control.ProjectResponse
	switch b := back.( type ) {
	case *controlBackend:
		row , err = b.client.SetProjectGitHub( *which , *link )
	case *directBackend:
		row , err = control.SetProjectGitHub( b.store , *which , *link )
	default:
		err = fmt.Errorf( "set-project-github: no way in" )
	}
	if err != nil { return }
	fmt.Printf( "github link for #%d %s: %s\n" , row.ID , row.Name , row.GitHubURL )
	return
}

// commandSyncInstanceNames gives every group's app instances the group's
// name. It needs the running server, which holds the control keys open and
// can reach the apps.
func commandSyncInstanceNames( back backend , arguments []string ) ( err error ) {
	set := flag.NewFlagSet( "sync-instance-names" , flag.ExitOnError )
	dry := set.Bool( "dry-run" , false , "only show which app instances differ" )
	set.Parse( arguments )
	b , ok := back.( *controlBackend )
	if ok == false {
		err = fmt.Errorf( "sync-instance-names needs the server running" )
		return
	}
	rows , err := b.client.SyncNames( set.Args() , *dry )
	if err != nil { return }
	changed , failed := 0 , 0
	for _ , row := range rows {
		state := "ok"
		switch {
		case row.Error != "":
			state , failed = "error: " + row.Error , failed + 1
		case row.Skipped != "":
			state = "skipped: " + row.Skipped
		case row.Renamed:
			state , changed = "renamed from " + row.Was , changed + 1
		case row.Was != row.Group:
			state , changed = "would rename from " + row.Was , changed + 1
		}
		fmt.Printf( "%-14s %-12s %-32s %-14s %s\n" , row.IID , row.Group , row.App , row.Scope , state )
	}
	verb := "renamed"
	if *dry { verb = "to rename" }
	fmt.Printf( "%d app instances, %d %s, %d failed\n" , len( rows ) , changed , verb , failed )
	return
}

// commandSyncAccountName carries a rename made here to the account's accounts
// in the apps, for one the apps never heard of. It needs the running server,
// like sync-instance-names.
func commandSyncAccountName( back backend , arguments []string ) ( err error ) {
	set := flag.NewFlagSet( "sync-account-name" , flag.ExitOnError )
	user_id := set.Uint64( "user-id" , 0 , "whose accounts" )
	was := set.String( "was" , "" , "the old name: an account called anything else is left alone" )
	dry := set.Bool( "dry-run" , false , "only show which accounts would be renamed" )
	set.Parse( arguments )
	if *user_id == 0 || *was == "" {
		err = fmt.Errorf( "sync-account-name needs -user-id and -was" )
		return
	}
	b , ok := back.( *controlBackend )
	if ok == false {
		err = fmt.Errorf( "sync-account-name needs the server running" )
		return
	}
	rows , err := b.client.RenameAccounts( *user_id , *was , *dry )
	if err != nil { return }
	changed , failed := 0 , 0
	for _ , row := range rows {
		state := "ok"
		switch {
		case row.Error != "":
			state , failed = "error: " + row.Error , failed + 1
		case row.Skipped != "":
			state = "skipped: " + row.Skipped
		case row.Renamed:
			state , changed = "renamed from " + row.Was , changed + 1
		case *dry && row.Was == *was:
			state , changed = "would rename from " + row.Was , changed + 1
		}
		fmt.Printf( "%-32s #%-6d %s\n" , row.App , row.RemoteUserID , state )
	}
	verb := "renamed"
	if *dry { verb = "to rename" }
	fmt.Printf( "%d accounts, %d %s, %d failed\n" , len( rows ) , changed , verb , failed )
	return
}
