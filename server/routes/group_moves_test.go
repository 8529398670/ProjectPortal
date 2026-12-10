package routes

import (
	errors "errors"
	http "net/http"
	slices "slices"
	testing "testing"
	time "time"

	fiber "github.com/gofiber/fiber/v3"

	db "projectportal/server/db"
	encryption "projectportal/server/encryption"
	models "projectportal/server/models"
	moves "projectportal/server/moves"
)

// Moving apps and people between groups: the catalog entry and the account
// go to the target group, nothing is left behind in the source, and moving
// people and apps in either order ends the same way.

const moveTestSecret = "JBSWY3DPEHPK3PXP"

type moveWorld struct {
	fixture *authFixture
	owner   *browser
	from    string
	to      string
	target  *db.Store
	app     *models.Project
	ann     *models.User
	bo      *models.User
}

// newMoveWorld is a source group ("Test", the fixture's) with one app that
// Ann and Bo are on, Bo blocked from it, Ann with a username, password and
// two-factor; and an empty target group, Family.
func newMoveWorld( t *testing.T ) ( world *moveWorld ) {
	t.Helper()
	fixture := newAuthFixture( t )
	world = &moveWorld{ fixture: fixture , owner: controlOwner( t , fixture ) }
	for _ , instance := range fixture.handlers.Instances.List() {
		if instance.Name == "Test" { world.from = instance.IID }
	}
	family , err := fixture.handlers.Instances.Create( "Family" )
	if err != nil { t.Fatal( err ) }
	world.to = family.IID
	target , release , err := fixture.handlers.Instances.Acquire( family.IID )
	if err != nil { t.Fatal( err ) }
	t.Cleanup( release )
	world.target = target

	store := fixture.store
	sealed , _ := models.SealRemoteKey( fixture.cfg.SecretKey , "app.key.secret" )
	if world.app , err = models.CreateProject( store , models.ProjectFields{ Name: "Media" , BaseURL: "http://media.example" , Listed: true } , sealed ); err != nil { t.Fatal( err ) }
	if err = models.RecordIcon( store , world.app.ID , "image/png" , []byte( "png" ) ); err != nil { t.Fatal( err ) }
	world.ann , _ = models.CreateUser( store , "Ann" , models.RoleUser )
	world.bo , _ = models.CreateUser( store , "Bo" , models.RoleUser )
	totp , _ := encryption.ChaChaEncryptString( encryption.SubKey( store.Root() , encryption.PurposeTOTP ) , moveTestSecret )
	world.ann.Username , world.ann.PasswordHash , world.ann.PinHash , world.ann.TOTPSecret = "ann" , "pw-hash" , "pin-hash" , totp
	world.ann.RecoveryHashes = []string{ "r1" , "r2" }
	if err = models.SaveUser( store , world.ann ); err != nil { t.Fatal( err ) }
	for remote_id , user := range map[uint64]*models.User{ 11: world.ann , 12: world.bo } {
		if _ , err = models.AddMembership( store , models.Membership{ UserID: user.ID , ProjectID: world.app.ID , RemoteUserID: remote_id , RemoteName: user.DisplayName , Via: models.ViaJoined } , false ); err != nil { t.Fatal( err ) }
	}
	if _ , err = models.SetUserAllowed( store , world.app.ID , world.bo.ID , false ); err != nil { t.Fatal( err ) }
	if _ , err = models.LinkMemberships( store ); err != nil { t.Fatal( err ) }
	return
}

func ( world *moveWorld ) move( t *testing.T , body fiber.Map ) ( status int , reply map[ string ]any ) {
	t.Helper()
	body[ "to_iid" ] = world.to
	status , reply = send( t , world.owner , "/api/owner/groups/" + world.from + "/move" , body )
	return
}

func ( world *moveWorld ) mustMove( t *testing.T , body fiber.Map ) ( reply map[ string ]any ) {
	t.Helper()
	status , reply := world.move( t , body )
	if status != fiber.StatusOK { t.Fatalf( "move %v: %d %v" , body , status , reply ) }
	return
}

// outcome is the target and source as the tests compare them.
type outcome struct {
	TargetApps    []string
	TargetPeople  []string
	TargetMembers []string
	TargetLinked  int
	SourceApps    int
	SourceHasAnn  bool
	SourceHasBo   bool
	Done          int
}

