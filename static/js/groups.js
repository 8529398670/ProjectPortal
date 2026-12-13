// Groups, on the owner's Instances screen, and the Control apps screen
// (portal contract v4).
// Instances.init calls Groups.init only for the owner's control session; the
// server answers anyone else with a 404.
//
// A control app is an app the portal holds a control key for: it lists and
// makes the app's instances, nothing else. A group is a portal instance plus
// a same-named instance in each app it uses: making one asks the server to
// make them all, and shows the group admin's one-use link.
const Groups = {
  apps: [],
  groups: [],

  init() {
    Dom.show( Dom.get( "control-apps-panel" ) , true );
    Dom.onPress( Dom.get( "add-control-app-button" ) , () => this.onAddApp() );
    Dom.onPress( Dom.get( "create-group-button" ) , () => this.onCreate() );
    Dom.get( "group-made-copy" ).addEventListener( "click" , () => Dom.copy( Dom.get( "group-made-link" ) ) );
    window.addEventListener( "nav" , () => {
      const screen = Nav.current();
      if ( screen === "instances" || screen === "control-apps" ) this.refresh();
    } );
    this.refresh();
  },

  async refresh() {
    let apps;
    let groups;
    try {
      [ apps , groups ] = await Promise.all( [ Api.controlApps() , Api.groups() ] );
    } catch ( error ) {
      App.showError( error.message );
      return;
    }
    this.apps = apps.apps;
    this.paintApps();
    this.groups = groups.groups;
    this.paintGroups( groups.groups );
  },

  // ---- Control apps ----

  paintApps() {
    const body = Dom.get( "control-apps-table" ).querySelector( "tbody" );
    Dom.swap( body , ...this.apps.map( ( app ) => Dom.el( "tr" , { attrs: { "data-key": "control-app-" + app.id } , children: [
      Dom.el( "td" , { children: [
        Dom.el( "div" , { text: app.name } ),
        Dom.el( "div" , { class: "small text-body-secondary text-break" , text: app.base_url } ),
      ] } ),
      Dom.el( "td" , { children: this.appStatus( app ) } ),
      Dom.el( "td" , { children: [ Dom.rowActions( app.name , [
        this.button( "control_apps.check_button" , async () => { await Api.checkControlApp( app.id ); await this.refresh(); } ),
        this.button( "control_apps.key_button" , () => this.onKey( app ) ),
        this.button( "control_apps.delete_button" , () => this.onDeleteApp( app ) , true ),
      ] ) ] } ),
    ] } ) ) );
    if ( this.apps.length === 0 ) Pager.empty( Dom.get( "control-apps-table" ) );
    Pager.label( "control-apps-table" );
  },

  appStatus( app ) {
    const ok = app.key_status === "ok";
    const items = [ Dom.el( "div" , { class: "d-flex flex-wrap gap-1" , children: [
      Dom.badge( I18n.get( app.health === "up" ? "control_apps.up" : "control_apps.down" ) , app.health === "up" ? "success" : "danger" ),
      Dom.badge( I18n.get( "control_apps.key_" + ( app.key_status || "missing" ) ) , ok ? "success" : "warning" ),
    ] } ) ];
    if ( ok && !app.admin_sign_in ) {
      items.push( Dom.el( "div" , { class: "small text-warning-emphasis mt-1" , text: I18n.get( "control_apps.no_admin_sign_in" ) } ) );
    }
    if ( app.check_note ) items.push( Dom.el( "div" , { class: "small text-body-secondary mt-1" , text: app.check_note } ) );
    return items;
  },

  async onAddApp() {
    const saved = await Dom.form( {
      title: I18n.get( "control_apps.add_heading" ),
      fields: [
        { name: "name" , label: I18n.get( "control_apps.name_label" ) , required: true , maxLength: 80 },
        { name: "base_url" , label: I18n.get( "control_apps.url_label" ) , type: "url" , required: true , maxLength: 500 , placeholder: "https://" },
        { name: "key" , label: I18n.get( "control_apps.key_label" ) , type: "password" , required: true , maxLength: 500 , help: I18n.get( "control_apps.key_help" ) },
      ],
      save: ( values ) => Api.addControlApp( values.name.trim() , values.base_url.trim() , values.key.trim() ),
    } );
    if ( saved ) await this.refresh();
  },

  async onKey( app ) {
    const saved = await Dom.form( {
      title: I18n.get( "control_apps.key_heading" ).replace( "{name}" , () => app.name ),
      fields: [ { name: "key" , label: I18n.get( "control_apps.key_label" ) , type: "password" , required: true , maxLength: 500 , help: I18n.get( "control_apps.key_help" ) } ],
      save: ( values ) => Api.setControlKey( app.id , values.key.trim() ),
    } );
    if ( saved ) await this.refresh();
  },

  async onDeleteApp( app ) {
    if ( !( await Dom.confirm( I18n.get( "control_apps.delete_confirm" ).replace( "{name}" , () => app.name ) ) ) ) return;
    await Api.deleteControlApp( app.id );
    await this.refresh();
  },

  // ---- Groups ----

  paintGroups( groups ) {
    const list = Dom.get( "groups-list" );
    if ( groups.length === 0 ) {
      Dom.swap( list , Dom.el( "p" , { class: "text-body-secondary mb-0" , text: I18n.get( "groups.empty" ) } ) );
      return;
    }
    Dom.swap( list , ...groups.map( ( group ) => Dom.el( "div" , { class: "border rounded p-2" , attrs: { "data-key": "group-" + group.iid } , children: [
      Dom.el( "div" , { class: "d-flex flex-wrap align-items-center gap-2" , children: [
        Dom.el( "strong" , { text: group.name } ),
        group.status === "active" ? null : Dom.badge( I18n.get( "instances.status_" + group.status ) || group.status , "secondary" ),
        Dom.el( "span" , { class: "small text-body-secondary me-auto" , text: group.admins.length
          ? I18n.get( "groups.admins_line" ).replace( "{names}" , () => group.admins.map( ( admin ) => admin.display_name ).join( ", " ) )
          : I18n.get( "groups.no_admins" ) } ),
        group.status === "active" ? this.button( "groups.add_apps_button" , () => this.onAddApps( group ) ) : null,
        group.status === "active" && this.moveTargets( group ).length ? this.button( "groups.move_button" , () => this.onMove( group ) ) : null,
      ].filter( Boolean ) } ),
      Dom.el( "div" , { class: "d-flex flex-wrap gap-1 mt-1" , children: group.apps.length
        ? group.apps.map( ( app ) => this.appChip( group , app ) )
        : [ Dom.el( "span" , { class: "small text-body-secondary" , text: I18n.get( "groups.no_apps" ) } ) ] } ),
    ] } ) ) );
  },

  // One app of a group: its badge, and on an active group a button that
  // takes it out of the group's catalog.
  appChip( group , app ) {
    const badge = Dom.badge( app.name , app.key_status === "ok" && app.health === "up" ? "primary" : "warning" );
    if ( group.status !== "active" ) return badge;
    const label = I18n.get( "groups.remove_app_label" ).replace( "{name}" , () => app.name );
    return Dom.el( "span" , { class: "d-inline-flex align-items-center gap-1" , children: [
      badge,
      Dom.el( "button" , { class: "btn-close small" , attrs: { type: "button" , title: label , "aria-label": label } ,
        on: { click: () => this.onRemoveApp( group , app ) } } ),
    ] } );
  },

  async onRemoveApp( group , app ) {
    const text = I18n.get( "groups.remove_app_confirm" ).replace( "{name}" , () => app.name ).replace( "{group}" , () => group.name );
    if ( !( await Dom.confirm( text ) ) ) return;
    try {
      await Api.removeGroupApp( group.iid , app.project_id );
    } catch ( error ) {
      App.showError( error.message );
    }
    await this.refresh();
  },

  // The other active groups, as Dom.form "select" options.
  moveTargets( group ) {
    return ( this.groups || [] )
      .filter( ( other ) => other.iid !== group.iid && other.status === "active" )
      .map( ( other ) => ( { value: other.iid , label: other.name } ) );
  },

  // Move apps and people to another group: the form asks the server for a
  // dry run (a refusal shows in the form), the plan is confirmed, then the
  // move runs and each person moved gets a one-use link to hand over.
  async onMove( group ) {
    const apps = group.apps.map( ( app ) => ( { value: String( app.project_id ) , label: app.name } ) );
    const people = group.people.map( ( person ) => ( { value: String( person.user_id ) , label: person.display_name } ) );
    let request = null;
    const plan = await Dom.form( {
      title: I18n.get( "groups.move_heading" ).replace( "{name}" , () => group.name ),
      submit: I18n.get( "groups.move_check" ),
      fields: [
        { name: "to" , label: I18n.get( "groups.move_to_label" ) , type: "select" , options: this.moveTargets( group ) },
        { name: "apps" , label: I18n.get( "groups.apps_label" ) , type: "checks" , options: apps , help: I18n.get( "groups.move_apps_help" ) },
        { name: "people" , label: I18n.get( "groups.move_people_label" ) , type: "checks" , options: people , help: I18n.get( "groups.move_people_help" ) },
      ],
      save: async ( values ) => {
        request = { to: values.to , apps: ( values.apps || [] ).map( Number ) , people: ( values.people || [] ).map( Number ) };
        return Api.moveGroup( group.iid , request.to , request.apps , request.people , true );
      },
    } );
    if ( !plan || !request ) return;
    if ( !( await Dom.confirm( this.planText( plan ) ) ) ) return;
    let moved;
    try {
      moved = await Api.moveGroup( group.iid , request.to , request.apps , request.people , false );
    } catch ( error ) {
      App.showError( error.message );
      await this.refresh();
      return;
    }
    this.showMoved( moved );
    await this.refresh();
    await Instances.refresh();
  },

  // The dry run in words, for the confirm dialog.
  planText( plan ) {
    const names = ( list ) => list.join( ", " );
    const words = ( key , values ) => {
      let text = I18n.get( key );
      Object.keys( values ).forEach( ( name ) => { text = text.replace( "{" + name + "}" , () => values[ name ] ); } );
      return text;
    };
    const parts = [ words( "groups.move_plan_intro" , { from: plan.from_name , to: plan.to_name } ) ];
    plan.people.forEach( ( person ) => {
      parts.push( words( "groups.move_plan_person" , { name: person.name } ) );
      if ( person.apps_kept.length ) parts.push( words( "groups.move_plan_kept" , { apps: names( person.apps_kept ) } ) );
      if ( person.apps_lost.length ) parts.push( words( "groups.move_plan_lost" , { apps: names( person.apps_lost ) , from: plan.from_name } ) );
    } );
    plan.apps.forEach( ( app ) => {
      parts.push( app.members_moving.length
        ? words( "groups.move_plan_app_with" , { name: app.name , names: names( app.members_moving ) } )
        : words( "groups.move_plan_app" , { name: app.name } ) );
      if ( app.members_staying.length ) parts.push( words( "groups.move_plan_staying" , { names: names( app.members_staying ) , from: plan.from_name } ) );
    } );
    if ( plan.people.length ) parts.push( I18n.get( "groups.move_plan_links" ) );
    return parts.join( " " );
  },

  showMoved( moved ) {
    Dom.text( Dom.get( "group-made-notice" ) , I18n.get( "groups.moved_notice" ).replace( "{name}" , () => moved.to_name ) );
    Dom.text( Dom.get( "group-made-link" ) , "" );
    Dom.show( Dom.get( "group-made-link" ).parentElement , false );
    const items = moved.apps.map( ( app ) => Dom.el( "li" , { class: "text-success-emphasis" , text: app.name } ) );
    moved.links.forEach( ( link ) => items.push( Dom.el( "li" , { children: [
      Dom.el( "span" , { class: "text-success-emphasis" , text: link.name } ),
      Dom.el( "div" , { class: "font-monospace text-break" , text: I18n.get( "groups.moved_link" ) + " " + window.location.origin + link.login_path } ),
    ] } ) ) );
    Dom.swap( Dom.get( "group-made-apps" ) , ...items );
    Dom.show( Dom.get( "group-made-box" ) , true );
  },

  // The control apps a group may still get, as Dom.form "checks" options.
  appOptions( exclude ) {
    return this.apps
      .filter( ( app ) => app.key_status === "ok" && !exclude.includes( app.base_url ) )
      .map( ( app ) => ( { value: String( app.id ) , label: app.name } ) );
  },

  async onCreate() {
    let made = null;
    const saved = await Dom.form( {
      title: I18n.get( "groups.create_heading" ),
      fields: [
        { name: "name" , label: I18n.get( "groups.name_label" ) , required: true , maxLength: 80 , help: I18n.get( "groups.name_help" ) },
        { name: "admin_name" , label: I18n.get( "groups.admin_label" ) , required: true , maxLength: 80 , help: I18n.get( "groups.admin_help" ) },
        { name: "apps" , label: I18n.get( "groups.apps_label" ) , type: "checks" , options: this.appOptions( [] ) , help: I18n.get( "groups.apps_help" ) },
      ],
      save: async ( values ) => {
        made = await Api.createGroup( values.name.trim() , values.admin_name.trim() , ( values.apps || [] ).map( Number ) );
        return made;
      },
    } );
    if ( !saved || !made ) return;
    this.showMade( made.login_path , I18n.get( "groups.created_notice" ) , made.apps );
    await this.refresh();
    await Instances.refresh();
  },

  async onAddApps( group ) {
    const options = this.appOptions( group.apps.map( ( app ) => app.base_url ) );
    if ( options.length === 0 ) {
      App.showError( I18n.get( "groups.nothing_to_add" ) );
      return;
    }
    let added = null;
    const saved = await Dom.form( {
      title: I18n.get( "groups.add_apps_heading" ).replace( "{name}" , () => group.name ),
      fields: [ { name: "apps" , label: I18n.get( "groups.apps_label" ) , type: "checks" , options: options } ],
      save: async ( values ) => {
        added = await Api.addGroupApps( group.iid , ( values.apps || [] ).map( Number ) );
        return added;
      },
    } );
    if ( !saved || !added ) return;
    this.showMade( null , I18n.get( "groups.added_notice" ).replace( "{name}" , () => group.name ) , added.apps );
    await this.refresh();
  },

  // What a create or add did: the portal link for the group's admin (on
  // create), and per app whether it worked, with the app's own one-use link
  // where the portal cannot sign the admin in itself.
  showMade( loginPath , notice , apps ) {
    Dom.text( Dom.get( "group-made-notice" ) , notice );
    Dom.text( Dom.get( "group-made-link" ) , loginPath ? window.location.origin + loginPath : "" );
    Dom.show( Dom.get( "group-made-link" ).parentElement , Boolean( loginPath ) );
    Dom.swap( Dom.get( "group-made-apps" ) , ...apps.map( ( app ) => Dom.el( "li" , { children: [
      Dom.el( "span" , { class: app.ok ? "text-success-emphasis" : "text-danger-emphasis" , text: app.name + ": " + ( app.ok ? I18n.get( "groups.app_ok" ) : app.error ) } ),
      app.admin_link && !this.signsInAdmins( app.app_id )
        ? Dom.el( "div" , { class: "font-monospace text-break" , text: I18n.get( "groups.app_link" ) + " " + app.admin_link } ) : null,
    ].filter( Boolean ) } ) ) );
    Dom.show( Dom.get( "group-made-box" ) , true );
  },

  signsInAdmins( appID ) {
    const app = this.apps.find( ( entry ) => entry.id === appID );
    return Boolean( app && app.admin_sign_in );
  },

  button( key , run , danger ) {
    return Instances.button( key , run , danger );
  },
};
