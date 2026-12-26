// Page logic for the account + admin screen this template ships with.
//
// Most projects will replace much of this file. What is worth keeping is the
// shape: load the language file, ask /api/me, then branch on
// authenticated/role. Do not keep a second client-side notion of "am I logged
// in" -- the server is the authority, and guessing is how the two drift apart.
// When the page needs to know again it asks again: see fresh.js, and the 401
// handling in api.js.
//
// New screens belong in their own file under /js/ with their own init(),
// rather than being appended here until this becomes the monolith the rest of
// the project is organised to avoid.

const App = {
  currentUser: null,

  // admin and instance_admin both have an admin's powers (spec INST-25).
  isAdminRole( role ) {
    return role === "admin" || role === "instance_admin";
  },

  isAdmin( me ) {
    return this.isAdminRole( me.role );
  },

  // The owner inside an instance (spec INST-21): signed in from the Instances
  // screen, with no password, PIN, two-factor or login link of its own.
  isSeat( me ) {
    return me.kind === "owner";
  },

  // Whether this page shows the instance's own admin screens: an admin,
  // inside an instance (control has none).
  inInstanceAdmin() {
    return Boolean( this.currentUser ) && this.isAdmin( this.currentUser ) && this.currentUser.scope !== "c";
  },

  // The ladder, as the server keeps it (spec INST-26): nobody acts on the
  // owner; only the owner on an instance admin; an instance admin or the
  // owner on an admin; any admin on a user or a viewer. The server checks
  // again; this only decides which buttons to offer.
  mayManage( user ) {
    const me = this.currentUser;
    if ( user.owner ) return false;
    if ( me.is_owner ) return true;
    if ( user.role === "instance_admin" ) return false;
    if ( user.role === "admin" ) return me.account_role === "instance_admin";
    return true;
  },

  // The roles the Users screen's picker offers: instance_admin is the
  // owner's to give.
  rolesOffered() {
    const roles = [ "user" , "viewer" , "admin" ];
    if ( this.currentUser.is_owner ) roles.push( "instance_admin" );
    return roles;
  },

  async init() {
    try {
      await I18n.load();
      I18n.apply();
      Shortcuts.init();
    } catch ( error ) {
      // Without the language file every label is blank, so say something in
      // the one place that can afford a hardcoded string.
      Dom.text( Dom.get( "error-banner-text" ) , "Could not load language file." );
      Dom.show( Dom.get( "error-copy-button" ) , false );
      Dom.show( Dom.get( "error-banner" ) , true );
    }

    Dom.all( "input[type=password]" ).forEach( ( input ) => Dom.revealable( input ) );
    // Not a plain #main link: a fragment would put a step in Back.
    Dom.get( "skip-link" ).addEventListener( "click" , ( event ) => {
      event.preventDefault();
      Dom.get( "main" ).focus();
    } );

    let me = { authenticated: false };
    try {
      me = await Api.me();
    } catch ( error ) {
      this.showError( I18n.get( "errors.network" ) );
    }

    this.currentUser = me.authenticated ? me : null;
    Dom.show( Dom.get( "main" ) , true );

    if ( this.loginCredential() !== "" ) {
      this.renderLoginConfirm( me );
      return;
    }
    if ( this.viewCredential() !== "" ) {
      await this.renderViewConfirm( me );
      return;
    }
    if ( Join.credential() !== "" ) {
      await Join.init( me );
      return;
    }
    if ( !me.authenticated ) {
      this.renderSignedOut();
      return;
    }
    await this.renderSignedIn( me );
  },

  renderSignedOut() {
    Dom.show( Dom.get( "signed-out" ) , true );
    // A failed login lands here on /signed-out/invalid rather than explaining
    // what was wrong with the link -- see routes/auth.go. A sign-in that took
    // too long is /signed-out/expired, a session that ended /signed-out/ended.
    const reason = this.signedOutReason();
    if ( reason === "invalid" ) {
      const banner = Dom.get( "invalid-link" );
      if ( I18n.get( "signed_out.invalid_link" ) !== "" ) Dom.show( banner , true );
    }
    if ( reason === "expired" ) {
      Dom.show( Dom.get( "sign-in-expired" ) , I18n.get( "signed_out.sign_in_expired" ) !== "" );
    }
    if ( reason === "ended" ) {
      Dom.show( Dom.get( "session-ended" ) , I18n.get( "signed_out.session_ended" ) !== "" );
    }
    Password.initLogin();
  },

  // A login link is /login/<credential>, and the server answers it with this
  // page. Nothing has been redeemed at that point.
  loginCredential() {
    const prefix = "/login/";
    const path = window.location.pathname;
    if ( path.indexOf( prefix ) !== 0 ) return "";
    try {
      return decodeURIComponent( path.slice( prefix.length ) ).replace( /\/+$/ , "" );
    } catch ( error ) {
      return "";
    }
  },

  // A view link is /view/<credential>: the same page, nothing spent yet.
  viewCredential() {
    const prefix = "/view/";
    const path = window.location.pathname;
    if ( path.indexOf( prefix ) !== 0 ) return "";
    try {
      return decodeURIComponent( path.slice( prefix.length ) ).replace( /\/+$/ , "" );
    } catch ( error ) {
      return "";
    }
  },

  // "ended" on /signed-out/ended, "" anywhere else.
  signedOutReason() {
    const match = /^\/signed-out\/([a-z]+)\/?$/.exec( window.location.pathname );
    return match ? match[ 1 ] : "";
  },

  // Opening a login link only shows this. The link is spent by the POST the
  // button sends, so a chat app's link preview or a mail scanner fetching the
  // URL cannot use it up, and someone already signed in is told they are
  // about to switch accounts rather than being switched silently.
  renderLoginConfirm( me ) {
    Dom.show( Dom.get( "login-confirm" ) , true );
    if ( me.authenticated ) {
      const warning = I18n.get( "login_confirm.switch_warning" );
      if ( warning !== "" ) {
        const box = Dom.get( "login-switch-warning" );
        Dom.text( box , warning.replace( "{name}" , me.display_name ) );
        Dom.show( box , true );
      }
    }

    const button = Dom.get( "login-confirm-button" );
    button.addEventListener( "click" , async () => {
      button.disabled = true;
      try {
        const result = await Api.login( this.loginCredential() );
        if ( result.two_factor ) {
          TwoFactor.ask( result.challenge );
          return;
        }
        // replace, not assign: the link should not stay in the back button.
        window.location.replace( "/" );
      } catch ( error ) {
        if ( error.status === 400 ) {
          window.location.replace( "/signed-out/invalid" );
          return;
        }
        // Anything else (rate limited, network) leaves the link unspent,
        // so let them try again.
        button.disabled = false;
        this.showError( error.message );
      }
    } );
  },

  // Opening a view link only shows this, for the same reason as a login link.
  // Someone already signed in is told that opening the view signs them out of
  // their own account, since the browser then holds only the viewing session.
  //
  // A link made with auto_open opens without the button: the page asks the
  // server first (auto), and a link without it answers 409, spending
  // nothing, so the question is shown after all. Someone signed in to their
  // own account here is always asked, so a link never signs them out of it
  // silently.
  async renderViewConfirm( me ) {
    if ( !me.authenticated || me.viewing ) {
      try {
        await Api.openView( this.viewCredential() , true );
        window.location.replace( "/" );
        return;
      } catch ( error ) {
        if ( error.status === 400 ) {
          window.location.replace( "/signed-out/invalid" );
          return;
        }
        // 409: the link wants the button. Anything else (rate limited,
        // network) spent nothing either, so the button can try again.
      }
    }
    Dom.show( Dom.get( "view-confirm" ) , true );
    // Someone already viewing has no account of their own here to lose.
    if ( me.authenticated && !me.viewing ) {
      const warning = I18n.get( "view_confirm.switch_warning" );
      if ( warning !== "" ) {
        const box = Dom.get( "view-switch-warning" );
        Dom.text( box , warning.replace( "{name}" , () => me.display_name ) );
        Dom.show( box , true );
      }
    }

    const button = Dom.get( "view-confirm-button" );
    button.addEventListener( "click" , async () => {
      button.disabled = true;
      try {
        await Api.openView( this.viewCredential() );
        // replace, not assign: the link should not stay in the back button.
        window.location.replace( "/" );
      } catch ( error ) {
        if ( error.status === 400 ) {
          window.location.replace( "/signed-out/invalid" );
          return;
        }
        // Anything else (rate limited, network) leaves the link unspent,
        // so let them try again.
        button.disabled = false;
        this.showError( error.message );
      }
    } );
  },

  // Says so on every screen, so nobody wonders why a change was refused and
  // the owner, whom the mode lets through, cannot leave it on by accident.
  showMaintenance( me ) {
    const banner = Dom.get( "maintenance-banner" );
    const on = me.maintenance === "read_only" || me.maintenance === "full";
    if ( on ) Dom.text( banner , I18n.get( "maintenance." + me.maintenance + "_banner" ) );
    Dom.show( banner , on );
  },

  // What the owner wants everyone to read. Dismissing it is remembered against
  // its text, so the next message shows up however the last one went.
  showAnnouncement( me ) {
    const text = me.announcement || "";
    let dismissed = "";
    try {
      dismissed = window.localStorage.getItem( "announcement-dismissed" ) || "";
    } catch ( error ) { /* storage blocked: it comes back on the next load */ }
    Dom.text( Dom.get( "announcement-text" ) , text );
    Dom.show( Dom.get( "announcement-banner" ) , text !== "" && text !== dismissed );
  },

  onDismissAnnouncement() {
    Dom.show( Dom.get( "announcement-banner" ) , false );
    try {
      window.localStorage.setItem( "announcement-dismissed" , Dom.get( "announcement-text" ).textContent );
    } catch ( error ) { /* storage blocked: it comes back on the next load */ }
  },

  async renderSignedIn( me ) {
    Dom.show( Dom.get( "app-loading" ) , true );
    Dom.show( Dom.get( "signed-in" ) , true );
    this.showMaintenance( me );
    this.showAnnouncement( me );
    Dom.get( "announcement-dismiss" ).addEventListener( "click" , () => this.onDismissAnnouncement() );
    Dom.show( Dom.get( "app-nav" ) , true );
    this.showViewOnly( me );
    this.showViewing( me );
    this.labelAccount();
    ThemeEditor.init( me );
    // The owner's control session is above every group: it has no projects
    // of its own and no apps to send a theme to (spec INST-8). It lands on
    // the Instances screen, where groups are made.
    const ownControl = me.scope === "c";
    if ( ownControl ) {
      Dom.get( "projects-panel" ).hidden = true;
      Dom.show( Dom.get( "theme-share" ) , false );
      Nav.fallback = "instances";
    } else {
      ThemeShare.init( me );
    }
    Shortcuts.signedIn( me );
    Dom.get( "display-name" ).value = me.display_name;

    Dom.onSubmit( Dom.get( "rename-form" ) , this.onRename.bind( this ) );
    Dom.get( "logout-button" ).addEventListener( "click" , this.onLogout.bind( this ) );
    Dom.show( Dom.get( "my-link-panel" ) , !this.isSeat( me ) );
    Dom.onPress( Dom.get( "my-link-button" ) , this.onMyLoginLink.bind( this ) );
    Dom.get( "my-link-cancel-button" ).addEventListener( "click" , this.onCancelMyLoginLink.bind( this ) );
    this.showMyLiveLink( me.login_link );
    Dom.get( "my-link-copy-button" ).addEventListener( "click" , () => Dom.copy( Dom.get( "my-link-value" ) ) );
    Qr.toggle( Dom.get( "my-link-qr-button" ) , Dom.get( "my-link-qr" ) , Dom.get( "my-link-value" ) );

    // Each screen owns its own file and its own init(). This is the one line
    // that knows the API keys card and screen exist.
    Track.init( me );
    Pin.init( me );
    Password.init( me );
    TwoFactor.init( me );
    Fresh.init( me );
    Live.init( me );
    // Before the screens, which call Changes.watch from their init.
    Changes.init();
    // Side by side: the wait is the slowest screen, not all of them added up.
    const loading = [];
    if ( !ownControl ) loading.push( Projects.init( me ) );
    // Looking through a view link, the server refuses all three (403).
    if ( !me.viewing ) loading.push( Keys.init( me ) );
    if ( !me.viewing ) loading.push( Portal.init( me ) );
    if ( !me.viewing ) loading.push( Sessions.init() );
    loading.push( ViewLinks.init( me ) );
    About.init( me );
    loading.push( Instances.init( me ) );
    // The owner's control session holds no instance's data: no files, no
    // MCP, no accounts but the owner's (spec INST-8).
    const inControl = me.scope === "c";
    if ( !inControl ) {
      Mcp.init( me );
    }

    if ( this.isAdmin( me ) && !inControl ) {
      Dom.show( Dom.get( "admin-panel" ) , true );
      LoginLinks.fill( Dom.get( "new-uses" ) , Dom.get( "new-expires" ) );
      Dom.onSubmit( Dom.get( "create-user-form" ) , this.onCreateUser.bind( this ) );
      Dom.get( "copy-link-button" ).addEventListener( "click" , this.onCopyLink.bind( this ) );
      Qr.toggle( Dom.get( "login-link-qr-button" ) , Dom.get( "login-link-qr" ) , Dom.get( "login-link-value" ) );
      Pager.search( "users-table" , "users-search" , () => this.refreshUsers() );
      Dom.get( "user-sessions-close" ).addEventListener( "click" , () => Sessions.closeFor() );
      Dom.get( "user-view-links-close" ).addEventListener( "click" , () => ViewLinks.closeFor() );
      Mirrors.init();
      Pager.sortable( "users-table" , () => this.refreshUsers() );
      loading.push( this.refreshUsers() );
      loading.push( Catalog.init( me ) );
      loading.push( Access.init( me ) );
      loading.push( Manage.init( me ) );
      loading.push( People.init( me ) );
      loading.push( Invites.init( me ) );
    }
    if ( this.isAdmin( me ) ) {
      // Only the owner gets the Jobs, Webhooks and Settings screens, and the
      // owner and instance admins the Logs; each init checks.
      loading.push( Logs.init( me ) );
      loading.push( Jobs.init( me ) );
      loading.push( Settings.init( me ) );
      const version = I18n.get( "nav.version" );
      if ( version !== "" ) {
        Dom.text( Dom.get( "sidebar-version" ) , version.replace( "{version}" , me.version ) );
        Dom.show( Dom.get( "sidebar-version" ) , true );
      }
    }

    // allSettled, not all: Nav.init has to run whatever else went wrong, or
    // one screen's failure would leave no screen showing at all.
    const results = await Promise.allSettled( loading );
    results.forEach( ( result ) => {
      if ( result.status === "rejected" ) this.showError( result.reason.message );
    } );
    Dom.show( Dom.get( "app-loading" ) , false );

    // Last, so the sidebar offers exactly the screens the lines above un-hid.
    Nav.init();
  },

  async onRename( event ) {
    event.preventDefault();
    const value = Dom.get( "display-name" ).value.trim();
    const previous = this.currentUser.display_name;
    if ( value === previous ) {
      Dom.toast( I18n.get( "ui.unchanged" ) , "ok" );
      return;
    }
    let reply;
    try {
      reply = await this.applyRename( value , previous );
    } catch ( error ) {
      this.showError( error.message );
      return;
    }
    // Let go of the field, so the next Ctrl+Z undoes the rename rather than
    // the typing.
    Undo.saved( event.target );
    // The server-backed undo example: both directions go through the API, so
    // Ctrl+Z puts the old name back on the account, not just on the screen.
    // Each says which name it expects to find, so a rename made in another
    // tab since is refused (409) rather than overwritten.
    Undo.record( {
      label: this.renameLabel( reply ),
      toast: true,
      undo: () => this.applyRename( previous , value ),
      redo: () => this.applyRename( value , previous ),
    } );
  },

  // A rename reaches the account's accounts in the apps too. The label says
  // how many it changed; the apps that failed are named in an error.
  renameLabel( reply ) {
    const count = ( reply.apps || [] ).filter( ( row ) => row.renamed ).length;
    if ( count === 0 ) return I18n.get( "undo.rename" );
    return I18n.get( count === 1 ? "undo.rename_app" : "undo.rename_apps" ).replace( "{count}" , count );
  },

  showRenameFailures( reply ) {
    const failed = ( reply.apps || [] ).filter( ( row ) => row.error );
    if ( failed.length === 0 ) return;
    const apps = failed.map( ( row ) => row.app + " (" + row.error + ")" ).join( ", " );
    this.showError( I18n.get( "errors.rename_apps" ).replace( "{apps}" , () => apps ) );
  },

  async applyRename( value , expect ) {
    const reply = await Api.rename( value , expect );
    this.currentUser.display_name = value;
    Dom.get( "display-name" ).value = value;
    this.labelAccount();
    this.showRenameFailures( reply );
    return reply;
  },

  // The sidebar's Account entry names who is signed in on its second line.
  // A view leaves the role out: it is always viewer there, which would say
  // it is a view when the link was made to show no banner (AUTH-77).
  labelAccount() {
    const user = this.currentUser;
    if ( user.viewing ) {
      Dom.text( Dom.get( "sidebar-user" ) , user.display_name );
      return;
    }
    Dom.text( Dom.get( "sidebar-user" ) , user.display_name + " (" + ( I18n.get( "admin.role_" + user.role ) || user.role ) + ")" );
  },

  // A fresh link for this account, to open on another device: once, or
  // several times until it expires. The server only allows it from a browser
  // session, never an API key.
  async onMyLoginLink() {
    const issued = await Dom.form( {
      title: I18n.get( "account.device_heading" ),
      submit: I18n.get( "login_links.make_button" ),
      fields: LoginLinks.fields(),
      save: ( values ) => Api.createMyLoginLink( LoginLinks.body( values.uses , values.expires ) ),
    } );
    if ( !issued ) return;
    Dom.text( Dom.get( "my-link-value" ) , window.location.origin + issued.login_path );
    Dom.text( Dom.get( "my-link-notice" ) , I18n.get( "account.device_link_notice" ).replace( "{summary}" , () => LoginLinks.summary( issued ) ) );
    Qr.hide( Dom.get( "my-link-qr" ) );
    Dom.show( Dom.get( "my-link-box" ) , true );
    await this.refreshMyLiveLink();
    if ( this.inInstanceAdmin() ) await this.refreshUsers();
  },

  // The link this account could still sign in with, above the button.
  showMyLiveLink( link ) {
    Dom.show( Dom.get( "my-live-link" ) , Boolean( link ) );
    if ( link ) Dom.text( Dom.get( "my-live-link-text" ) , LoginLinks.live( link , "my_live" ) );
  },

  async refreshMyLiveLink() {
    try {
      const me = await Api.me();
      this.showMyLiveLink( me.login_link );
    } catch ( error ) { /* the line is a convenience; the next load shows it */ }
  },

  async onCancelMyLoginLink() {
    if ( !( await Dom.confirm( I18n.get( "login_links.my_cancel_confirm" ) ) ) ) return;
    try {
      await Api.cancelMyLoginLink();
      this.showMyLiveLink( null );
      Dom.show( Dom.get( "my-link-box" ) , false );
      if ( this.inInstanceAdmin() ) await this.refreshUsers();
      Dom.toast( I18n.get( "login_links.my_cancelled_toast" ) , "ok" );
    } catch ( error ) {
      this.showError( error.message );
    }
  },

  async onLogout() {
    try {
      await Api.logout();
    } catch ( error ) {
      // Even if the call failed, reloading lands on the signed-out page,
      // which is the honest state to show.
    }
    window.location.href = "/";
  },

  async onCreateUser( event ) {
    event.preventDefault();
    const name = Dom.get( "new-name" ).value.trim();
    const role = Dom.get( "new-role" ).value;
    const options = LoginLinks.body( Dom.get( "new-uses" ).value , Dom.get( "new-expires" ).value );
    try {
      const created = await Api.createUser( name , role , options );
      this.showLoginLink( created , name );
      Dom.get( "new-name" ).value = "";
      await this.refreshUsers();
    } catch ( error ) {
      this.showError( error.message );
    }
  },

  // The server returns a path, not a full URL: behind a reverse proxy it does
  // not reliably know its own public origin, whereas the browser always does.
  // issued is the server's answer: the path and what the link allows.
  showLoginLink( issued , name ) {
    const box = Dom.get( "login-link-box" );
    Dom.text( Dom.get( "login-link-for" ) , I18n.get( "admin.link_for" ).replace( "{name}" , () => name ) );
    Dom.text( Dom.get( "login-link-notice" ) , I18n.get( "admin.link_notice" ).replace( "{summary}" , () => LoginLinks.summary( issued ) ) );
    Dom.text( Dom.get( "login-link-value" ) , window.location.origin + issued.login_path );
    Qr.hide( Dom.get( "login-link-qr" ) );
    Dom.show( box , true );
    // The row that asked for it may be a long way down the Users table.
    Dom.reveal( box );
  },

  async onCopyLink() {
    await Dom.copy( Dom.get( "login-link-value" ) );
  },

  // A name or a role shows on the other admin screens too: All keys lists
  // whose each key is, and a link stops when its maker stops being an admin.
  async refreshAfterUserChange() {
    await App.refreshUsers();
    if ( App.currentUser.api_keys_enabled ) await Keys.refreshAll();
    if ( App.currentUser.invite_links_enabled !== false ) await Invites.refresh();
  },

  // A viewer may read and change nothing (the server answers 403 view_only).
  // Every control that writes carries data-write, and style.css hides them
  // all under <html data-view-only>.
  showViewOnly( me ) {
    const viewOnly = me.role === "viewer";
    document.documentElement.toggleAttribute( "data-view-only" , viewOnly );
    Dom.show( Dom.get( "view-only-banner" ) , viewOnly );
    Dom.text( Dom.get( "display-name-text" ) , me.display_name );
    Dom.show( Dom.get( "display-name-text" ) , viewOnly );
  },

  // Opened through a view link: the sign-in cards go (style.css hides
  // [data-sign-in] under data-viewing), and the generic view-only banner
  // steps aside. Only a link made with show_banner says whose account this
  // is and offers the way out; otherwise nothing says it is a view.
  showViewing( me ) {
    const viewing = Boolean( me.viewing );
    document.documentElement.toggleAttribute( "data-viewing" , viewing );
    if ( viewing ) Dom.show( Dom.get( "view-only-banner" ) , false );
    const banner = viewing && Boolean( me.viewing.show_banner );
    Dom.show( Dom.get( "viewing-banner" ) , banner );
    if ( !banner ) return;
    Dom.text( Dom.get( "viewing-text" ) , I18n.get( "app.viewing_body" ).replace( "{name}" , () => me.display_name ) );
    const label = me.viewing.label || "";
    Dom.text( Dom.get( "viewing-label" ) , label ? I18n.get( "app.viewing_label" ).replace( "{label}" , () => label ) : "" );
    Dom.show( Dom.get( "viewing-label" ) , label !== "" );
    Dom.get( "viewing-stop-button" ).addEventListener( "click" , async () => {
      try {
        await Api.logout();
      } catch ( error ) { /* reloading lands on the signed-out page either way */ }
      window.location.reload();
    } );
  },

  async refreshUsers() {
    const body = Dom.get( "users-table" ).querySelector( "tbody" );
    await Pager.load( "users-table" , "users" , ( offset ) => Api.listUsers( offset , Pager.params( "users-table" ) ) , function ( user ) {
      const statusKey = user.expired ? "admin.status_expired" : user.disabled ? "admin.status_disabled" : "admin.status_active";
      const statusTone = user.expired ? "warning" : user.disabled ? "secondary" : "success";

      // Links follow the ladder (App.mayManage): nobody reissues the owner's,
      // and the server refuses the rest anyway.
      const mayLink = !user.owner && ( user.id === App.currentUser.id || App.mayManage( user ) );
      const reissueButton = !mayLink ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-secondary",
        text: I18n.get( "admin.reissue_button" ),
        on: { click: async function () {
          const issued = await Dom.form( {
            title: I18n.get( "admin.reissue_heading" ).replace( "{name}" , () => user.display_name ),
            submit: I18n.get( "login_links.make_button" ),
            fields: LoginLinks.fields( I18n.get( "admin.reissue_confirm" ).replace( "{name}" , () => user.display_name ) ),
            save: ( values ) => Api.reissueLogin( user.id , LoginLinks.body( values.uses , values.expires ) ),
          } );
          if ( !issued ) return;
          App.showLoginLink( issued , user.display_name );
          await App.refreshUsers();
          if ( user.id === App.currentUser.id ) await App.refreshMyLiveLink();
        } },
      } );

      // A new person from this one: not the owner or a service account,
      // and on the same ladder as a new link.
      const duplicateButton = !mayLink || user.kind === "service" ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-secondary",
        text: I18n.get( "admin.duplicate_button" ),
        on: { click: () => App.onDuplicateUser( user ) },
      } );
      const importButton = !duplicateButton ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-secondary",
        text: I18n.get( "admin.import_button" ),
        on: { click: () => App.onImportUserData( user ) },
      } );

      // A link they could still use: stop it without making another.
      const cancelLinkButton = !user.login_link || !mayLink ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-danger",
        text: I18n.get( "login_links.cancel_button" ),
        on: { click: async function () {
          const question = I18n.get( "login_links.cancel_confirm" ).replace( "{name}" , () => user.display_name );
          if ( !( await Dom.confirm( question ) ) ) return;
          try {
            await Api.cancelLoginLink( user.id );
            // The box may still be showing the link just cancelled.
            Dom.show( Dom.get( "login-link-box" ) , false );
            await App.refreshUsers();
            if ( user.id === App.currentUser.id ) App.showMyLiveLink( null );
            Dom.toast( I18n.get( "login_links.cancelled_toast" ).replace( "{name}" , () => user.display_name ) , "ok" );
          } catch ( error ) { App.showError( error.message ); }
        } },
      } );

      // The server is the authority on all of these; the rules below only
      // decide which buttons it would refuse, so they are not offered. Your
      // own row and the owner's never get revoke, disable, or delete.
      const isSelf = user.id === App.currentUser.id;
      const isProtected = isSelf || user.owner;

      // Revoking is for "someone else may have this account's credentials":
      // it ends every session, unused login link, and API key, and leaves the
      // account enabled. Not offered on your own row -- the server refuses
      // that, since it would sign you out with no way back in.
      // Their accounts on every catalog project, before disabling or deleting
      // them here: the portal's key disables them there, or signs them out.
      const projectsButton = isProtected ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-danger",
        text: I18n.get( "admin.projects_off_button" ),
        on: { click: () => App.onProjectAccountsOff( user ) },
      } );
      const revokeButton = isProtected ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-danger",
        text: I18n.get( "admin.revoke_button" ),
        on: { click: async function () {
          const question = I18n.get( "admin.revoke_confirm" ).replace( "{name}" , user.display_name );
          if ( !( await Dom.confirm( question ) ) ) return;
          try {
            await Api.revokeAccess( user.id );
            if ( App.currentUser.api_keys_enabled ) await Keys.refreshAll();
            Dom.toast( I18n.get( "admin.revoked_toast" ).replace( "{name}" , () => user.display_name ) , "ok" );
          } catch ( error ) { App.showError( error.message ); }
        } },
      } );

      // Disabling asks first and is not undoable, like a revoke: it ends their
      // sessions and unused links, and enabling does not bring those back.
      const toggleButton = isProtected ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-secondary",
        text: I18n.get( user.disabled ? "admin.enable_button" : "admin.disable_button" ),
        on: { click: async function () {
          if ( !user.disabled ) {
            const question = I18n.get( "admin.disable_confirm" ).replace( "{name}" , user.display_name );
            if ( !( await Dom.confirm( question ) ) ) return;
          }
          try {
            await Api.setDisabled( user.id , !user.disabled );
            await App.refreshUsers();
            Dom.toast( I18n.get( user.disabled ? "admin.enabled_toast" : "admin.disabled_toast" ).replace( "{name}" , user.display_name ) , "ok" );
          } catch ( error ) { App.showError( error.message ); }
        } },
      } );

      // Who may change what follows the delete rules, but any admin may make
      // another. The Role column is a picker: admin, user or viewer. Making
      // or unmaking an admin, or a viewer, asks first; none of it can be
      // undone from here, since becoming an admin ends their sessions.
      const mayManage = App.mayManage( user );
      const ownerLabel = I18n.get( "admin.owner_label" );
      const roleLabel = ( role ) => I18n.get( "admin.role_" + role ) || role;
      const roleText = user.owner && ownerLabel !== "" ? roleLabel( user.role ) + " (" + ownerLabel + ")" : roleLabel( user.role );
      const roleCell = isProtected || !mayManage ? Dom.el( "span" , { text: roleText } ) : Dom.el( "select" , {
        class: "form-select form-select-sm w-auto",
        attrs: { "aria-label": I18n.get( "admin.role_picker_label" ).replace( "{name}" , () => user.display_name ) },
        children: App.rolesOffered().map( ( role ) => Dom.el( "option" , { attrs: { value: role } , text: roleLabel( role ) } ) ),
        on: { change: async function ( event ) {
          const picked = event.target.value;
          const confirmKey = picked === "instance_admin" ? "admin.make_instance_admin_confirm" : picked === "admin" ? "admin.make_admin_confirm" : App.isAdminRole( user.role ) ? "admin.make_user_confirm" : picked === "viewer" ? "admin.make_viewer_confirm" : "";
          if ( confirmKey !== "" && !( await Dom.confirm( I18n.get( confirmKey ).replace( "{name}" , () => user.display_name ) ) ) ) {
            event.target.value = user.role;
            return;
          }
          try {
            await Api.setUserRole( user.id , picked );
            await App.refreshAfterUserChange();
            Dom.toast( I18n.get( "admin.role_changed_toast" ).replace( "{name}" , () => user.display_name ).replace( "{role}" , roleLabel( picked ) ) , "ok" );
          } catch ( error ) {
            event.target.value = user.role;
            App.showError( error.message );
          }
        } },
      } );
      if ( roleCell.tagName === "SELECT" ) roleCell.value = user.role;

      // Your own name is on the Account screen. It edits in place, and is
      // built with textContent: a display name is user-controlled input.
      const nameCell = isSelf || !mayManage ? Dom.el( "span" , { text: user.display_name } ) : Dom.editable( user.display_name , {
        label: I18n.get( "admin.table_name" ),
        maxLength: 80,
        save: async function ( value ) {
          const previous = user.display_name;
          const reply = await Api.renameUser( user.id , value , previous );
          user.display_name = value;
          App.showRenameFailures( reply );
          Undo.record( {
            label: App.renameLabel( reply ),
            toast: true,
            undo: async () => { App.showRenameFailures( await Api.renameUser( user.id , previous , value ) ); await App.refreshAfterUserChange(); },
            redo: async () => { App.showRenameFailures( await Api.renameUser( user.id , value , previous ) ); await App.refreshAfterUserChange(); },
          } );
        },
      } );

      // Deleting removes the account and everything it held, for good. Any
      // admin may delete a user; only the owner may delete another admin.
      const canDelete = !isProtected && App.mayManage( user );
      const deleteButton = !canDelete ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-danger",
        text: I18n.get( "admin.delete_button" ),
        on: { click: async function () {
          const question = I18n.get( "admin.delete_confirm" ).replace( "{name}" , user.display_name );
          if ( !( await Dom.confirm( question ) ) ) return;
          try {
            await Api.deleteUser( user.id );
            await App.refreshUsers();
            if ( App.currentUser.api_keys_enabled ) await Keys.refreshAll();
          } catch ( error ) { App.showError( error.message ); }
        } },
      } );

      // Merging this account into another ends in deleting it, so it follows
      // the delete rules. A disabled one is refused by the server.
      const mergeButton = !canDelete || user.kind !== "person" || user.disabled ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-danger",
        text: I18n.get( "admin.merge_button" ),
        on: { click: () => App.onMergeUser( user ) },
      } );

      // Only for someone who lost their phone and recovery codes. Who may
      // reset whom follows the delete rules; the owner's is shell-only.
      const canReset = user.two_factor && !isProtected && App.mayManage( user );
      const resetButton = !canReset ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-danger",
        text: I18n.get( "admin.reset_two_factor_button" ),
        on: { click: async function () {
          const question = I18n.get( "admin.reset_two_factor_confirm" ).replace( "{name}" , user.display_name );
          if ( !( await Dom.confirm( question ) ) ) return;
          try {
            await Api.resetTwoFactor( user.id );
            await App.refreshUsers();
            Dom.toast( I18n.get( "admin.two_factor_reset_toast" ).replace( "{name}" , () => user.display_name ) , "ok" );
          } catch ( error ) { App.showError( error.message ); }
        } },
      } );

      // Where they are signed in, on the server's ladder: nobody else sees the
      // owner's, and only the owner sees another admin's.
      const seesSessions = user.id === App.currentUser.id || App.mayManage( user );
      // Which apps they may join. Admins see every app already.
      const appsButton = ( user.role === "admin" || user.role === "instance_admin" ) ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-secondary",
        children: [ Dom.el( "i" , { class: "bi bi-grid me-1" , attrs: { "aria-hidden": "true" } } ) , Dom.el( "span" , { text: I18n.get( "admin.apps_button" ) } ) ],
        on: { click: () => Access.showPerson( user ) },
      } );
      const sessionsButton = !seesSessions ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-secondary",
        text: I18n.get( "admin.sessions_button" ),
        on: { click: () => Sessions.showFor( user ) },
      } );

      // View links and mirrors for this account, as cards under the table.
      // Only a person's account has either: an owner seat and a service
      // account have no view links, and mirrors leave out the owner too.
      const person = user.kind === "person";
      const seesLinks = person && ( user.id === App.currentUser.id || App.mayManage( user ) );
      const viewLinksButton = !seesLinks ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-secondary",
        text: I18n.get( "admin.view_links_button" ),
        on: { click: () => ViewLinks.showFor( user ) },
      } );
      const mirrorsButton = !( person && !user.owner && App.mayManage( user ) ) ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-secondary",
        text: I18n.get( "admin.mirrors_button" ),
        on: { click: () => Mirrors.showFor( user ) },
      } );

      // The per-account password switch of the owner and the instance admins.
      // Everyone else gets a 404 from the server, so it is not offered.
      const canBlock = ( App.currentUser.is_owner || App.currentUser.account_role === "instance_admin" ) && App.currentUser.passwords_enabled && App.mayManage( user );
      const passwordButton = !canBlock ? null : Dom.el( "button" , {
        class: "btn btn-sm btn-outline-secondary",
        text: I18n.get( user.password_blocked ? "admin.allow_password_button" : "admin.block_password_button" ),
        on: { click: async function () {
          try {
            await Api.setPasswordAccess( user.id , user.password_blocked );
            await App.refreshUsers();
          } catch ( error ) { App.showError( error.message ); }
        } },
      } );


      // Built with createElement + textContent, never an HTML string: a
      // display name is user-controlled input.
      // The username is what they sign in with, so it is under the name, not
      // instead of it. An account with no password has none.
      const username = user.username ? Dom.el( "div" , { class: "small text-body-secondary" , text: user.username } ) : null;
      const status = [ Dom.badge( I18n.get( statusKey ) , statusTone ) ];
      if ( user.two_factor ) status.push( Dom.el( "span" , { class: "ms-1" , children: [ Dom.badge( I18n.get( "admin.two_factor_badge" ) , "secondary" ) ] } ) );
      if ( user.kind === "service" ) status.push( Dom.el( "span" , { class: "ms-1" , children: [ Dom.badge( I18n.get( "admin.service_badge" ) , "info" ) ] } ) );
      if ( user.expires_at && !user.expired ) status.push( Dom.el( "div" , { class: "small text-body-secondary" , text: I18n.get( "admin.expires_note" ).replace( "{date}" , () => new Date( user.expires_at ).toLocaleString() ) } ) );
      if ( user.login_link ) status.push( Dom.el( "div" , { class: "small text-body-secondary" , text: LoginLinks.live( user.login_link , "live" ) } ) );

      body.appendChild( Dom.el( "tr" , { children: [
        Dom.el( "td" , { children: [ nameCell , username ].filter( Boolean ) } ),
        Dom.el( "td" , { children: [ roleCell ] } ),
        Dom.el( "td" , { children: status } ),
        Dom.el( "td" , { class: "text-nowrap" , children: [ Dom.when( user.created_at ) ] } ),
        Dom.el( "td" , { children: [
          Dom.rowActions( user.display_name , [
            appsButton,
            reissueButton,
            duplicateButton,
            importButton,
            cancelLinkButton,
            sessionsButton,
            viewLinksButton,
            mirrorsButton,
            passwordButton,
            resetButton,
            revokeButton,
            projectsButton,
            toggleButton,
            mergeButton,
            deleteButton,
          ] ),
        ] } ),
      ] } ) );
    } );
  },

  // Duplicate asks the server what it would do first (a dry run), so the
  // dialog lists the apps the copy can get and why any others are left out.
  async onDuplicateUser( user ) {
    let plan;
    try {
      plan = await Api.duplicateUser( user.id , { dry_run: true , copy_data: true } );
    } catch ( error ) {
      this.showError( error.message );
      return;
    }
    const roleLabel = ( role ) => I18n.get( "admin.role_" + role ) || role;
    const offered = plan.apps.filter( ( app ) => app.status === "will_add" );
    const copyable = offered.some( ( app ) => app.data === "will_copy" );
    const skipped = plan.apps.filter( ( app ) => app.status !== "will_add" );
    const listed = ( apps ) => apps.map( ( app ) => app.name + ( app.note ? " (" + app.note + ")" : "" ) ).join( "; " );
    const fields = [ { name: "display_name" , label: I18n.get( "admin.duplicate_name_label" ) , value: plan.display_name ,
      required: true , maxLength: 80 , help: I18n.get( "admin.duplicate_help" ).replace( "{name}" , () => user.display_name ) } ];
    if ( offered.length ) {
      fields.push( { name: "apps" , type: "checks" , label: I18n.get( "admin.duplicate_apps_label" ) ,
        value: offered.map( ( app ) => app.project_id ) ,
        options: offered.map( ( app ) => ( { value: app.project_id ,
          label: I18n.get( app.data === "will_copy" ? "admin.duplicate_app_data" : "admin.duplicate_app_option" )
            .replace( "{app}" , () => app.name ).replace( "{role}" , () => roleLabel( app.role ) ) } ) ) ,
        help: skipped.length ? I18n.get( "admin.duplicate_skipped_help" ).replace( "{list}" , () => listed( skipped ) ) : "" } );
    }
    if ( copyable ) fields.push( { name: "copy_data" , type: "checkbox" , label: I18n.get( "admin.duplicate_copy_data" ) , value: true } );
    const made = await Dom.form( {
      title: I18n.get( "admin.duplicate_heading" ).replace( "{name}" , () => user.display_name ),
      submit: I18n.get( "admin.duplicate_go" ),
      fields: fields,
      save: ( values ) => {
        const chosen = values.apps || [];
        const skip = offered.map( ( app ) => app.project_id ).filter( ( id ) => !chosen.includes( id ) );
        return Api.duplicateUser( user.id , { display_name: values.display_name , skip_project_ids: skip , copy_data: Boolean( values.copy_data ) } );
      },
    } );
    if ( made === null ) return;
    this.showLoginLink( made , made.display_name );
    await this.refreshUsers();
    const failed = made.apps.filter( ( app ) => app.status === "failed" );
    if ( failed.length ) {
      this.showError( I18n.get( "admin.duplicate_failed" ).replace( "{list}" , () => listed( failed ) ) );
      return;
    }
    const dataFailed = made.apps.filter( ( app ) => app.data === "failed" ).map( ( app ) => ( { name: app.name , note: app.data_note } ) );
    if ( dataFailed.length ) {
      this.showError( I18n.get( "admin.duplicate_data_failed" ).replace( "{list}" , () => listed( dataFailed ) ) );
      return;
    }
    const added = made.apps.filter( ( app ) => app.status === "added" ).length;
    Dom.toast( I18n.get( "admin.duplicate_done_toast" ).replace( "{name}" , () => made.display_name ).replace( "{count}" , () => String( added ) ) , "ok" );
  },

  // Import data asks each app what it would copy first (a dry run), says
  // so, and copies only once confirmed.
  async onImportUserData( user ) {
    let people;
    try {
      people = ( await Api.listUsers( 0 , {} ) ).users.filter( ( other ) => other.id !== user.id && !other.owner && other.kind === "person" );
    } catch ( error ) {
      this.showError( error.message );
      return;
    }
    if ( !people.length ) {
      this.showError( I18n.get( "admin.import_no_people" ) );
      return;
    }
    const named = ( key ) => I18n.get( key ).replace( "{name}" , () => user.display_name );
    const choice = await Dom.form( {
      title: named( "admin.import_heading" ),
      submit: I18n.get( "admin.import_check" ),
      fields: [
        { name: "from_user_id" , type: "select" , label: I18n.get( "admin.import_from_label" ) , help: I18n.get( "admin.import_help" ) ,
          options: people.map( ( other ) => ( { value: String( other.id ) , label: other.display_name } ) ) },
        { name: "on_name_clash" , type: "select" , label: named( "admin.import_clash_label" ) ,
          options: [ "suffix" , "merge" , "skip" ].map( ( mode ) => ( { value: mode , label: named( "admin.import_clash_" + mode ) } ) ) },
      ],
      save: async ( values ) => {
        const body = { from_user_id: Number( values.from_user_id ) , on_name_clash: values.on_name_clash };
        const plan = await Api.importUserData( user.id , Object.assign( { dry_run: true } , body ) );
        return { body , plan };
      },
    } );
    if ( choice === null ) return;
    const listed = ( apps ) => apps.map( ( app ) => app.name + ( app.note ? " (" + app.note + ")" : "" ) ).join( "; " );
    const ready = choice.plan.apps.filter( ( app ) => app.status === "will_copy" );
    if ( !ready.length ) {
      this.showError( I18n.get( "admin.import_nothing" ).replace( "{list}" , () => listed( choice.plan.apps ) ) );
      return;
    }
    const lines = ready.map( ( app ) => {
      const count = app.parts.reduce( ( sum , part ) => sum + part.copied + part.merged , 0 );
      const clashes = app.parts.reduce( ( sum , part ) => sum + part.clashes.length , 0 );
      let line = I18n.get( "admin.import_app_line" ).replace( "{app}" , () => app.name ).replace( "{count}" , () => String( count ) );
      if ( clashes ) line += ", " + I18n.get( "admin.import_app_clashes" ).replace( "{count}" , () => String( clashes ) );
      return line;
    } );
    const question = named( "admin.import_confirm" ).replace( "{summary}" , () => lines.join( "; " ) );
    if ( !( await Dom.confirm( question ) ) ) return;
    try {
      const done = await Api.importUserData( user.id , choice.body );
      const failed = done.apps.filter( ( app ) => app.status === "failed" );
      if ( failed.length ) {
        this.showError( I18n.get( "admin.import_failed" ).replace( "{list}" , () => listed( failed ) ) );
        return;
      }
      const copied = done.apps.filter( ( app ) => app.status === "copied" ).length;
      Dom.toast( named( "admin.import_done_toast" ).replace( "{count}" , () => String( copied ) ) , "ok" );
    } catch ( error ) {
      this.showError( error.message );
    }
  },

  // Merge asks who stays, then asks the server what the merge would do (a
  // dry run, rolled back there), and shows that with a choice for each app
  // where both have an account: leave the spare one working, or switch it off.
  async onMergeUser( user ) {
    let people = [];
    try {
      for ( let offset = 0; offset !== null && offset !== undefined; ) {
        const page = await Api.listUsers( offset , {} );
        people = people.concat( page.users );
        offset = page.next;
      }
    } catch ( error ) {
      this.showError( error.message );
      return;
    }
    people = people.filter( ( other ) => other.id !== user.id && other.kind === "person" && !other.disabled
      && ( other.id === this.currentUser.id ? !other.owner : this.mayManage( other ) ) );
    if ( !people.length ) {
      this.showError( I18n.get( "admin.merge_no_people" ) );
      return;
    }
    const choice = await Dom.form( {
      title: I18n.get( "admin.merge_heading" ).replace( "{from}" , () => user.display_name ),
      submit: I18n.get( "admin.merge_check" ),
      fields: [
        { name: "into" , type: "select" , label: I18n.get( "admin.merge_into_label" ) ,
          help: I18n.get( "admin.merge_into_help" ).replaceAll( "{from}" , () => user.display_name ) ,
          options: people.map( ( other ) => ( { value: String( other.id ) , label: other.display_name + ( other.username ? " (" + other.username + ")" : "" ) + " · #" + other.id } ) ) },
        { name: "on_name_clash" , type: "select" , label: I18n.get( "admin.merge_clash_label" ) ,
          options: [ "suffix" , "merge" , "skip" ].map( ( mode ) => ( { value: mode , label: I18n.get( "admin.merge_clash_" + mode ) } ) ) },
      ],
      save: async ( values ) => {
        const body = { from_user_id: user.id , on_name_clash: values.on_name_clash };
        const plan = await Api.mergeUser( Number( values.into ) , Object.assign( { dry_run: true } , body ) );
        return { body , plan };
      },
    } );
    if ( choice === null ) return;

    const plan = choice.plan;
    const roleLabel = ( role ) => I18n.get( "admin.role_" + role ) || role;
    const said = ( key , more ) => Object.entries( Object.assign( { from: plan.from_name , into: plan.display_name } , more ) )
      .reduce( ( text , [ name , value ] ) => text.replaceAll( "{" + name + "}" , () => String( value ) ) , I18n.get( key ) );
    const names = ( apps ) => apps.map( ( app ) => app.name ).join( ", " );
    const moves = plan.apps.filter( ( app ) => app.status === "moves" );
    const same = plan.apps.filter( ( app ) => app.status === "same" );
    const both = plan.apps.filter( ( app ) => app.status === "both" );
    const kept = plan.apps.filter( ( app ) => app.kept_from );
    const lines = [ said( "admin.merge_line_devices" , { sessions: plan.sessions , keys: plan.api_keys } ) ];
    if ( plan.role_rises || plan.role !== plan.from_role ) lines.push( said( plan.role_rises ? "admin.merge_line_role_rises" : "admin.merge_line_role" , { role: roleLabel( plan.role ) , was: roleLabel( plan.from_role ) } ) );
    if ( moves.length ) lines.push( said( "admin.merge_line_moves" , { apps: names( moves ) } ) );
    if ( same.length ) lines.push( said( "admin.merge_line_same" , { apps: names( same ) } ) );
    if ( kept.length ) lines.push( said( "admin.merge_line_kept_from" , { apps: names( kept ) } ) );
    lines.push( said( "admin.merge_line_gone" ) );

    const dataLine = ( app ) => said( "admin.merge_data_" + app.data , { count: app.data_count , note: app.data_note } )
      + ( app.data === "will_copy" && app.data_note ? " (" + app.data_note + ")" : "" );
    const fields = [ { name: "summary" , type: "custom" , build: () => ( {
      element: Dom.el( "ul" , { class: "mb-0 ps-3" , children: lines.map( ( line ) => Dom.el( "li" , { text: line } ) ) } ),
      read: () => null,
    } ) } ];
    both.forEach( ( app ) => {
      const options = [ { value: "keep" , label: I18n.get( "admin.merge_spare_keep" ) } ];
      if ( app.can_switch_off ) options.push( { value: "off" , label: I18n.get( "admin.merge_spare_off" ) } );
      fields.push( { name: "spare-" + app.project_id , type: "select" , options: options , value: "keep" ,
        label: said( "admin.merge_spare_label" , { app: app.name , spare: app.spare_name || plan.from_name } ) ,
        help: dataLine( app ) + ( app.spare_note ? " " + said( "admin.merge_spare_note" , { note: app.spare_note } ) : "" ) } );
    } );
    const done = await Dom.form( {
      title: said( "admin.merge_confirm_heading" ),
      submit: I18n.get( "admin.merge_go" ),
      fields: fields,
      save: ( values ) => Api.mergeUser( plan.user_id , Object.assign( {
        switch_off_project_ids: both.filter( ( app ) => values[ "spare-" + app.project_id ] === "off" ).map( ( app ) => app.project_id ) ,
      } , choice.body ) ),
    } );
    if ( done === null ) return;
    await this.refreshAfterUserChange();
    const problems = [];
    done.apps.forEach( ( app ) => {
      if ( app.data === "failed" ) problems.push( said( "admin.merge_failed_data" , { app: app.name , note: app.data_note } ) );
      if ( app.spare === "failed" ) problems.push( said( "admin.merge_failed_spare" , { app: app.name , note: app.spare_note } ) );
    } );
    if ( problems.length ) {
      this.showError( said( "admin.merge_done_problems" , { list: problems.join( "; " ) } ) );
      return;
    }
    Dom.toast( said( "admin.merge_done_toast" ) , "ok" );
  },

  async onProjectAccountsOff( user ) {
    const choice = await Dom.form( {
      title: I18n.get( "admin.projects_off_heading" ).replace( "{name}" , () => user.display_name ),
      submit: I18n.get( "access.remove_go" ),
      fields: [ { name: "on_project" , type: "select" , label: I18n.get( "access.on_project_label" ) ,
        help: I18n.get( "admin.projects_off_help" ) , value: "disable" ,
        options: [ "disable" , "revoke" ].map( ( value ) => ( { value: value , label: I18n.get( "access.on_project_" + value ) } ) ) } ],
      save: ( values ) => Api.actOnProjectAccounts( user.id , values.on_project ),
    } );
    if ( choice === null ) return;
    const failed = choice.results.filter( ( result ) => !result.ok );
    if ( failed.length ) {
      this.showError( failed.map( ( result ) => result.error ).join( " " ) );
      return;
    }
    Dom.toast( I18n.get( "admin.projects_off_done" ).replace( "{count}" , () => String( choice.results.length ) ) , "ok" );
  },

  // message may be an error code the server answered with (pin_wrong,
  // invite_link_full, ...); language.yaml's errors section words those.
  showError( message ) {
    const banner = Dom.get( "error-banner" );
    const text = Dom.get( "error-banner-text" );
    const worded = message ? I18n.get( "errors." + message ) : "";
    Dom.text( text , worded || message || I18n.get( "errors.generic" ) );
    const copy = Dom.get( "error-copy-button" );
    Dom.show( copy , I18n.get( "ui.copy" ) !== "" );
    copy.onclick = () => Dom.copy( text );
    // It stays until it is closed or replaced: it may hold a reference to quote.
    Dom.show( banner , true );
    // It sits at the top of the screen, which may be scrolled well past.
    Dom.reveal( banner );
  },

  // A refusal about one field goes beside that field, and anything else to the
  // banner. fields maps error codes to input ids. A field that is not on screen
  // cannot show it, so that goes to the banner too.
  showFieldError( message , fields ) {
    const input = Dom.get( fields[ message ] );
    if ( !input || input.offsetParent === null ) {
      this.showError( message );
      return;
    }
    Dom.fieldError( input , Dom.worded( { message: message } ) );
    input.focus();
  },
};

document.addEventListener( "DOMContentLoaded" , function () {
  App.init();
} );