func ( world *moveWorld ) outcome( t *testing.T ) ( result outcome ) {
	t.Helper()
	projects , memberships := projectsOf( t , world.fixture , world.to )
	for _ , project := range projects { result.TargetApps = append( result.TargetApps , project.Name ) }
	users , _ := models.ListUsers( world.target )
	names := map[uint64]string{}
	for _ , user := range users {
		names[ user.ID ] = user.DisplayName
		if user.IsSeat() == false { result.TargetPeople = append( result.TargetPeople , user.DisplayName ) }
	}
	for _ , membership := range memberships {
		result.TargetMembers = append( result.TargetMembers , names[ membership.UserID ] + "@" + idText( membership.RemoteUserID ) )
	}
	slices.Sort( result.TargetMembers )
	book , _ := models.ReadPeople( world.target )
	result.TargetLinked = len( book.Links )
	source_projects , _ := models.ListProjects( world.fixture.store )
	result.SourceApps = len( source_projects )
	_ , ann_err := models.GetUser( world.fixture.store , world.ann.ID )
	_ , bo_err := models.GetUser( world.fixture.store , world.bo.ID )
	result.SourceHasAnn , result.SourceHasBo = ann_err == nil , bo_err == nil
	list , _ := models.ListGroupMoves( world.fixture.handlers.Instances.Control() )
	for _ , move := range list {
		if move.State == models.MoveDone { result.Done++ }
	}
	return
}

func TestMovingAnAppAndAPersonEndsTheSameInEitherOrder( t *testing.T ) {
	people_first := newMoveWorld( t )
	people_first.mustMove( t , fiber.Map{ "user_ids": []uint64{ people_first.ann.ID } } )
	people_first.mustMove( t , fiber.Map{ "project_ids": []uint64{ people_first.app.ID } } )

	apps_first := newMoveWorld( t )
	reply := apps_first.mustMove( t , fiber.Map{ "project_ids": []uint64{ apps_first.app.ID } } )
	app := reply[ "apps" ].([]any )[ 0 ].( map[ string ]any )
	if toJSON( app[ "members_staying" ] ) != `["Ann","Bo"]` || toJSON( app[ "members_moving" ] ) != `[]` { t.Fatalf( "app plan: %v" , app ) }
	reply = apps_first.mustMove( t , fiber.Map{ "user_ids": []uint64{ apps_first.ann.ID } } )
	person := reply[ "people" ].([]any )[ 0 ].( map[ string ]any )
	if toJSON( person[ "apps_kept" ] ) != `["Media"]` { t.Fatalf( "the parked membership was not counted: %v" , person ) }

	together := newMoveWorld( t )
	together.mustMove( t , fiber.Map{ "user_ids": []uint64{ together.ann.ID } , "project_ids": []uint64{ together.app.ID } } )

	want := outcome{
		TargetApps: []string{ "Media" } , TargetPeople: []string{ "Ann" } , TargetMembers: []string{ "Ann@11" } ,
		TargetLinked: 3 , SourceApps: 0 , SourceHasAnn: false , SourceHasBo: true , Done: 2 ,
	}
	for name , world := range map[string]*moveWorld{ "people first": people_first , "apps first": apps_first , "together": together } {
		if got := world.outcome( t ); toJSON( got ) != toJSON( want ) { t.Fatalf( "%s:\n got %+v\nwant %+v" , name , got , want ) }
	}

	// What went with the app: its key, icon and MovedFrom; Bo, who stayed,
	// is no longer blocked there, since he is not there.
	world := apps_first
	projects , _ := projectsOf( t , world.fixture , world.to )
	moved := projects[ 0 ]
	key , err := models.OpenRemoteKey( world.fixture.cfg.SecretKey , moved.AdminKey )
	if err != nil || key != "app.key.secret" { t.Fatalf( "the key did not come along: %q %v" , key , err ) }
	if moved.MovedFrom == nil || moved.MovedFrom.IID != world.from || moved.MovedFrom.ID != world.app.ID || len( moved.BlockedUserIDs ) != 0 { t.Fatalf( "moved project: %+v" , moved ) }
	if icon , icon_err := models.GetProjectIcon( world.target , moved.ID ); icon_err != nil || string( icon.Data ) != "png" { t.Fatalf( "icon: %v" , icon_err ) }
	if _ , icon_err := models.GetProjectIcon( world.fixture.store , world.app.ID ); errors.Is( icon_err , db.ErrNotFound ) == false { t.Fatal( "the source kept the icon" ) }
	if left , _ := models.MembersOf( world.fixture.store , world.app.ID ); len( left ) != 0 { t.Fatalf( "the source kept memberships: %v" , left ) }
}

