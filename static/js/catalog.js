// A project's icon, picked from a scrolling grid instead of typed: nobody knows
// Bootstrap Icons names. An icon set before the grid existed that is not in it
// is kept as one more choice, so editing a project never changes it unasked.
const IconPicker = {
  fallback: "kanban",
  choices: [
    "kanban", "list-check", "check2-square", "clipboard-check", "clipboard-data", "calendar-event", "alarm", "stopwatch", "hourglass-split", "briefcase", "building", "bullseye",
    "diagram-3", "signpost-split", "flag", "pin-angle", "bookmark", "star", "trophy", "award", "lightbulb", "puzzle", "megaphone", "bell",
    "journal-text", "journal-bookmark", "newspaper", "book", "mortarboard", "pencil-square", "file-earmark-text", "folder2-open", "archive", "inbox", "paperclip", "printer",
    "people", "person-badge", "person-vcard", "chat-dots", "chat-heart", "envelope", "send", "telephone", "mic", "headphones", "broadcast", "rss",
    "cart3", "bag", "shop", "basket", "tags", "gift", "wallet2", "cash-coin", "credit-card", "piggy-bank", "bank", "receipt",
    "calculator", "graph-up-arrow", "bar-chart-line", "pie-chart", "speedometer2", "activity", "box-seam", "truck", "database", "table", "search", "funnel",
    "camera", "camera-video", "film", "tv", "image", "palette", "brush", "easel", "music-note-beamed", "collection-play", "controller", "dice-5",
    "house-door", "lamp", "key", "cup-hot", "cup-straw", "egg-fried", "cake2", "heart-pulse", "hospital", "capsule", "bandaid", "bicycle",
    "heart", "flower1", "tree", "sun", "moon-stars", "cloud-sun", "snow", "droplet", "fire", "lightning-charge", "feather", "balloon",
    "map", "geo-alt", "compass", "globe2", "airplane", "car-front", "train-front", "bus-front", "fuel-pump", "suitcase-lg", "umbrella", "binoculars",
    "code-slash", "terminal", "braces", "bug", "git", "github", "cpu", "motherboard", "hdd-network", "server", "router", "wifi",
    "cloud", "shield-lock", "lock", "fingerprint", "robot", "stars", "magic", "rocket-takeoff", "gear", "tools", "wrench-adjustable", "hammer",
    "phone", "laptop", "display", "pc-display", "keyboard", "usb-drive", "plug", "battery-charging", "webcam", "link-45deg", "qr-code", "app-indicator",
  ],

  build( id , value ) {
    const names = this.choices.includes( value ) || !/^[a-z0-9-]+$/.test( value || "" ) ? this.choices : this.choices.concat( [ value ] );
    const picked = names.includes( value ) ? value : this.fallback;
    const radios = [];
    const options = names.map( ( name , index ) => {
      const radioId = id + "-" + index;
      const radio = Dom.el( "input" , { class: "btn-check" , attrs: { type: "radio" , name: id , id: radioId , value: name , autocomplete: "off" } } );
      // defaultChecked too, so the Add form's reset goes back to it.
      radio.checked = radio.defaultChecked = name === picked;
      radios.push( radio );
      const words = name.replace( /-/g , " " );
      return Dom.el( "div" , { children: [
        radio,
        Dom.el( "label" , { class: "btn btn-outline-secondary icon-choice" , attrs: { for: radioId , title: words , "aria-label": words } ,
          children: [ Dom.el( "i" , { class: "bi bi-" + name , attrs: { "aria-hidden": "true" } } ) ] } ),
      ] } );
    } );
    const grid = Dom.el( "div" , { class: "icon-grid d-flex flex-wrap gap-1" , children: options } );
    const element = Dom.el( "fieldset" , { children: [
      Dom.el( "legend" , { class: "form-label fs-6" , text: I18n.get( "catalog.icon_label" ) } ),
      grid,
    ] } );
    this.reveal( grid , radios.find( ( radio ) => radio.checked ) );
    return { element , read: () => ( radios.find( ( radio ) => radio.checked ) || {} ).value || this.fallback };
  },

  // Scrolls the grid to the picked icon the first time the grid is on screen:
  // it has no size while its dialog or screen is still hidden.
  reveal( grid , radio ) {
    const observer = new ResizeObserver( () => {
      if ( !grid.clientHeight ) return;
      const choice = radio.parentElement;
      grid.scrollTop = choice.offsetTop - ( grid.clientHeight - choice.offsetHeight ) / 2;
      observer.disconnect();
    } );
    observer.observe( grid );
  },
};

