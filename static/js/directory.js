// The Directory screen: who is in each instance. The owner's control session
// only (the server answers anyone else with a 404). Instances.init calls
// Directory.init for that session.
//
// One instance at a time: its own accounts, and each app's accounts from that
// instance's last people-sync (GET /api/owner/instances/{iid}/directory).
// Refresh now runs that instance's people-sync in the background and polls
// until it is done; Log in on an app account opens the app in a new tab,
// signed in as that account (a portal account's too). Switched-off, expired and service accounts are
// hidden until the switch shows them; the search narrows every list at once.
const Directory = {
  storageKey: "directory-instance",
  instances: [],
  iid: null,
  data: null,
  // Each load's number, so an older answer arriving late is dropped.
  loading: 0,
  // The pending poll while a refresh runs.
  pollTimer: null,

  init() {
    Dom.show( Dom.get( "directory-panel" ) , true );
    this.iid = sessionStorage.getItem( this.storageKey );
    Dom.typed( Dom.get( "directory-search" ) , () => this.render() , 150 );
    Dom.get( "directory-show-off" ).addEventListener( "change" , () => this.render() );
    Dom.get( "directory-refresh" ).addEventListener( "click" , () => this.refresh() );
    window.addEventListener( "nav" , () => {
      if ( Nav.current() === "directory" ) this.load();
    } );
  },

  // From the Instances screen's Users button.
  open( iid ) {
    this.choose( iid );
    Nav.go( Nav.pathOf( "directory" ) );
  },

  choose( iid ) {
    this.iid = iid;
    sessionStorage.setItem( this.storageKey , iid );
  },

  async load() {
    const ticket = ++this.loading;
    try {
      const listing = await Api.instances();
      if ( ticket !== this.loading ) return;
      this.instances = listing.instances.filter( ( instance ) => instance.status === "active" );
      if ( !this.instances.some( ( instance ) => instance.iid === this.iid ) ) {
        this.choose( this.instances.length ? this.instances[ 0 ].iid : null );
      }
      this.renderInstances();
      await this.fetch();
    } catch ( error ) {
      App.showError( error.message );
    }
  },

  async fetch() {
    const ticket = ++this.loading;
    if ( !this.iid ) {
      this.data = null;
      this.render();
      return;
    }
    const data = await Api.instanceDirectory( this.iid );
    if ( ticket !== this.loading ) return;
    this.data = data;
    this.render();
    this.schedulePoll();
  },

  async refresh() {
    if ( !this.iid || ( this.data && this.data.syncing ) ) return;
    try {
      await Api.syncInstanceDirectory( this.iid );
    } catch ( error ) {
      // 409: one is already running, so just wait for it.
      if ( error.status !== 409 ) {
        App.showError( error.message );
        return;
      }
    }
    if ( this.data ) this.data.syncing = true;
    this.renderRefresh();
    this.schedulePoll();
  },

  // While a refresh runs, read the directory again every two seconds, on
  // this screen and this instance only.
  schedulePoll() {
    clearTimeout( this.pollTimer );
    if ( !this.data || !this.data.syncing ) return;
    const iid = this.iid;
    this.pollTimer = setTimeout( async () => {
      if ( Nav.current() !== "directory" || iid !== this.iid ) return;
      try {
        await this.fetch();
      } catch ( error ) {
        App.showError( error.message );
      }
    } , 2000 );
  },

  renderRefresh() {
    const button = Dom.get( "directory-refresh" );
    const busy = Boolean( this.data && this.data.syncing );
    button.disabled = !this.data || busy;
    button.classList.toggle( "is-busy" , busy );
    Dom.text( button.querySelector( "span" ) , I18n.get( busy ? "directory.refreshing" : "directory.refresh" ) );
  },

  // The tab is opened before the await, or the browser takes it for a popup.
  async signIn( app , account , name ) {
    const tab = window.open( "about:blank" , "_blank" );
    try {
      const answer = app
        ? await Api.signInAsAccount( this.iid , app.project_id , account.remote_user_id )
        : await Api.signInAsPortalUser( this.iid , account.id );
      if ( tab ) {
        tab.opener = null;
        // A portal account's link is a path here: made whole before the blank tab reads it.
        tab.location.href = new URL( answer.login_url , window.location.href ).href;
      } else {
        window.location.assign( answer.login_url );
      }
    } catch ( error ) {
      if ( tab ) tab.close();
      App.showError( error.message );
    }
  },

  async pick( iid ) {
    if ( iid === this.iid ) return;
    this.choose( iid );
    this.renderInstances();
    try {
      await this.fetch();
    } catch ( error ) {
      App.showError( error.message );
    }
  },

  renderInstances() {
    const holder = Dom.get( "directory-instances" );
    Dom.swap( holder , ...this.instances.map( ( instance ) => {
      const chosen = instance.iid === this.iid;
      return Dom.el( "button" , {
        class: "directory-instance" + ( chosen ? " active" : "" ),
        attrs: { type: "button" , role: "tab" , "aria-selected": chosen ? "true" : "false" },
        children: [
          Dom.el( "i" , { class: "bi bi-building" , attrs: { "aria-hidden": "true" } } ),
          Dom.el( "span" , { text: instance.name } ),
          instance.accounts === null ? null : Dom.el( "span" , { class: "directory-instance-count" , text: String( instance.accounts ) } ),
        ].filter( Boolean ),
        on: { click: () => this.pick( instance.iid ) },
      } );
    } ) );
  },

  // --- what is shown -------------------------------------------------------

  query() {
    return Dom.get( "directory-search" ).value.trim().toLowerCase();
  },

  showOff() {
    return Dom.get( "directory-show-off" ).checked;
  },

  // Switched off, expired, or not a person: hidden until asked for.
  quiet( account ) {
    return account.disabled || account.expired || account.kind === "service" || account.portal || account.hand_made_portal;
  },

  matches( account , query ) {
    if ( !query ) return true;
    return [ account.display_name , account.username , account.person , this.roleText( account ) ]
      .some( ( value ) => ( value || "" ).toLowerCase().includes( query ) );
  },

  visible( accounts , query ) {
    const showOff = this.showOff();
    return accounts.filter( ( account ) => ( showOff || !this.quiet( account ) ) && this.matches( account , query ) );
  },

  render() {
    const data = this.data;
    this.renderRefresh();
    const body = Dom.get( "directory-body" );
    const empty = Dom.get( "directory-empty" );
    if ( !data ) {
      Dom.show( body , false );
      Dom.clear( Dom.get( "directory-stats" ) );
      Dom.text( Dom.get( "directory-synced" ) , "" );
      Dom.text( empty , I18n.get( "directory.no_instances" ) );
      Dom.show( empty , true );
      return;
    }
    Dom.show( body , true );
    Dom.show( empty , false );
    Dom.text( Dom.get( "directory-synced" ) , data.synced_at
      ? I18n.get( "directory.synced" ).replace( "{when}" , () => Dom.ago( new Date( data.synced_at ) ) )
      : I18n.get( "directory.never_synced" ) );

    const query = this.query();
    const people = data.users.filter( ( user ) => !this.quiet( user ) );
    const appAccounts = data.apps.flatMap( ( app ) => app.accounts ).filter( ( account ) => !this.quiet( account ) );
    this.renderStats( [
      { icon: "bi-door-open" , value: people.length , label: "directory.stat_portal" },
      { icon: "bi-grid" , value: data.apps.length , label: "directory.stat_apps" },
      { icon: "bi-person-badge" , value: appAccounts.length , label: "directory.stat_app_accounts" },
      { icon: "bi-question-circle" , value: appAccounts.filter( ( account ) => !account.person ).length , label: "directory.stat_unplaced" },
    ] );

    const portal = this.visible( data.users , query );
    Dom.text( Dom.get( "directory-portal-count" ) , this.count( people.length ) );
    Dom.swap( Dom.get( "directory-portal-list" ) , ...this.rows( portal , query , null ) );

    const apps = data.apps.map( ( app ) => ( { app: app , shown: this.visible( app.accounts , query ) } ) )
      .filter( ( entry ) => !query || entry.shown.length > 0 );
    Dom.swap( Dom.get( "directory-apps" ) , ...( apps.length
      ? apps.map( ( entry ) => this.appCard( entry.app , entry.shown , query ) )
      : [ Dom.el( "p" , { class: "text-body-secondary" , text: I18n.get( query ? "directory.none_match" : "directory.no_apps" ) } ) ] ) );
  },

  renderStats( stats ) {
    Dom.swap( Dom.get( "directory-stats" ) , ...stats.map( ( stat ) => Dom.el( "div" , { class: "directory-stat" , children: [
      Dom.el( "i" , { class: "bi " + stat.icon , attrs: { "aria-hidden": "true" } } ),
      Dom.el( "div" , { children: [
        Dom.el( "div" , { class: "directory-stat-value" , text: String( stat.value ) } ),
        Dom.el( "div" , { class: "directory-stat-label" , text: I18n.get( stat.label ) } ),
      ] } ),
    ] } ) ) );
  },

  count( number ) {
    return number === 1 ? I18n.get( "directory.accounts_one" ) : I18n.get( "directory.accounts_count" ).replace( "{count}" , String( number ) );
  },

  // app is the app the accounts are on, null for the portal's own.
  rows( accounts , query , app ) {
    if ( !accounts.length ) {
      return [ Dom.el( "li" , { class: "directory-none" , text: I18n.get( query ? "directory.none_match" : "directory.none_here" ) } ) ];
    }
    return accounts.map( ( account ) => this.row( account , app ) );
  },

  row( account , app ) {
    const name = account.display_name || "#" + account.remote_user_id;
    const off = account.disabled || account.expired;
    const subtitle = [];
    if ( account.username ) subtitle.push( Dom.el( "span" , { text: account.username } ) );
    if ( app && account.person ) {
      subtitle.push( Dom.el( "span" , {
        class: "directory-person",
        attrs: { title: I18n.get( "directory.person_title" ).replace( "{name}" , () => account.person ) },
        children: [ Dom.el( "i" , { class: "bi bi-link-45deg" , attrs: { "aria-hidden": "true" } } ) , Dom.el( "span" , { text: account.person } ) ],
      } ) );
    }
    return Dom.el( "li" , { class: "directory-row" + ( off ? " is-off" : "" ) , children: [
      this.avatar( name ),
      Dom.el( "div" , { class: "directory-row-main min-w-0" , children: [
        Dom.el( "div" , { class: "directory-row-name text-truncate" , text: name } ),
        subtitle.length ? Dom.el( "div" , { class: "directory-row-sub" , children: subtitle } ) : null,
      ].filter( Boolean ) } ),
      Dom.el( "div" , { class: "directory-row-tags" , children: [
        Dom.el( "span" , { class: "directory-role directory-role-" + this.roleTone( account ) , text: this.roleText( account ) } ),
        account.expired ? Dom.el( "span" , { class: "directory-state is-expired" , text: I18n.get( "directory.expired" ) } )
          : account.disabled ? Dom.el( "span" , { class: "directory-state is-off" , text: I18n.get( "directory.off" ) } ) : null,
      ].filter( Boolean ) } ),
      this.mayLogIn( app , account ) ? Dom.el( "button" , {
        class: "btn btn-sm btn-outline-primary directory-login",
        attrs: { type: "button" , title: I18n.get( app ? "directory.login_title" : "directory.login_portal_title" )
          .replace( /\{app\}/g , () => ( app ? app.project_name : "" ) ).replace( /\{name\}/g , () => name ) },
        children: [
          Dom.el( "i" , { class: "bi bi-box-arrow-in-right me-1" , attrs: { "aria-hidden": "true" } } ),
          Dom.el( "span" , { text: I18n.get( "directory.login_button" ) } ),
        ],
        on: { click: () => this.signIn( app , account , name ) },
      } ) : null,
    ].filter( Boolean ) } );
  },

  // An account the portal can sign in as: a person's, not switched off, and
  // for an app account, on an app whose key works.
  mayLogIn( app , account ) {
    if ( account.disabled || account.expired || account.kind === "service" ) return false;
    return app ? app.key_status === "ok" && !account.portal : account.kind !== "owner";
  },

  // Initials on a color picked from the name, so the same name always gets it.
  avatar( name ) {
    const words = name.replace( /^#/ , "" ).split( /\s+/ ).filter( Boolean );
    const initials = ( words.length > 1 ? words[ 0 ][ 0 ] + words[ words.length - 1 ][ 0 ] : ( words[ 0 ] || "?" ).slice( 0 , 2 ) ).toUpperCase();
    let hue = 0;
    for ( const letter of name ) hue = ( hue * 31 + letter.charCodeAt( 0 ) ) % 360;
    const node = Dom.el( "span" , { class: "directory-avatar" , attrs: { "aria-hidden": "true" } , text: initials } );
    node.style.setProperty( "--avatar-hue" , String( hue ) );
    return node;
  },

  roleText( account ) {
    if ( account.owner ) return I18n.get( "directory.owner" );
    if ( account.kind === "service" || account.portal ) return I18n.get( "directory.service" );
    return I18n.get( "directory.role_" + account.role ) || account.role || "";
  },

  roleTone( account ) {
    if ( account.owner ) return "owner";
    if ( account.kind === "service" || account.portal ) return "service";
    if ( account.role === "instance_admin" || account.role === "admin" ) return "admin";
    return "user";
  },

  appCard( app , shown , query ) {
    const icon = Dom.el( "span" , { class: "directory-app-icon" , children: [
      Dom.el( "i" , { class: "bi bi-" + ( /^[a-z0-9-]+$/.test( app.icon || "" ) ? app.icon : "app-indicator" ) , attrs: { "aria-hidden": "true" } } ),
    ] } );
    if ( /^#[0-9a-fA-F]{6}$/.test( app.color || "" ) ) icon.style.setProperty( "--project-color" , app.color );
    const people = app.accounts.filter( ( account ) => !this.quiet( account ) ).length;
    const problem = app.key_status && app.key_status !== "ok";
    return Dom.el( "section" , { class: "card directory-app" , children: [ Dom.el( "div" , { class: "card-body" , children: [
      Dom.el( "div" , { class: "directory-card-head" , children: [
        icon,
        Dom.el( "div" , { class: "min-w-0 flex-grow-1" , children: [
          Dom.el( "h3" , { class: "h6 mb-0 text-truncate" , text: app.project_name } ),
          Dom.el( "div" , { class: "small text-body-secondary" , text: this.count( people ) } ),
        ] } ),
        problem ? Dom.el( "span" , { class: "directory-state is-expired" , children: [
          Dom.el( "i" , { class: "bi bi-exclamation-triangle me-1" , attrs: { "aria-hidden": "true" } } ),
          Dom.el( "span" , { text: I18n.get( "directory.key_problem" ) } ),
        ] } ) : null,
      ].filter( Boolean ) } ),
      Dom.el( "ul" , { class: "directory-list" , children: this.rows( shown , query , app ) } ),
    ] } ) ] } );
  },
};
