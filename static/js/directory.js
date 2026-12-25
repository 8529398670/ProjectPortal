// The Directory screen: who is in each instance. The owner's control session
// only (the server answers anyone else with a 404). Instances.init calls
// Directory.init for that session.
//
// One instance at a time: its own accounts, its people, and each app's
// accounts from that instance's last people-sync
// (GET /api/owner/instances/{iid}/directory). Two views of it: a grid with a
// row per person and a column per app, and the older cards, one per app.
// Every account has the same menu in both: log in as it, copy a login link,
// its devices and API keys, and the changes the instance's key for that app
// may make (role, expiry, switch off, sign out everywhere, delete), plus which
// person it belongs to. In the grid, Show gaps puts a + where a person has no
// account on an app, which makes one and copies its login link.
//
// Refresh now runs that instance's people-sync in the background and polls
// until it is done. Switched-off, expired and service accounts are hidden
// until the switch shows them; the search narrows everything at once.
const Directory = {
  storageKey: "directory-instance",
  viewKey: "directory-view",
  instances: [],
  iid: null,
  data: null,
  // Each load's number, so an older answer arriving late is dropped.
  loading: 0,
  // The pending poll while a refresh runs.
  pollTimer: null,
  // The grid's order: name (people first, then unplaced) or last active.
  sort: { key: "name" , dir: 1 },
  idleDays: 90,
  portalKey: "directory-portal",

  init() {
    Dom.show( Dom.get( "directory-panel" ) , true );
    this.iid = sessionStorage.getItem( this.storageKey );
    Dom.typed( Dom.get( "directory-search" ) , () => this.render() , 150 );
    [ "directory-show-off" , "directory-idle" , "directory-gaps" ].forEach( ( id ) => {
      Dom.get( id ).addEventListener( "change" , () => this.render() );
    } );
    const view = localStorage.getItem( this.viewKey ) === "cards" ? "cards" : "grid";
    Dom.get( "directory-view-" + view ).checked = true;
    Dom.all( "input[name='directory-view']" ).forEach( ( input ) => input.addEventListener( "change" , () => {
      localStorage.setItem( this.viewKey , this.view() );
      this.render();
    } ) );
    Dom.get( "directory-refresh" ).addEventListener( "click" , () => this.refresh() );
    const portal = Dom.get( "directory-portal" );
    portal.open = localStorage.getItem( this.portalKey ) === "open";
    portal.addEventListener( "toggle" , () => {
      if ( !this.query() ) localStorage.setItem( this.portalKey , portal.open ? "open" : "closed" );
    } );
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

  // --- one account ----------------------------------------------------------
  //
  // An entry is { app , account }: app is null for one of the instance's own
  // accounts, whose id is account.id rather than account.remote_user_id.

  entryName( entry ) {
    return entry.account.display_name || "#" + this.entryId( entry );
  },

  entryId( entry ) {
    return entry.app ? entry.account.remote_user_id : entry.account.id;
  },

  entryProject( entry ) {
    return entry.app ? entry.app.project_id : 0;
  },

  entryApp( entry ) {
    return entry.app ? entry.app.project_name : I18n.get( "directory.col_portal" );
  },

  // A string from language.yaml with the entry's names put in.
  say( key , entry , extra ) {
    const values = Object.assign( { name: entry ? this.entryName( entry ) : "" , app: entry ? this.entryApp( entry ) : "" } , extra || {} );
    return I18n.get( key ).replace( /\{(\w+)\}/g , ( whole , field ) => ( field in values ? String( values[ field ] ) : whole ) );
  },

  // An account the portal can sign in as: a person's, not switched off, and
  // for an app account, on an app whose key works.
  mayLogIn( app , account ) {
    if ( account.disabled || account.expired || account.kind === "service" ) return false;
    return app ? app.key_status === "ok" && !account.portal : account.kind !== "owner";
  },

  // An app account the portal's key may change: not the app's owner, not a
  // service account, on an app whose key works.
  mayChange( entry ) {
    const account = entry.account;
    return Boolean( entry.app ) && entry.app.key_status === "ok" && !account.owner && !account.portal && account.kind !== "service";
  },

  async loginLink( entry ) {
    const answer = entry.app
      ? await Api.signInAsAccount( this.iid , entry.app.project_id , entry.account.remote_user_id )
      : await Api.signInAsPortalUser( this.iid , entry.account.id );
    // A portal account's link is a path here: made whole first.
    return new URL( answer.login_url , window.location.href ).href;
  },

  // The tab is opened before the await, or the browser takes it for a popup.
  async signIn( entry ) {
    const tab = window.open( "about:blank" , "_blank" );
    try {
      const url = await this.loginLink( entry );
      if ( tab ) {
        tab.opener = null;
        tab.location.href = url;
      } else {
        window.location.assign( url );
      }
    } catch ( error ) {
      if ( tab ) tab.close();
      App.showError( error.message );
    }
  },

  // The clipboard may refuse a write that comes long after the click (Safari
  // does); then the toast's Copy is a fresh click that it takes.
  async copy( url ) {
    try {
      await navigator.clipboard.writeText( url );
      Dom.toast( I18n.get( "directory.link_copied" ) , "ok" );
    } catch ( error ) {
      Dom.toast( I18n.get( "directory.link_ready" ) , "ok" , {
        text: I18n.get( "ui.copy" ),
        run: () => navigator.clipboard.writeText( url ).then(
          () => Dom.toast( I18n.get( "ui.copied" ) , "ok" ),
          ( copyError ) => App.showError( copyError.message ) ),
      } );
    }
  },

  async copyLink( entry ) {
    try {
      await this.copy( await this.loginLink( entry ) );
    } catch ( error ) {
      App.showError( error.message );
    }
  },

  // Runs one change, says it worked, and reads the directory again.
  async act( work , message ) {
    try {
      await work();
    } catch ( error ) {
      App.showError( error.message );
      return;
    }
    if ( message ) Dom.toast( message , "ok" );
    try {
      await this.fetch();
    } catch ( error ) {
      App.showError( error.message );
    }
  },

  // Every change asks first; only logging in and login links do not.
  async setRole( entry , role ) {
    const roleName = I18n.get( "directory.role_" + role ) || role;
    if ( !( await Dom.confirm( this.say( "directory.role_confirm" , entry , { role: roleName } ) ) ) ) return;
    const where = [ this.iid , entry.app.project_id , entry.account.remote_user_id ];
    return this.act( () => Api.setDirectoryRole( ...where , role ) ,
      this.say( "directory.role_changed" , entry , { role: I18n.get( "directory.role_" + role ) || role } ) );
  },

  async switchOff( entry , off ) {
    if ( !( await Dom.confirm( this.say( off ? "directory.off_confirm" : "directory.on_confirm" , entry ) ) ) ) return;
    return this.act( () => Api.setDirectoryDisabled( this.iid , entry.app.project_id , entry.account.remote_user_id , off ) ,
      this.say( off ? "directory.switched_off" : "directory.switched_on" , entry ) );
  },

  async revoke( entry ) {
    if ( !( await Dom.confirm( this.say( "directory.revoke_confirm" , entry ) ) ) ) return;
    return this.act( () => Api.revokeDirectoryAccess( this.iid , entry.app.project_id , entry.account.remote_user_id ) ,
      this.say( "directory.revoked" , entry ) );
  },

  async remove( entry ) {
    if ( !( await Dom.confirm( this.say( "directory.delete_confirm" , entry ) ) ) ) return;
    return this.act( () => Api.deleteDirectoryAccount( this.iid , entry.app.project_id , entry.account.remote_user_id ) ,
      this.say( "directory.deleted" , entry ) );
  },

  async expiry( entry ) {
    const options = [ 0 , 7 , 30 , 90 , 365 ].map( ( days ) => ( {
      value: String( days ),
      label: days ? I18n.get( "directory.expiry_days" ).replace( "{count}" , String( days ) ) : I18n.get( "directory.expiry_never" ),
    } ) );
    // The form only collects the choice; the change waits for the confirm.
    const chosen = await Dom.form( {
      title: this.say( "directory.expiry_title" , entry ),
      submit: I18n.get( "directory.expiry_save" ),
      fields: [ { name: "days" , label: I18n.get( "directory.expiry_field" ) , type: "select" , options: options , value: "0" } ],
      save: ( values ) => values,
    } );
    if ( !chosen ) return;
    const days = Number( chosen.days );
    const question = days ? this.say( "directory.expiry_confirm_days" , entry , { count: days } ) : this.say( "directory.expiry_confirm_never" , entry );
    if ( !( await Dom.confirm( question ) ) ) return;
    await this.act( () => Api.setDirectoryExpiry( this.iid , entry.app.project_id , entry.account.remote_user_id , days ) ,
      this.say( "directory.expiry_set" , entry ) );
  },

  // The account here, its accounts in the apps still called the same, and
  // the person they are linked to. The dialog stays open on a refusal.
  async rename( entry ) {
    const iid = this.iid;
    const id = entry.account.id;
    const previous = entry.account.display_name;
    let value = previous;
    const change = async ( name , expect ) => {
      const reply = await Api.renamePortalAccount( iid , id , name , expect );
      App.showRenameFailures( reply );
      return reply;
    };
    const again = async ( name , expect ) => {
      await change( name , expect );
      await this.fetch();
    };
    const reply = await Dom.form( {
      title: this.say( "directory.rename_title" , entry ),
      submit: I18n.get( "directory.rename_save" ),
      fields: [ { name: "name" , label: I18n.get( "directory.rename_field" ) , maxLength: 80 , value: previous , help: I18n.get( "directory.rename_help" ) } ],
      save: async ( values ) => {
        value = ( values.name || "" ).trim();
        return value === previous ? false : change( value , previous );
      },
    } );
    if ( !reply ) return;
    Undo.record( {
      label: App.renameLabel( reply ),
      toast: true,
      undo: () => again( previous , value ),
      redo: () => again( value , previous ),
    } );
    try {
      await this.fetch();
    } catch ( error ) {
      App.showError( error.message );
    }
  },

  async place( entry ) {
    const people = ( this.data.people || [] ).map( ( person ) => ( { value: String( person.id ) , label: person.display_name } ) );
    people.push( { value: "new" , label: I18n.get( "directory.place_new" ) } );
    const current = entry.account.person_id ? String( entry.account.person_id ) : people[ 0 ].value;
    const chosen = await Dom.form( {
      title: this.say( "directory.place_title" , entry ),
      submit: I18n.get( "directory.place_save" ),
      fields: [
        { name: "person" , label: I18n.get( "directory.place_person" ) , type: "select" , options: people , value: current },
        { name: "name" , label: I18n.get( "directory.place_new_name" ) , maxLength: 80 , value: this.entryName( entry ) , help: I18n.get( "directory.place_new_help" ) },
      ],
      save: ( values ) => values,
    } );
    if ( !chosen ) return;
    const fresh = chosen.person === "new";
    const pick = people.find( ( option ) => option.value === chosen.person );
    const personName = fresh ? ( chosen.name || "" ).trim() || this.entryName( entry ) : ( pick ? pick.label : "" );
    if ( !( await Dom.confirm( this.say( fresh ? "directory.place_confirm_new" : "directory.place_confirm" , entry , { person: personName } ) ) ) ) return;
    let placed = null;
    await this.act( async () => {
      placed = await Api.placeDirectoryAccount( this.iid , this.entryProject( entry ) , this.entryId( entry ) ,
        fresh ? 0 : Number( chosen.person ) , chosen.name );
    } , this.say( "directory.placed" , entry , { person: personName } ) );
    return placed;
  },

  // A new account on app for person, then its login link to hand them.
  async add( person , app ) {
    const roles = [ "user" , "admin" ].concat( app.can && app.can.viewer ? [ "viewer" ] : [] )
      .map( ( role ) => ( { value: role , label: I18n.get( "directory.role_" + role ) } ) );
    const names = { person: person.display_name , app: app.project_name };
    const chosen = await Dom.form( {
      title: this.say( "directory.add_title" , null , names ),
      submit: I18n.get( "directory.add_save" ),
      fields: [ { name: "role" , label: I18n.get( "directory.add_role" ) , type: "select" , options: roles , value: "user" } ],
      save: ( values ) => values,
    } );
    if ( !chosen ) return;
    const roleName = I18n.get( "directory.role_" + chosen.role ) || chosen.role;
    if ( !( await Dom.confirm( this.say( "directory.add_confirm" , null , Object.assign( { role: roleName } , names ) ) ) ) ) return;
    let made = null;
    await this.act( async () => {
      made = await Api.createDirectoryAccount( this.iid , app.project_id , person.id , chosen.role );
    } , this.say( "directory.added" , null , names ) );
    if ( made && made.login_url ) await this.copy( made.login_url );
  },

  // --- the devices and keys dialog ----------------------------------------

  showInfo( title , items ) {
    Dom.text( Dom.get( "directory-info-title" ) , title );
    Dom.swap( Dom.get( "directory-info-list" ) , ...items );
    bootstrap.Modal.getOrCreateInstance( Dom.get( "directory-info-modal" ) ).show();
  },

  infoRow( name , sub , tags ) {
    return Dom.el( "li" , { class: "directory-row" , children: [
      Dom.el( "div" , { class: "directory-row-main min-w-0" , children: [
        Dom.el( "div" , { class: "directory-row-name text-truncate" , text: name } ),
        sub.length ? Dom.el( "div" , { class: "directory-row-sub" , children: sub } ) : null,
      ].filter( Boolean ) } ),
      tags.length ? Dom.el( "div" , { class: "directory-row-tags" , children: tags } ) : null,
    ].filter( Boolean ) } );
  },

  devices( entry ) {
    const account = entry.account;
    const listed = !entry.app || account.devices_listed;
    const devices = ( account.devices || [] ).slice().sort( ( a , b ) => this.seenOf( b ) - this.seenOf( a ) );
    const none = ( key ) => [ Dom.el( "li" , { class: "directory-none" , text: I18n.get( key ) } ) ];
    this.showInfo( this.say( "directory.devices_title" , entry ) , !listed ? none( "directory.devices_unknown" )
      : !devices.length ? none( "directory.devices_none" )
        : devices.map( ( device ) => {
          const sub = [];
          if ( device.ip ) sub.push( Dom.el( "span" , { text: device.ip } ) );
          const seen = this.seenOf( device );
          if ( seen ) sub.push( Dom.el( "span" , { text: I18n.get( "directory.device_seen" ).replace( "{when}" , () => Dom.ago( new Date( seen ) ) ) } ) );
          return this.infoRow( device.label || device.user_agent || I18n.get( "directory.device_unnamed" ) , sub , [] );
        } ) );
  },

  seenOf( device ) {
    return Math.max( Date.parse( device.created_at || "" ) || 0 , Date.parse( device.last_seen_at || "" ) || 0 );
  },

  async keys( entry ) {
    const where = [ this.iid , entry.app.project_id , entry.account.remote_user_id ];
    let answer;
    try {
      answer = await Api.directoryKeys( ...where );
    } catch ( error ) {
      App.showError( error.message );
      return;
    }
    const keys = answer.keys || [];
    this.showInfo( this.say( "directory.keys_title" , entry ) , !keys.length
      ? [ Dom.el( "li" , { class: "directory-none" , text: I18n.get( "directory.keys_none" ) } ) ]
      : keys.map( ( key ) => {
        const sub = [ Dom.el( "span" , { text: key.last_used_at
          ? I18n.get( "directory.key_used" ).replace( "{when}" , () => Dom.ago( new Date( key.last_used_at ) ) )
          : I18n.get( "directory.key_unused" ) } ) ];
        const tags = [ Dom.el( "span" , { class: "directory-role directory-role-" + ( key.role === "admin" ? "admin" : "user" ) , text: I18n.get( "directory.role_" + key.role ) || key.role } ) ];
        if ( key.revoked ) tags.push( Dom.el( "span" , { class: "directory-state is-off" , text: I18n.get( "directory.key_revoked_state" ) } ) );
        else if ( key.expired ) tags.push( Dom.el( "span" , { class: "directory-state is-expired" , text: I18n.get( "directory.key_expired" ) } ) );
        else {
          tags.push( Dom.el( "button" , {
            class: "btn btn-sm btn-outline-danger directory-login",
            attrs: { type: "button" },
            text: I18n.get( "directory.key_revoke" ),
            on: { click: async () => {
              if ( !( await Dom.confirm( I18n.get( "directory.key_revoke_confirm" ).replace( "{key}" , () => key.name ) ) ) ) return;
              try {
                await Api.revokeDirectoryKey( ...where , key.id );
                Dom.toast( I18n.get( "directory.key_revoked" ) , "ok" );
                await this.keys( entry );
              } catch ( error ) {
                App.showError( error.message );
              }
            } },
          } ) );
        }
        return this.infoRow( key.name , sub , tags );
      } ) );
  },

  // --- the menu ---------------------------------------------------------------

  // Fixed, so the menu escapes the grid's scroll box, and kept on screen by
  // the window rather than by that box: measured against the box (Popper's
  // default), a tall menu was flipped or pushed sideways to fit inside it.
  menuPopper( defaults ) {
    const edge = { boundary: document.documentElement , rootBoundary: "viewport" , padding: 8 };
    const modifiers = defaults.modifiers.filter( ( m ) => m.name !== "preventOverflow" && m.name !== "flip" );
    return Object.assign( {} , defaults , {
      strategy: "fixed",
      modifiers: modifiers.concat( [
        { name: "preventOverflow" , options: Object.assign( { altAxis: true } , edge ) },
        { name: "flip" , options: Object.assign( { fallbackPlacements: [ "top-start" , "bottom-end" , "top-end" ] } , edge ) },
      ] ),
    } );
  },

  // A toggle with its menu beside it, filled in each time it opens, so it is
  // never stale and a grid of hundreds of chips builds no items up front.
  withMenu( toggle , entry , build ) {
    const list = Dom.el( "ul" , { class: "dropdown-menu directory-menu" } );
    const holder = Dom.el( "span" , { class: "dropdown d-inline-block" , children: [ toggle , list ] } );
    toggle.setAttribute( "aria-expanded" , "false" );
    toggle.setAttribute( "aria-haspopup" , "true" );
    toggle.setAttribute( "data-no-track" , "" );
    // Made here, not on the first click: Bootstrap's click handler listens on
    // the document in the capture phase, so it runs before any listener on the
    // toggle and would open a default, empty menu first.
    toggle.setAttribute( "data-bs-toggle" , "dropdown" );
    const menu = new bootstrap.Dropdown( toggle , { popperConfig: Directory.menuPopper } );
    toggle.addEventListener( "show.bs.dropdown" , () => Dom.swap( list , ...( build ? build() : this.menuItems( entry ) ) ) );
    // Closed before the item's own click: see Dom.rowMenu.
    list.addEventListener( "click" , ( event ) => {
      if ( !event.target.closest( "button" ) ) return;
      menu.hide();
      toggle.focus( { preventScroll: true } );
    } , true );
    return holder;
  },

  menuItems( entry ) {
    const account = entry.account;
    const app = entry.app;
    const item = ( icon , key , run , options ) => {
      const settings = options || {};
      const button = Dom.el( "button" , {
        class: "dropdown-item" + ( settings.danger ? " text-danger" : "" ),
        attrs: { type: "button" },
        children: [
          Dom.el( "i" , { class: "bi bi-" + icon + " me-2" , attrs: { "aria-hidden": "true" } } ),
          Dom.el( "span" , { text: I18n.get( key ) } ),
        ],
        on: { click: run },
      } );
      if ( settings.current ) {
        button.classList.add( "active" );
        button.setAttribute( "aria-current" , "true" );
      }
      return Dom.el( "li" , { children: [ button ] } );
    };
    const divider = () => Dom.el( "li" , { children: [ Dom.el( "hr" , { class: "dropdown-divider" } ) ] } );
    const header = ( text ) => Dom.el( "li" , { children: [ Dom.el( "h6" , { class: "dropdown-header text-truncate" , text: text } ) ] } );

    const items = [ header( this.entryName( entry ) + " · " + this.entryApp( entry ) ) ];
    if ( this.mayLogIn( app , account ) ) {
      items.push( item( "box-arrow-in-right" , "directory.menu_login" , () => this.signIn( entry ) ) );
      items.push( item( "link-45deg" , "directory.menu_copy_link" , () => this.copyLink( entry ) ) );
    }
    if ( account.kind !== "service" && !account.portal ) items.push( item( "laptop" , "directory.menu_devices" , () => this.devices( entry ) ) );
    if ( !app && account.kind !== "owner" && account.kind !== "service" ) items.push( item( "pencil" , "directory.menu_rename" , () => this.rename( entry ) ) );
    const changes = this.mayChange( entry );
    if ( changes && app.can && app.can.keys ) items.push( item( "key" , "directory.menu_keys" , () => this.keys( entry ) ) );
    if ( changes ) {
      items.push( divider() , header( I18n.get( "directory.menu_role" ) ) );
      [ "admin" , "user" ].concat( app.can && app.can.viewer ? [ "viewer" ] : [] ).forEach( ( role ) => {
        const current = account.role === role;
        items.push( item( current ? "check2" : "dot" , "directory.role_" + role , current ? () => null : () => this.setRole( entry , role ) , { current: current } ) );
      } );
      items.push( divider() );
      if ( app.can && app.can.expiry ) items.push( item( "hourglass-split" , "directory.menu_expiry" , () => this.expiry( entry ) ) );
      items.push( account.disabled
        ? item( "toggle-on" , "directory.menu_on" , () => this.switchOff( entry , false ) )
        : item( "toggle-off" , "directory.menu_off" , () => this.switchOff( entry , true ) ) );
      items.push( item( "door-closed" , "directory.menu_revoke" , () => this.revoke( entry ) ) );
    }
    if ( account.kind !== "service" && !account.portal && account.kind !== "owner" ) {
      items.push( divider() , item( "person-plus" , account.person_id ? "directory.menu_move" : "directory.menu_place" , () => this.place( entry ) ) );
    }
    if ( this.mayMovePerson( entry ) ) {
      items.push( divider() , item( "box-arrow-right" , "directory.menu_move_instance" , () => this.movePerson( entry ) ) );
    }
    if ( this.mayMoveAccount( entry ) ) {
      items.push( divider() , item( "box-arrow-right" , "directory.menu_move_instance" , () => this.moveAccount( entry ) ) );
    }
    if ( changes ) items.push( divider() , item( "trash" , "directory.menu_delete" , () => this.remove( entry ) , { danger: true } ) );
    return items;
  },

  // --- moving to another instance --------------------------------------------
  //
  // One app or one portal account at a time, through the same route as the
  // Groups screen's Move (POST /api/owner/groups/{iid}/move): a dry run first,
  // its plan confirmed, then the move. A person moved gets a one-use login link
  // in the other instance, shown here to hand over.

  moveTargets() {
    return this.instances
      .filter( ( instance ) => instance.iid !== this.iid )
      .map( ( instance ) => ( { value: instance.iid , label: instance.name } ) );
  },

  // A portal account other than the owner seat or a service account. The
  // server refuses the instance's last admin with its reason.
  mayMovePerson( entry ) {
    const account = entry.account;
    return !entry.app && account.kind !== "owner" && account.kind !== "service" && this.moveTargets().length > 0;
  },

  // One app account, with what it made in the app, into the same app in
  // another instance (POST .../accounts/{remote_user_id}/move): a dry run,
  // its parts confirmed, then the move. The server picks the app's own move
  // (one container) or a relay between two.
  mayMoveAccount( entry ) {
    return this.mayChange( entry ) && entry.account.kind !== "owner" && this.moveTargets().length > 0;
  },

  async moveAccount( entry ) {
    const app = entry.app;
    const id = entry.account.remote_user_id;
    let choice = null;
    const plan = await Dom.form( {
      title: I18n.get( "directory.move_heading" ).replace( "{name}" , () => this.entryName( entry ) + " · " + this.entryApp( entry ) ),
      submit: I18n.get( "groups.move_check" ),
      fields: [
        { name: "to" , label: I18n.get( "groups.move_to_label" ) , type: "select" , options: this.moveTargets() ,
          help: this.say( "directory.move_account_help" , entry ) },
        { name: "clash" , label: I18n.get( "directory.move_clash_label" ) , type: "select" , value: "suffix" , options: [
          { value: "suffix" , label: I18n.get( "directory.move_clash_suffix" ) },
          { value: "merge" , label: I18n.get( "directory.move_clash_merge" ) },
          { value: "skip" , label: I18n.get( "directory.move_clash_skip" ) },
        ] },
      ],
      save: async ( values ) => {
        choice = values;
        return Api.moveDirectoryAccount( this.iid , app.project_id , id , values.to , values.clash , true );
      },
    } );
    if ( !plan || !choice ) return;
    const target = this.instances.find( ( instance ) => instance.iid === choice.to );
    if ( !( await Dom.confirm( this.movePlanText( entry , plan , target ? target.name : choice.to ) ) ) ) return;
    let moved;
    try {
      moved = await Api.moveDirectoryAccount( this.iid , app.project_id , id , choice.to , choice.clash , false );
    } catch ( error ) {
      App.showError( error.message );
      await this.reload();
      return;
    }
    const done = this.say( moved.source_deleted ? "directory.move_done" : "directory.move_done_kept" , entry , { group: target ? target.name : choice.to } );
    Dom.toast( done , moved.source_deleted ? "ok" : "warning" );
    await this.reload();
  },

  // What a dry run said, as one question.
  movePlanText( entry , plan , group ) {
    const lines = [ this.say( "directory.move_confirm" , entry , { group: group } ) ];
    if ( !plan.previewed ) lines.push( I18n.get( "directory.move_no_preview" ) );
    const moving = plan.parts.filter( ( part ) => part.imported || part.merged || part.skipped );
    moving.forEach( ( part ) => {
      let line = "• " + part.name + ": " + I18n.get( "directory.move_part" ).replace( "{count}" , String( part.imported ) );
      if ( part.merged ) line += ", " + I18n.get( "directory.move_part_merged" ).replace( "{count}" , String( part.merged ) );
      if ( part.skipped ) line += ", " + I18n.get( "directory.move_part_skipped" ).replace( "{count}" , String( part.skipped ) );
      lines.push( line );
    } );
    if ( plan.previewed && !moving.length ) lines.push( I18n.get( "directory.move_nothing" ) );
    if ( plan.not_transferred.length ) {
      lines.push( I18n.get( "directory.move_staying" ) );
      plan.not_transferred.forEach( ( part ) => lines.push( "• " + part.name + ": " + part.reason ) );
    }
    return lines.join( "\n" );
  },

  movePerson( entry ) {
    return this.move( this.entryName( entry ) , [] , [ entry.account.id ] );
  },

  moveApp( app ) {
    return this.move( app.project_name , [ app.project_id ] , [] );
  },

  // The menu on an app's column head or card head.
  appMenu( app , toggle ) {
    return this.withMenu( toggle , null , () => [ Dom.el( "li" , { children: [ Dom.el( "h6" , { class: "dropdown-header text-truncate" , text: app.project_name } ) ] } ),
      Dom.el( "li" , { children: [ Dom.el( "button" , {
        class: "dropdown-item",
        attrs: this.moveTargets().length ? { type: "button" } : { type: "button" , disabled: "" },
        children: [
          Dom.el( "i" , { class: "bi bi-box-arrow-right me-2" , attrs: { "aria-hidden": "true" } } ),
          Dom.el( "span" , { text: I18n.get( "directory.menu_move_instance" ) } ),
        ],
        on: { click: () => this.moveApp( app ) },
      } ) ] } ) ] );
  },

  appMenuToggle( app , extra ) {
    const label = I18n.get( "ui.more_actions" ).replace( "{name}" , () => app.project_name );
    return this.appMenu( app , Dom.el( "button" , {
      class: "btn btn-sm btn-outline-secondary directory-app-menu" + ( extra ? " " + extra : "" ),
      attrs: { type: "button" , title: label , "aria-label": label },
      children: [ Dom.el( "i" , { class: "bi bi-three-dots" , attrs: { "aria-hidden": "true" } } ) ],
    } ) );
  },

  async move( name , projectIDs , userIDs ) {
    const from = this.iid;
    let to = null;
    const plan = await Dom.form( {
      title: I18n.get( "directory.move_heading" ).replace( "{name}" , () => name ),
      submit: I18n.get( "groups.move_check" ),
      fields: [
        { name: "to" , label: I18n.get( "groups.move_to_label" ) , type: "select" , options: this.moveTargets() ,
          help: I18n.get( projectIDs.length ? "groups.move_apps_help" : "groups.move_people_help" ) },
      ],
      save: async ( values ) => {
        to = values.to;
        return Api.moveGroup( from , to , projectIDs , userIDs , true );
      },
    } );
    if ( !plan || !to ) return;
    if ( !( await Dom.confirm( Groups.planText( plan ) ) ) ) return;
    let moved;
    try {
      moved = await Api.moveGroup( from , to , projectIDs , userIDs , false );
    } catch ( error ) {
      App.showError( error.message );
      await this.reload();
      return;
    }
    const title = I18n.get( "groups.moved_notice" ).replace( "{name}" , () => moved.to_name ).replace( /:$/ , "" );
    if ( moved.links.length ) {
      this.showInfo( title , moved.links.map( ( link ) => {
        const url = new URL( link.login_path , window.location.href ).href;
        return this.infoRow( link.name , [ Dom.el( "span" , { class: "font-monospace text-break" , text: url } ) ] , [
          Dom.el( "button" , { class: "btn btn-sm btn-outline-secondary" , attrs: { type: "button" } , text: I18n.get( "ui.copy" ) , on: { click: () => this.copy( url ) } } ),
        ] );
      } ) );
    } else {
      Dom.toast( title + ": " + moved.apps.map( ( app ) => app.name ).join( ", " ) , "ok" );
    }
    await this.reload();
  },

  // After a move: the counts on the instance tabs and this instance's list.
  async reload() {
    try {
      await this.load();
    } catch ( error ) {
      App.showError( error.message );
    }
  },

  // --- what is shown -------------------------------------------------------

  view() {
    return Dom.get( "directory-view-cards" ).checked ? "cards" : "grid";
  },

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

  // Last seen, as a time, or 0 when never or unknown.
  lastSeen( account ) {
    return Date.parse( account.last_seen_at || "" ) || 0;
  },

  render() {
    const data = this.data;
    this.renderRefresh();
    const body = Dom.get( "directory-body" );
    const grid = Dom.get( "directory-grid-holder" );
    const empty = Dom.get( "directory-empty" );
    const cards = this.view() === "cards";
    Dom.show( Dom.get( "directory-gaps-holder" ) , !cards );
    if ( !data ) {
      Dom.show( body , false );
      Dom.show( grid , false );
      Dom.clear( Dom.get( "directory-stats" ) );
      Dom.text( Dom.get( "directory-synced" ) , "" );
      Dom.text( empty , I18n.get( "directory.no_instances" ) );
      Dom.show( empty , true );
      return;
    }
    Dom.show( body , cards );
    Dom.show( grid , !cards );
    Dom.show( empty , false );
    Dom.text( Dom.get( "directory-synced" ) , data.synced_at
      ? I18n.get( "directory.synced" ).replace( "{when}" , () => Dom.ago( new Date( data.synced_at ) ) )
      : I18n.get( "directory.never_synced" ) );

    const people = data.users.filter( ( user ) => !this.quiet( user ) );
    const appAccounts = data.apps.flatMap( ( app ) => app.accounts ).filter( ( account ) => !this.quiet( account ) );
    this.renderStats( [
      { icon: "bi-door-open" , value: people.length , label: "directory.stat_portal" },
      { icon: "bi-grid" , value: data.apps.length , label: "directory.stat_apps" },
      { icon: "bi-person-badge" , value: appAccounts.length , label: "directory.stat_app_accounts" },
      { icon: "bi-question-circle" , value: appAccounts.filter( ( account ) => !account.person ).length , label: "directory.stat_unplaced" },
    ] );
    if ( cards ) this.renderCards();
    else this.renderGrid();
  },

  // --- the grid --------------------------------------------------------------

  // One row per person, then one per account placed with nobody. A row's
  // cells map a column (0 for the portal, else the app's project id) to its
  // entries there.
  gridRows() {
    const data = this.data;
    const query = this.query();
    const showOff = this.showOff();
    const gaps = Dom.get( "directory-gaps" ).checked;
    const idleOnly = Dom.get( "directory-idle" ).checked;
    const idleBefore = Date.now() - this.idleDays * 86400000;
    const byPerson = new Map();
    const rows = [];
    ( data.people || [] ).forEach( ( person ) => {
      const row = { key: "p" + person.id , person: person , name: person.display_name , cells: new Map() };
      byPerson.set( person.id , row );
      rows.push( row );
    } );
    const add = ( entry ) => {
      if ( !showOff && this.quiet( entry.account ) ) return;
      let row = entry.account.person_id ? byPerson.get( entry.account.person_id ) : null;
      if ( !row ) {
        row = { key: "a" + this.entryProject( entry ) + ":" + this.entryId( entry ) , person: null , name: this.entryName( entry ) , cells: new Map() };
        rows.push( row );
      }
      const column = this.entryProject( entry );
      if ( !row.cells.has( column ) ) row.cells.set( column , [] );
      row.cells.get( column ).push( entry );
    };
    data.users.forEach( ( user ) => add( { app: null , account: user } ) );
    data.apps.forEach( ( app ) => app.accounts.forEach( ( account ) => add( { app: app , account: account } ) ) );

    return rows.filter( ( row ) => {
      const entries = [ ...row.cells.values() ].flat();
      row.seen = Math.max( 0 , ...entries.map( ( entry ) => this.lastSeen( entry.account ) ) );
      // Idle only where some account could say otherwise: an app that lists
      // no devices knows nothing either way.
      row.knows = entries.some( ( entry ) => !entry.app || entry.account.devices_listed );
      row.idle = row.knows && row.seen < idleBefore;
      if ( !entries.length && !( gaps || showOff ) ) return false;
      if ( idleOnly && !row.idle ) return false;
      if ( !query ) return true;
      return row.name.toLowerCase().includes( query ) || entries.some( ( entry ) => this.matches( entry.account , query ) );
    } ).sort( ( a , b ) => {
      if ( this.sort.key === "seen" ) {
        const order = ( b.seen - a.seen ) * this.sort.dir;
        if ( order ) return order;
      }
      if ( !a.person !== !b.person ) return a.person ? -1 : 1;
      return a.name.localeCompare( b.name , undefined , { sensitivity: "base" } ) * ( this.sort.key === "name" ? this.sort.dir : 1 );
    } );
  },

  sortButton( key , label ) {
    const on = this.sort.key === key;
    return Dom.el( "button" , {
      class: "directory-grid-sort",
      attrs: { type: "button" , "aria-pressed": on ? "true" : "false" },
      children: [
        Dom.el( "span" , { text: label } ),
        on ? Dom.el( "i" , { class: "bi ms-1 bi-chevron-" + ( this.sort.dir > 0 ? "up" : "down" ) , attrs: { "aria-hidden": "true" } } ) : null,
      ].filter( Boolean ),
      on: { click: () => {
        this.sort = on ? { key: key , dir: -this.sort.dir } : { key: key , dir: 1 };
        this.renderGrid();
      } },
    } );
  },

  appIcon( app ) {
    const icon = Dom.el( "span" , { class: "directory-app-icon" , children: [
      Dom.el( "i" , { class: "bi bi-" + ( /^[a-z0-9-]+$/.test( app.icon || "" ) ? app.icon : "app-indicator" ) , attrs: { "aria-hidden": "true" } } ),
    ] } );
    if ( /^#[0-9a-fA-F]{6}$/.test( app.color || "" ) ) icon.style.setProperty( "--project-color" , app.color );
    return icon;
  },

  renderGrid() {
    const data = this.data;
    const gaps = Dom.get( "directory-gaps" ).checked;
    const columnHead = ( icon , name , problem ) => Dom.el( "th" , { attrs: { scope: "col" , title: name } , children: [
      Dom.el( "div" , { class: "directory-col-head" , children: [
        icon,
        Dom.el( "span" , { class: "directory-col-name" , children: [
          problem ? Dom.el( "i" , { class: "bi bi-exclamation-triangle-fill directory-col-warn me-1" , attrs: { "aria-hidden": "true" , title: I18n.get( "directory.key_problem" ) } } ) : null,
          Dom.el( "span" , { text: name } ),
        ].filter( Boolean ) } ),
      ] } ),
    ] } );
    const portalIcon = Dom.el( "span" , { class: "directory-app-icon directory-portal-icon" , children: [
      Dom.el( "i" , { class: "bi bi-door-open" , attrs: { "aria-hidden": "true" } } ),
    ] } );
    Dom.swap( Dom.get( "directory-grid-head" ) , Dom.el( "tr" , { children: [
      Dom.el( "th" , { attrs: { scope: "col" } , children: [ this.sortButton( "name" , I18n.get( "directory.col_person" ) ) ] } ),
      columnHead( portalIcon , I18n.get( "directory.col_portal" ) , false ),
      ...data.apps.map( ( app ) => {
        const head = columnHead( this.appIcon( app ) , app.project_name , app.key_status && app.key_status !== "ok" );
        head.firstChild.appendChild( this.appMenuToggle( app , "directory-col-menu" ) );
        return head;
      } ),
      Dom.el( "th" , { attrs: { scope: "col" } , children: [ this.sortButton( "seen" , I18n.get( "directory.col_last_active" ) ) ] } ),
    ] } ) );

    const rows = this.gridRows();
    const columns = [ null , ...data.apps ];
    const body = Dom.get( "directory-grid-body" );
    if ( !rows.length ) {
      Dom.swap( body , Dom.el( "tr" , { children: [ Dom.el( "td" , {
        class: "directory-none",
        attrs: { colspan: String( columns.length + 2 ) },
        text: I18n.get( this.query() ? "directory.none_match" : "directory.none_here" ),
      } ) ] } ) );
      return;
    }
    Dom.swap( body , ...rows.map( ( row ) => Dom.el( "tr" , {
      class: row.person ? "" : "is-unplaced",
      attrs: { "data-key": row.key },
      children: [
        Dom.el( "th" , { attrs: { scope: "row" } , children: [ Dom.el( "div" , { class: "directory-grid-person" , children: [
          this.avatar( row.name ),
          Dom.el( "div" , { class: "min-w-0" , children: [
            Dom.el( "div" , { class: "directory-grid-person-name text-truncate" , text: row.name } ),
            row.person ? null : Dom.el( "div" , { class: "directory-grid-person-sub" , text: I18n.get( "directory.unplaced" ) } ),
          ].filter( Boolean ) } ),
        ] } ) ] } ),
        ...columns.map( ( app ) => this.gridCell( row , app , gaps ) ),
        Dom.el( "td" , { children: [ row.seen
          ? Dom.el( "span" , { class: "directory-seen" + ( row.idle ? " is-idle" : "" ) , children: [ Dom.when( new Date( row.seen ).toISOString() ) ] } )
          : Dom.el( "span" , { class: "directory-seen" + ( row.idle ? " is-idle" : "" ) , text: I18n.get( "directory.never_seen" ) } ) ] } ),
      ],
    } ) ) );
  },

  gridCell( row , app , gaps ) {
    const entries = row.cells.get( app ? app.project_id : 0 ) || [];
    if ( entries.length ) {
      return Dom.el( "td" , { children: [ Dom.el( "div" , { class: "directory-cell" , children: entries.map( ( entry ) => this.chip( entry ) ) } ) ] } );
    }
    if ( gaps && row.person && app && app.key_status === "ok" ) {
      const label = I18n.get( "directory.add_button" ).replace( "{person}" , () => row.person.display_name ).replace( "{app}" , () => app.project_name );
      return Dom.el( "td" , { children: [ Dom.el( "button" , {
        class: "directory-gap-add",
        attrs: { type: "button" , title: label , "aria-label": label },
        children: [ Dom.el( "i" , { class: "bi bi-plus" , attrs: { "aria-hidden": "true" } } ) ],
        on: { click: () => this.add( row.person , app ) },
      } ) ] } );
    }
    return Dom.el( "td" , { children: [ Dom.el( "span" , { class: "directory-empty-cell" , attrs: { "aria-hidden": "true" } , text: "·" } ) ] } );
  },

  // An account in a grid cell: its role, struck through when off, and its
  // menu on a click.
  chip( entry ) {
    const account = entry.account;
    const states = [ this.roleText( account ) ];
    if ( account.expired ) states.push( I18n.get( "directory.expired" ) );
    else if ( account.disabled ) states.push( I18n.get( "directory.off" ) );
    const title = this.entryName( entry ) + " · " + states.join( " · " );
    const toggle = Dom.el( "button" , {
      class: "directory-role directory-chip directory-role-" + this.roleTone( account ) + ( account.expired ? " is-expired" : account.disabled ? " is-off" : "" ),
      attrs: { type: "button" , title: title , "aria-label": this.say( "directory.menu_label" , entry ) + ": " + states.join( ", " ) },
      text: this.roleText( account ),
    } );
    return this.withMenu( toggle , entry );
  },

  // --- the cards -------------------------------------------------------------

  renderCards() {
    const data = this.data;
    const query = this.query();
    const people = data.users.filter( ( user ) => !this.quiet( user ) );
    const portal = this.visible( data.users , query );
    Dom.text( Dom.get( "directory-portal-count" ) , this.count( people.length ) );
    Dom.swap( Dom.get( "directory-portal-list" ) , ...this.rows( portal , query , null ) );
    // A search opens it when it finds someone there; clearing the search puts
    // back what the owner chose.
    Dom.get( "directory-portal" ).open = query ? portal.length > 0 : localStorage.getItem( this.portalKey ) === "open";

    const apps = data.apps.map( ( app ) => ( { app: app , shown: this.visible( app.accounts , query ) } ) )
      .filter( ( entry ) => !query || entry.shown.length > 0 );
    Dom.swap( Dom.get( "directory-apps" ) , ...( apps.length
      ? apps.map( ( entry ) => Dom.el( "div" , { class: "col" , children: [ this.appCard( entry.app , entry.shown , query ) ] } ) )
      : [ Dom.el( "p" , { class: "col-12 text-body-secondary" , text: I18n.get( query ? "directory.none_match" : "directory.no_apps" ) } ) ] ) );
  },

  renderStats( stats ) {
    Dom.swap( Dom.get( "directory-stats" ) , ...stats.map( ( stat ) => Dom.el( "div" , { class: "directory-stat" , children: [
      Dom.el( "i" , { class: "bi " + stat.icon , attrs: { "aria-hidden": "true" } } ),
      Dom.el( "div" , { children: [
        Dom.el( "span" , { class: "directory-stat-value" , text: String( stat.value ) } ),
        Dom.el( "span" , { class: "directory-stat-label" , text: I18n.get( stat.label ) } ),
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
    const entry = { app: app , account: account };
    const name = this.entryName( entry );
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
    if ( account.last_seen_at ) subtitle.push( Dom.el( "span" , { children: [ Dom.when( account.last_seen_at ) ] } ) );
    if ( account.expired ) subtitle.unshift( Dom.el( "span" , { class: "directory-state-text is-expired" , text: I18n.get( "directory.expired" ) } ) );
    else if ( account.disabled ) subtitle.unshift( Dom.el( "span" , { class: "directory-state-text" , text: I18n.get( "directory.off" ) } ) );
    const menuLabel = this.say( "directory.menu_label" , entry );
    return Dom.el( "li" , { class: "directory-row" + ( off ? " is-off" : "" ) , attrs: { "data-key": this.entryProject( entry ) + ":" + this.entryId( entry ) } , children: [
      this.avatar( name ),
      // Name, with what else is known on one line under it; every action,
      // logging in included, is in the menu.
      Dom.el( "div" , { class: "directory-row-main" , children: [
        Dom.el( "div" , { class: "directory-row-name" , attrs: { title: name } , text: name } ),
        subtitle.length ? Dom.el( "div" , { class: "directory-row-sub" , children: subtitle } ) : null,
      ].filter( Boolean ) } ),
      this.withMenu( Dom.el( "button" , {
        class: "btn btn-sm btn-outline-secondary directory-menu-toggle",
        attrs: { type: "button" , title: menuLabel , "aria-label": menuLabel },
        children: [ Dom.el( "i" , { class: "bi bi-three-dots" , attrs: { "aria-hidden": "true" } } ) ],
      } ) , entry ),
    ] } );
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
    const people = app.accounts.filter( ( account ) => !this.quiet( account ) ).length;
    const problem = app.key_status && app.key_status !== "ok";
    return Dom.el( "section" , { class: "card directory-app" , children: [ Dom.el( "div" , { class: "card-body" , children: [
      Dom.el( "div" , { class: "directory-card-head" , children: [
        this.appIcon( app ),
        Dom.el( "div" , { class: "min-w-0 flex-grow-1" , children: [
          Dom.el( "h3" , { class: "h6 mb-0 text-truncate" , text: app.project_name } ),
          Dom.el( "div" , { class: "small text-body-secondary" , text: this.count( people ) } ),
        ] } ),
        problem ? Dom.el( "span" , { class: "directory-state is-expired" , children: [
          Dom.el( "i" , { class: "bi bi-exclamation-triangle me-1" , attrs: { "aria-hidden": "true" } } ),
          Dom.el( "span" , { text: I18n.get( "directory.key_problem" ) } ),
        ] } ) : null,
        this.appMenuToggle( app , "directory-menu-toggle" ),
      ].filter( Boolean ) } ),
      Dom.el( "ul" , { class: "directory-list" , children: this.rows( shown , query , app ) } ),
    ] } ) ] } );
  },
};
