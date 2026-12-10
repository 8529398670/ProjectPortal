// Groups and control apps, on the owner's Instances screen (portal contract
// v4). Instances.init calls Groups.init only for the owner's control
// session; the server answers anyone else with a 404.
//
// A control app is an app the portal holds a control key for: it lists and
// makes the app's instances, nothing else. A group is a portal instance plus
// a same-named instance in each app it uses: making one asks the server to
// make them all, and shows the group admin's one-use link.
const Groups = {
  apps: [],

  init() {
    Dom.onPress( Dom.get( "add-control-app-button" ) , () => this.onAddApp() );
    Dom.onPress( Dom.get( "create-group-button" ) , () => this.onCreate() );
    Dom.get( "group-made-copy" ).addEventListener( "click" , () => Dom.copy( Dom.get( "group-made-link" ) ) );
    window.addEventListener( "nav" , () => {
      if ( Nav.current() === "instances" ) this.refresh();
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
      ].filter( Boolean ) } ),
      Dom.el( "div" , { class: "d-flex flex-wrap gap-1 mt-1" , children: group.apps.length
        ? group.apps.map( ( app ) => Dom.badge( app.name , app.key_status === "ok" && app.health === "up" ? "primary" : "warning" ) )
        : [ Dom.el( "span" , { class: "small text-body-secondary" , text: I18n.get( "groups.no_apps" ) } ) ] } ),
    ] } ) ) );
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