func TestAMovedPersonKeepsWhatTheySignInWithAndLosesTheirOldCredentials( t *testing.T ) {
	world := newMoveWorld( t )
	old_link := world.fixture.link( t , world.ann.ID )
	reply := world.mustMove( t , fiber.Map{ "user_ids": []uint64{ world.ann.ID } } )
	person := reply[ "people" ].([]any )[ 0 ].( map[ string ]any )
	if toJSON( person[ "apps_lost" ] ) != `["Media"]` { t.Fatalf( "person plan: %v" , person ) }
	links := reply[ "links" ].([]any )
	if len( links ) != 1 { t.Fatalf( "links: %v" , reply ) }
	link := links[ 0 ].( map[ string ]any )

	moved , err := models.GetUser( world.target , uint64( link[ "user_id" ].( float64 ) ) )
	if err != nil { t.Fatal( err ) }
	if moved.DisplayName != "Ann" || moved.Username != "ann" || moved.PasswordHash != "pw-hash" || moved.PinHash != "pin-hash" || toJSON( moved.RecoveryHashes ) != `["r1","r2"]` {
		t.Fatalf( "moved account: %+v" , moved )
	}
	secret , err := encryption.ChaChaDecryptBase64String( encryption.SubKey( world.target.Root() , encryption.PurposeTOTP ) , moved.TOTPSecret )
	if err != nil || secret != moveTestSecret { t.Fatalf( "two-factor was not sealed again for the target: %q %v" , secret , err ) }

	if world.fixture.loginWith( t , link[ "login_path" ].( string ) ) == false { t.Fatal( "the new login link does not work" ) }
	if world.fixture.loginWith( t , "/login/" + old_link ) { t.Fatal( "the old login link still works" ) }
	if _ , err = models.GetUser( world.fixture.store , world.ann.ID ); errors.Is( err , db.ErrNotFound ) == false { t.Fatal( "the old account is still there" ) }
	if left , _ := models.MembersOf( world.fixture.store , world.app.ID ); len( left ) != 1 { t.Fatalf( "memberships left: %v" , left ) }
}

func TestMovesAreRefusedWithNothingChanged( t *testing.T ) {
	world := newMoveWorld( t )
	store := world.fixture.store

	// A dry run answers and writes nothing.
	reply := world.mustMove( t , fiber.Map{ "user_ids": []uint64{ world.ann.ID } , "project_ids": []uint64{ world.app.ID } , "dry_run": true } )
	if reply[ "dry_run" ] != true || len( reply[ "links" ].([]any ) ) != 0 { t.Fatalf( "dry run: %v" , reply ) }
	if got := world.outcome( t ); got.SourceApps != 1 || got.SourceHasAnn == false || len( got.TargetApps ) != 0 || got.Done != 0 { t.Fatalf( "the dry run wrote: %+v" , got ) }

	refusals := map[string]struct{ body fiber.Map; status int }{
		"the owner seat":   { fiber.Map{ "user_ids": []uint64{ world.fixture.owner.ID } } , fiber.StatusConflict },
		"no one":           { fiber.Map{} , fiber.StatusBadRequest },
		"an unknown app":   { fiber.Map{ "project_ids": []uint64{ 999 } } , fiber.StatusNotFound },
		"an unknown person": { fiber.Map{ "user_ids": []uint64{ 999 } } , fiber.StatusNotFound },
	}
	for name , refusal := range refusals {
		if status , got := world.move( t , refusal.body ); status != refusal.status { t.Fatalf( "%s: %d %v" , name , status , got ) }
	}

	// The last instance admin.
	if _ , err := models.SetUserRole( store , world.bo.ID , 0 , models.RoleInstanceAdmin ); err != nil { t.Fatal( err ) }
	if status , got := world.move( t , fiber.Map{ "user_ids": []uint64{ world.bo.ID } } ); status != fiber.StatusConflict { t.Fatalf( "last instance admin: %d %v" , status , got ) }

	// A username the target has.
	taken , _ := models.CreateUser( world.target , "Other Ann" , models.RoleUser )
	taken.Username = "ann"
	_ = models.SaveUser( world.target , taken )
	if status , got := world.move( t , fiber.Map{ "user_ids": []uint64{ world.ann.ID } } ); status != fiber.StatusConflict { t.Fatalf( "taken username: %d %v" , status , got ) }

	// An app the target already has an entry for.
	if _ , err := models.CreateProject( world.target , models.ProjectFields{ Name: "Media too" , BaseURL: "http://media.example" , Listed: true } , "" ); err != nil { t.Fatal( err ) }
	if status , got := world.move( t , fiber.Map{ "project_ids": []uint64{ world.app.ID } } ); status != fiber.StatusConflict { t.Fatalf( "same address: %d %v" , status , got ) }

	// The same group, and an archived one.
	if status , got := send( t , world.owner , "/api/owner/groups/" + world.from + "/move" , fiber.Map{ "to_iid": world.from , "user_ids": []uint64{ world.alice().ID } } ); status != fiber.StatusBadRequest {
		t.Fatalf( "same group: %d %v" , status , got )
	}
	if err := world.fixture.handlers.Instances.Archive( world.to ); err != nil { t.Fatal( err ) }
	if status , got := world.move( t , fiber.Map{ "user_ids": []uint64{ world.alice().ID } } ); status != fiber.StatusGone { t.Fatalf( "archived target: %d %v" , status , got ) }

	// Someone inside a group never reaches these routes.
	admin := world.fixture.signIn( t , world.fixture.owner.ID )
	if status , _ := admin.post( t , "/api/owner/groups/" + world.from + "/move" , fiber.Map{ "to_iid": world.to , "user_ids": []uint64{ world.ann.ID } } ); status != fiber.StatusNotFound {
		t.Fatalf( "an instance session reached the move: %d" , status )
	}
	if status , _ := admin.do( t , http.MethodGet , "/api/owner/group-moves" , nil ); status != fiber.StatusNotFound { t.Fatalf( "an instance session read the journal: %d" , status ) }

	if left , _ := models.ListProjects( store ); len( left ) != 1 { t.Fatal( "a refusal moved the app" ) }
	if _ , err := models.GetUser( store , world.ann.ID ); err != nil { t.Fatal( "a refusal moved Ann" ) }
	if list , _ := models.ListGroupMoves( world.fixture.handlers.Instances.Control() ); len( list ) != 0 { t.Fatalf( "a refusal was journaled: %+v" , list ) }
}