// The Catalog screen (admins): the projects the portal knows, each with the
// admin key it uses there. Adding one with its key is all it takes for
// everyone to see it and join it. app.js calls Catalog.init( me ) for admins;
// the server checks again on every call.
const Catalog = {
  me: null,

  async init( me ) {
    if ( me.role !== "admin" ) return;
    this.me = me;
    Dom.show( Dom.get( "catalog-panel" ) , true );
    Dom.show( Dom.get( "catalog-projects-panel" ) , true );
    this.addIcon = IconPicker.build( "project-icon" , IconPicker.fallback );
    Dom.get( "project-icon-picker" ).replaceChildren( this.addIcon.element );
    Dom.onSubmit( Dom.get( "add-project-form" ) , this.onAdd.bind( this ) );
    Pager.sortable( "catalog-table" , () => this.refresh() );
    Pager.search( "catalog-table" , "catalog-search" , () => this.refresh() );
    window.addEventListener( "nav" , () => {
      if ( Nav.current() === "catalog-projects" ) this.refresh();
    } );
    await this.refresh();
  },

  async onAdd( event ) {
    event.preventDefault();
    const form = event.target;
    const value = ( id ) => Dom.get( id ).value.trim();
    try {
      const created = await Api.createProject( {
        name: value( "project-name" ),
        base_url: value( "project-url" ),
        admin_key: value( "project-key" ),
        description: value( "project-description" ),
        icon: this.addIcon.read(),
        color: Dom.get( "project-color-set" ).checked ? Dom.get( "project-color" ).value : "",
        listed: Dom.get( "project-listed" ).checked,
        github_url: value( "project-github" ),
        board_url: value( "project-board" ),
        board_share_url: value( "project-share" ),
      } );
      form.reset();
      Dom.get( "project-listed" ).checked = true;
      Undo.saved( form );
      Dom.toast( I18n.get( "catalog.added" ).replace( "{name}" , () => created.project.name ) , "ok" );
      await this.refresh();
      if ( typeof Access !== "undefined" ) await Access.fillProjects();
    } catch ( error ) {
      App.showError( error.message );
    }
  },

  keyBadge( project ) {
    const tones = { ok: "success" , invalid: "danger" , not_admin: "warning" , missing: "secondary" };
    const status = project.key_set ? project.key_status || "ok" : "missing";
    return Dom.badge( I18n.get( "catalog.key_" + status ) , tones[ status ] || "secondary" );
  },

  healthBadge( project ) {
    if ( !project.health ) return Dom.badge( I18n.get( "catalog.health_unknown" ) , "secondary" );
    const badge = Dom.badge( I18n.get( "catalog.health_" + project.health ) , project.health === "up" ? "success" : "danger" );
    if ( project.check_note ) badge.title = project.check_note;
    return badge;
  },

  async refresh() {
    const body = Dom.get( "catalog-table" ).querySelector( "tbody" );
    await Pager.load( "catalog-table" , "projects" , ( offset ) => Api.listCatalog( offset , Pager.params( "catalog-table" ) ) , ( project ) => {
      const name = Dom.el( "div" , { class: "d-flex align-items-center gap-2" , children: [
        Projects.icon( project ),
        Dom.el( "div" , { children: [
          Dom.el( "div" , { class: "fw-semibold" , text: project.name } ),
          project.listed ? null : Dom.el( "div" , { class: "small text-body-secondary" , text: I18n.get( "catalog.hidden" ) } ),
        ].filter( Boolean ) } ),
      ] } );
      const link = Dom.el( "div" , { children: [
        Dom.el( "a" , { class: "text-break" , text: project.base_url , attrs: { href: project.base_url , target: "_blank" , rel: "noopener noreferrer" } } ),
        this.links( project ),
      ].filter( Boolean ) } );
      // Why the last check was unhappy, under the status it explains.
      const note = project.check_note ? Dom.el( "div" , { class: "small text-body-secondary text-break" , text: project.check_note } ) : null;
      const down = project.health === "down";
      body.appendChild( Dom.el( "tr" , { children: [
        Dom.el( "td" , { children: [ name ] } ),
        Dom.el( "td" , { children: [ link ] } ),
        Dom.el( "td" , { children: [ this.keyBadge( project ) , down ? null : note , ...this.keyNotes( project ) , this.contract( project ) , this.skill( project ) ].filter( Boolean ) } ),
        Dom.el( "td" , { children: [ this.healthBadge( project ) , down ? note : null , Dom.el( "div" , { class: "small text-body-secondary" , children: [ Dom.when( project.checked_at , I18n.get( "catalog.never_checked" ) ) ] } ) ].filter( Boolean ) } ),
        Dom.el( "td" , { text: String( project.members ) } ),
        Dom.el( "td" , { children: [ this.actions( project ) ] } ),
      ] } ) );
    } );
  },

  // Whether Manage project can do everything there (portal contract v2), or
  // which upgrade it is waiting on. Nothing before the first good check.
  contract( project ) {
    if ( project.key_status !== "ok" ) return null;
    const all = [ "viewer_role" , "account_expiry" , "invite_links" , "key_minting" , "key_sign_in" , "service_accounts" , "key_grants" , "key_rotation" ];
    const missing = all.filter( ( capability ) => !( project.capabilities || [] ).includes( capability ) );
    const text = missing.length === 0 ? I18n.get( "catalog.contract_ok" )
      : I18n.get( "catalog.contract_behind" ).replace( "{missing}" , () => missing.map( ( capability ) => I18n.get( "manage.cap_" + capability ) ).join( ", " ) );
    return Dom.el( "div" , { class: "small " + ( missing.length ? "text-warning-emphasis" : "text-body-secondary" ) , text: text } );
  },

  // What the last check said about the key itself (contract 3): its warnings,
  // and when it expires. Nothing before then.
  keyNotes( project ) {
    const key = project.key || {};
    if ( project.key_status !== "ok" || !key.grants && !( key.warnings || [] ).length ) return [];
    const date = ( value ) => new Date( value ).toLocaleDateString();
    const notes = ( key.warnings || [] ).map( ( warning ) => {
      const days = key.expires_at ? Math.max( 0 , Math.ceil( ( new Date( key.expires_at ) - Date.now() ) / 86400000 ) ) : 0;
      const text = I18n.get( "catalog.warn_" + warning ).replace( "{days}" , () => String( days ) ).replace( "{date}" , () => key.expires_at ? date( key.expires_at ) : "" );
      const tone = warning === "expired" || warning === "expires_soon" && days < 7 ? "text-danger-emphasis" : "text-warning-emphasis";
      return Dom.el( "div" , { class: "small " + tone , children: [
        Dom.el( "i" , { class: "bi bi-exclamation-triangle me-1" , attrs: { "aria-hidden": "true" } } ),
        Dom.el( "span" , { text } ),
      ] } );
    } );
    if ( key.grants && !( key.warnings || [] ).some( ( warning ) => warning.startsWith( "expire" ) ) ) {
      let text = key.expires_at ? I18n.get( "catalog.key_expires" ).replace( "{date}" , () => date( key.expires_at ) ) : I18n.get( "catalog.key_never_expires" );
      if ( key.rotated_at ) text += ", " + I18n.get( "catalog.rotated" ).replace( "{date}" , () => date( key.rotated_at ) );
      notes.push( Dom.el( "div" , { class: "small text-body-secondary" , text } ) );
    }
    return notes;
  },

  // The template and commit an app came from, flagged when it is behind.
  skill( project ) {
    if ( !project.skill ) return null;
    const text = I18n.get( "catalog.skill" ).replace( "{skill}" , () => project.skill ).replace( "{commit}" , () => ( project.skill_commit || "?" ).slice( 0 , 7 ) );
    return Dom.el( "div" , { class: "small text-body-secondary d-flex flex-wrap align-items-center gap-1" , children: [
      Dom.el( "span" , { class: "font-monospace" , text } ),
      project.behind ? Dom.badge( I18n.get( "catalog.behind" ) , "warning" ) : null,
    ].filter( Boolean ) } );
  },

  // GitHub, the board and its view-only link, as small icons under the address.
  links( project ) {
    const items = [
      [ project.github_url , "bi-github" , "catalog.link_github" ],
      [ project.board_url , "bi-kanban" , "catalog.link_board" ],
      [ project.board_share_url , "bi-eye" , "catalog.link_share" ],
    ].filter( ( [ href ] ) => href );
    if ( !items.length ) return null;
    return Dom.el( "div" , { class: "d-flex gap-3 mt-1" , children: items.map( ( [ href , icon , key ] ) => Dom.el( "a" , {
      class: "link-secondary",
      attrs: { href , target: "_blank" , rel: "noopener noreferrer" , title: I18n.get( key ) , "aria-label": I18n.get( key ) + ": " + project.name },
      children: [ Dom.el( "i" , { class: "bi " + icon , attrs: { "aria-hidden": "true" } } ) ],
    } ) ) } );
  },

  actions( project ) {
    const button = ( key , handler , danger ) => Dom.el( "button" , {
      class: "btn btn-sm " + ( danger ? "btn-outline-danger" : "btn-outline-secondary" ),
      attrs: { type: "button" },
      text: I18n.get( key ),
      on: { click: handler },
    } );
    return Dom.rowActions( project.name , [
      button( "catalog.check_button" , () => this.onCheck( project ) ),
      project.may_rotate ? button( "catalog.rotate_button" , () => this.onRotate( project ) ) : null,
      button( "catalog.manage_button" , () => Manage.showFor( project.id ) ),
      button( "catalog.access_button" , () => Access.showFor( project.id ) ),
      button( "catalog.edit_button" , () => this.onEdit( project ) ),
      button( "catalog.key_button" , () => this.onKey( project ) ),
      button( "catalog.delete_button" , () => this.onDelete( project ) , true ),
    ] );
  },

  async onRotate( project ) {
    try {
      await Api.rotateProjectKey( project.id );
      Dom.toast( I18n.get( "catalog.rotate_ok" ).replace( "{name}" , () => project.name ) , "ok" );
    } catch ( error ) { App.showError( error.message ); }
    await this.refresh();
  },

  async onCheck( project ) {
    try {
      const checked = await Api.checkProject( project.id );
      const status = checked.project.health === "up" && checked.project.key_status === "ok" ? "catalog.check_ok" : "catalog.check_problem";
      Dom.toast( I18n.get( status ).replace( "{name}" , () => project.name ) , status === "catalog.check_ok" ? "ok" : "error" );
      await this.refresh();
    } catch ( error ) { App.showError( error.message ); }
  },

  fields( project ) {
    return {
      name: project.name , base_url: project.base_url , description: project.description ,
      icon: project.icon , color: project.color , listed: project.listed ,
      github_url: project.github_url || "" , board_url: project.board_url || "" , board_share_url: project.board_share_url || "",
    };
  },

  async onEdit( project ) {
    const before = this.fields( project );
    const saved = await Dom.form( {
      title: I18n.get( "catalog.edit_heading" ).replace( "{name}" , () => project.name ),
      fields: [
        { name: "name" , label: I18n.get( "catalog.name_label" ) , value: before.name , required: true , maxLength: 80 },
        { name: "base_url" , type: "url" , label: I18n.get( "catalog.url_label" ) , value: before.base_url , required: true , maxLength: 300 , help: I18n.get( "catalog.url_change_help" ) },
        { name: "description" , label: I18n.get( "catalog.description_label" ) , value: before.description , maxLength: 500 },
        { name: "icon" , type: "custom" , build: ( id ) => IconPicker.build( id , before.icon || IconPicker.fallback ) },
        { name: "color" , label: I18n.get( "catalog.color_label" ) , value: before.color , maxLength: 7 , placeholder: "#0d6efd" },
        { name: "github_url" , type: "url" , label: I18n.get( "catalog.github_label" ) , value: before.github_url , maxLength: 300 , placeholder: I18n.get( "catalog.github_placeholder" ) },
        { name: "board_url" , type: "url" , label: I18n.get( "catalog.board_label" ) , value: before.board_url , maxLength: 300 , placeholder: I18n.get( "catalog.board_placeholder" ) , help: I18n.get( "catalog.links_help" ) },
        { name: "board_share_url" , type: "url" , label: I18n.get( "catalog.share_label" ) , value: before.board_share_url , maxLength: 500 , help: I18n.get( "catalog.share_help" ) },
        { name: "listed" , type: "checkbox" , label: I18n.get( "catalog.listed_label" ) , value: before.listed },
      ],
      save: ( values ) => Api.editProject( project.id , values ),
    } );
    if ( saved === null ) return;
    if ( saved.keys_dropped ) Dom.toast( I18n.get( "catalog.keys_dropped" ) , "error" );
    // A changed address dropped the keys, which undo cannot bring back, so
    // only an edit that kept them is undoable.
    if ( !saved.keys_dropped ) {
      const after = this.fields( saved.project );
      Undo.record( {
        label: I18n.get( "catalog.undo_edit" ),
        undo: async () => { await Api.editProject( project.id , before ); await this.refresh(); },
        redo: async () => { await Api.editProject( project.id , after ); await this.refresh(); },
      } );
    }
    await this.refresh();
  },

  async onKey( project ) {
    const saved = await Dom.form( {
      title: I18n.get( "catalog.key_heading" ).replace( "{name}" , () => project.name ),
      fields: [ { name: "admin_key" , type: "password" , required: true , maxLength: 400 ,
        label: I18n.get( "catalog.key_label" ) , help: I18n.get( "catalog.key_help" ) } ],
      save: ( values ) => Api.setProjectKey( project.id , values.admin_key ),
    } );
    if ( saved === null ) return;
    Dom.toast( I18n.get( "catalog.key_saved" ) , "ok" );
    await this.refresh();
  },

  async onDelete( project ) {
    try {
      await Undo.run( {
        label: I18n.get( "catalog.undo_delete" ).replace( "{name}" , () => project.name ),
        toast: true,
        do: async () => { await Api.deleteProject( project.id ); await this.refresh(); },
        undo: async () => { await Api.restoreProject( project.id ); await this.refresh(); },
      } );
      if ( typeof Access !== "undefined" ) await Access.fillProjects();
    } catch ( error ) { App.showError( error.message ); }
  },
};