func ( world *moveWorld ) alice() ( user *models.User ) {
	user = world.fixture.alice
	return
}

func TestAStoppedMoveIsFinishedOrFailedAtStart( t *testing.T ) {
	world := newMoveWorld( t )
	control := world.fixture.handlers.Instances.Control()

	// Stopped after the copy, before the source was cleared.
	bundle , err := models.ReadProjectBundle( world.fixture.store , world.app.ID )
	if err != nil { t.Fatal( err ) }
	copied := &models.GroupMove{ Kind: models.MoveKindApp , FromIID: world.from , ToIID: world.to , FromID: world.app.ID , Name: "Media" }
	if err = models.StartGroupMove( control , copied ); err != nil { t.Fatal( err ) }
	if _ , err = models.WriteMovedProject( world.target , world.from , bundle , nil , models.AccountMap{ Users: map[uint64]uint64{} } ); err != nil { t.Fatal( err ) }

	// Stopped before anything was copied.
	early := &models.GroupMove{ Kind: models.MoveKindPerson , FromIID: world.from , ToIID: world.to , FromID: world.bo.ID , Name: "Bo" }
	if err = models.StartGroupMove( control , early ); err != nil { t.Fatal( err ) }

	finished , failed , err := moves.Resume( world.fixture.handlers.Instances )
	if err != nil || finished != 1 || failed != 1 { t.Fatalf( "resume: %d finished, %d failed, %v" , finished , failed , err ) }
	got := world.outcome( t )
	if toJSON( got.TargetApps ) != `["Media"]` || got.SourceApps != 0 || got.SourceHasBo == false || len( got.TargetPeople ) != 0 { t.Fatalf( "after resume: %+v" , got ) }
	list , _ := models.ListGroupMoves( control )
	if list[ 0 ].State != models.MoveDone || len( list[ 0 ].Parked ) != 2 || list[ 1 ].State != models.MoveFailed { t.Fatalf( "journal: %+v %+v" , list[ 0 ] , list[ 1 ] ) }

	// Running it again changes nothing, and Ann, following, gets her membership back.
	if finished , failed , _ = moves.Resume( world.fixture.handlers.Instances ); finished != 0 || failed != 0 { t.Fatal( "a second resume did something" ) }
	world.mustMove( t , fiber.Map{ "user_ids": []uint64{ world.ann.ID } } )
	if got = world.outcome( t ); toJSON( got.TargetMembers ) != `["Ann@11"]` { t.Fatalf( "after Ann followed: %+v" , got ) }

	status , reply := world.owner.do( t , http.MethodGet , "/api/owner/group-moves" , nil )
	if status != fiber.StatusOK || len( reply[ "moves" ].([]any ) ) != 3 { t.Fatalf( "journal route: %d %v" , status , reply ) }
	_ = time.Now
}
