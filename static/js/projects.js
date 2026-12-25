// The Projects screen: every project you may use, as tiles. The ones you are
// on come first (recently opened first, or by name) with an Open button, then the
// ones you could join. Open goes straight to the project's address; Sign in
// asks the portal for a fresh login link to it, which is how anyone signed
// out of a project gets back in. (The portal cannot see whether you are
// signed in there: each app's cookie and headers keep it to that app.)
// app.js calls Projects.init( me ) once it knows who is signed in.
//
// The list is small (a portal has tens of projects, not thousands), so it is
// loaded whole and searched here, which keeps typing in the search box instant.
const Projects = {
  me: null,
  all: [],

  async init( me ) {
    this.me = me;
    // Through a view link, or for a viewer, the server refuses every write
    // and every login link (403), so the tiles offer only what reads: Open,
    // which is a plain link to the project's address, and its board and code.
    this.readOnly = Boolean( me.viewing ) || me.role === "viewer";
    Dom.typed( Dom.get( "projects-search" ) , () => this.render() );
    Dom.get( "projects-tag" ).addEventListener( "change" , () => this.render() );
    Dom.get( "projects-favorites" ).addEventListener( "change" , () => this.render() );
    // The sort is remembered in this browser only; nothing breaks without it.
    const sort = Dom.get( "projects-sort" );
    try { if ( localStorage.getItem( "projects-sort" ) === "name" ) sort.value = "name"; } catch ( error ) { /* storage off */ }
    sort.addEventListener( "change" , () => {
      try { localStorage.setItem( "projects-sort" , sort.value ); } catch ( error ) { /* storage off */ }
      this.render();
    } );
    // Back on the screen (from Catalog, say): the list may have changed.
    window.addEventListener( "nav" , () => {
      if ( Nav.current() === "projects" ) this.refresh();
    } );
    await this.refresh();
  },

  async refresh() {
    const rows = [];
    let offset = 0;
    for ( ;; ) {
      const page = await Api.listProjects( offset );
      rows.push( ...page.projects );
      if ( page.next === null || page.next === undefined ) break;
      offset = page.next;
    }
    this.all = rows;
    this.fillTags();
    this.render();
  },

  // The tag filter offers every tag in use, and keeps the one picked.
  fillTags() {
    const select = Dom.get( "projects-tag" );
    const picked = select.value;
    const tags = [ ...new Set( this.all.flatMap( ( project ) => project.tags ) ) ].sort();
    const options = [ Dom.el( "option" , { text: I18n.get( "projects.all_tags" ) , attrs: { value: "" } } ) ];
    tags.forEach( ( tag ) => options.push( Dom.el( "option" , { text: tag , attrs: { value: tag } } ) ) );
    Dom.swap( select , ...options );
    select.value = tags.includes( picked ) ? picked : "";
    Dom.show( Dom.get( "projects-tag-field" ) , tags.length > 0 );
  },

  matches( project ) {
    const query = Dom.get( "projects-search" ).value.trim().toLowerCase();
    const tag = Dom.get( "projects-tag" ).value;
    const favorites = Dom.get( "projects-favorites" ).checked;
    if ( favorites && !project.favorite ) return false;
    if ( tag !== "" && !project.tags.includes( tag ) ) return false;
    if ( query === "" ) return true;
    return ( project.name + " " + project.description + " " + project.tags.join( " " ) ).toLowerCase().includes( query );
  },

  // Recently opened first (never opened last, by name), or by name alone.
  sorted( projects ) {
    const byName = ( a , b ) => a.name.localeCompare( b.name , undefined , { sensitivity: "base" } );
    if ( Dom.get( "projects-sort" ).value === "name" ) return projects.slice().sort( byName );
    const opened = ( project ) => project.last_opened_at ? Date.parse( project.last_opened_at ) : 0;
    return projects.slice().sort( ( a , b ) => ( opened( b ) - opened( a ) ) || byName( a , b ) );
  },

  render() {
    const shown = this.sorted( this.all.filter( ( project ) => this.matches( project ) ) );
    const mine = shown.filter( ( project ) => project.member );
    const available = shown.filter( ( project ) => !project.member );
    Dom.swap( Dom.get( "my-projects" ) , ...mine.map( ( project ) => this.tile( project ) ) );
    Dom.swap( Dom.get( "available-projects" ) , ...available.map( ( project ) => this.tile( project ) ) );
    const narrowed = shown.length !== this.all.length;
    const mineEmpty = Dom.get( "my-projects-empty" );
    const emptyKey = narrowed ? "ui.no_matches" : this.all.length === 0 ? "projects.none" : "projects.mine_empty";
    Dom.text( mineEmpty , I18n.get( emptyKey ) );
    Dom.show( mineEmpty , mine.length === 0 );
    Dom.show( Dom.get( "available-projects-card" ) , available.length > 0 );
  },

  // The project's own favicon when the portal found one (icon_url), else
  // the icon an admin chose. A favicon that fails to load falls back too.
  icon( project ) {
    const name = /^[a-z0-9-]+$/.test( project.icon || "" ) ? project.icon : "app-indicator";
    const chosen = Dom.el( "i" , { class: "bi bi-" + name } );
    const holder = Dom.el( "span" , {
      class: "project-icon",
      attrs: { "aria-hidden": "true" },
      children: [ chosen ],
    } );
    if ( /^#[0-9a-fA-F]{6}$/.test( project.color || "" ) ) holder.style.setProperty( "--project-color" , project.color );
    if ( /^\/project-icons\/\d+\?v=[0-9a-f]+$/.test( project.icon_url || "" ) ) {
      const image = Dom.el( "img" , { attrs: { src: project.icon_url , alt: "" , width: "28" , height: "28" , decoding: "async" } } );
      image.addEventListener( "error" , () => {
        image.replaceWith( chosen );
        holder.classList.remove( "has-favicon" );
      } );
      chosen.replaceWith( image );
      holder.classList.add( "has-favicon" );
    }
    return holder;
  },

  // The project's code, as a GitHub mark under its icon.
  github( project ) {
    if ( !/^https?:\/\//.test( project.github_url || "" ) ) return null;
    return Dom.el( "a" , {
      class: "project-github link-secondary",
      attrs: {
        href: project.github_url , target: "_blank" , rel: "noopener noreferrer" ,
        title: I18n.get( "projects.github_hint" ) , "aria-label": project.name + ": " + I18n.get( "projects.github_button" ),
      },
      children: [ Dom.el( "i" , { class: "bi bi-github" , attrs: { "aria-hidden": "true" } } ) ],
    } );
  },

  health( project ) {
    if ( !project.health ) return null;
    const up = project.health === "up";
    const text = I18n.get( up ? "projects.health_up" : "projects.health_down" );
    return Dom.el( "span" , {
      class: "project-health " + ( up ? "text-success" : "text-danger" ),
      attrs: { title: text },
      children: [
        Dom.el( "i" , { class: "bi " + ( up ? "bi-circle-fill" : "bi-exclamation-circle-fill" ) , attrs: { "aria-hidden": "true" } } ),
        Dom.el( "span" , { class: "visually-hidden" , text: text } ),
      ],
    } );
  },

  tile( project ) {
    const badges = [];
    if ( !project.listed ) badges.push( Dom.badge( I18n.get( "projects.badge_hidden" ) , "secondary" ) );
    if ( project.own_key ) badges.push( Dom.badge( I18n.get( "projects.badge_own_key" ) , "info" ) );

    const title = Dom.el( "div" , { class: "d-flex align-items-start gap-2" , children: [
      Dom.el( "div" , { class: "project-icons" , children: [ this.icon( project ) , this.github( project ) ].filter( Boolean ) } ),
      Dom.el( "div" , { class: "flex-grow-1 min-w-0" , children: [
        Dom.el( "h4" , { class: "h6 mb-1 text-break" , children: [
          Dom.el( "span" , { text: project.name } ),
          project.favorite && project.member ? Dom.el( "i" , { class: "bi bi-star-fill text-warning ms-1 project-starred" , attrs: { title: I18n.get( "projects.unstar" ) , "aria-label": I18n.get( "projects.unstar" ) } } ) : null,
        ].filter( Boolean ) } ),
        this.address( project ),
      ] } ),
    ] } );

    const body = [ title ];
    if ( badges.length ) body.push( Dom.el( "div" , { class: "d-flex flex-wrap gap-1 mt-2" , children: badges } ) );
    if ( project.description ) body.push( Dom.el( "p" , { class: "small mt-2 mb-0" , text: project.description } ) );
    if ( project.member && project.remote_name ) {
      body.push( Dom.el( "p" , { class: "small text-body-secondary mt-2 mb-0" ,
        text: I18n.get( "projects.signed_in_as" ).replace( "{name}" , () => project.remote_name ) } ) );
    }
    if ( project.tags.length ) {
      body.push( Dom.el( "div" , { class: "d-flex flex-wrap gap-1 mt-2" , children:
        project.tags.map( ( tag ) => Dom.el( "span" , { class: "badge rounded-pill text-bg-light border" , text: tag } ) ) } ) );
    }

    // The main buttons along the bottom; everything else in one menu above
    // the status light, which a right-click on the tile also opens.
    const actions = project.member ? this.memberActions( project ) : this.joinActions( project );
    const menu = actions.menu.length ? Dom.rowMenu( project.name , actions.menu ) : null;
    const side = Dom.el( "div" , { class: "project-side" , children: [
      menu,
      this.health( project ),
    ].filter( Boolean ) } );
    const tile = Dom.el( "article" , { class: "card h-100 project-tile" , attrs: { "aria-label": project.name } , children: [
        Dom.el( "div" , { class: "card-body d-flex gap-2" , children: [
          Dom.el( "div" , { class: "flex-grow-1 min-w-0" , children: body } ),
          side,
        ] } ),
        actions.main.length ? Dom.el( "div" , { class: "card-footer bg-transparent d-flex flex-wrap align-items-center gap-1 gap-sm-2" , children: actions.main } ) : null,
      ].filter( Boolean ) } );
    if ( menu ) this.onRightClick( tile , menu );
    return Dom.el( "div" , { class: "col" , children: [ tile ] } );
  },

  // A right-click anywhere on the tile opens its menu, except on a link or a
  // field, where the browser's own menu (copy link, paste) is the useful one.
  onRightClick( tile , menu ) {
    tile.addEventListener( "contextmenu" , ( event ) => {
      if ( event.target.closest( "a[href], input, textarea, .dropdown-menu" ) ) return;
      event.preventDefault();
      const toggle = menu.querySelector( "[data-bs-toggle='dropdown']" );
      bootstrap.Dropdown.getOrCreateInstance( toggle ).show();
      toggle.focus( { preventScroll: true } );
    } );
  },

  // One entry of a tile's menu: an icon and its words, a button or a link.
  menuItem( icon , text , action ) {
    const children = [ Dom.el( "i" , { class: "bi " + icon + " me-2" , attrs: { "aria-hidden": "true" } } ) , Dom.el( "span" , { text: text } ) ];
    if ( typeof action === "string" ) {
      return Dom.el( "a" , { attrs: { href: action , target: "_blank" , rel: "noopener noreferrer" } , children: children } );
    }
    return Dom.el( "button" , { attrs: { type: "button" } , children: children , on: { click: action } } );
  },

  joinActions( project ) {
    if ( this.readOnly ) return { main: [] , menu: this.linkItems( project ) };
    const join = Dom.el( "button" , {
      class: "btn btn-primary btn-sm",
      attrs: { type: "button" },
      children: [ Dom.el( "i" , { class: "bi bi-plus-lg me-1" , attrs: { "aria-hidden": "true" } } ) , Dom.el( "span" , { text: I18n.get( "projects.join_button" ) } ) ],
      on: { click: () => this.go( () => Api.joinProject( project.id ) ) },
    } );
    if ( !project.ready ) {
      join.classList.add( "disabled" );
      join.setAttribute( "aria-disabled" , "true" );
      join.title = I18n.get( "projects.not_ready" );
    }
    const menu = [
      ...this.linkItems( project ),
      this.menuItem( "bi-key" , I18n.get( "projects.own_key_button" ) , () => this.onOwnKey( project ) ),
    ];
    return { main: [ join ] , menu: menu };
  },

  // The project's address, as a link to it. A member's click counts as
  // opening it, as Open does.
  address( project ) {
    const link = Dom.el( "a" , {
      class: "small link-secondary text-break",
      text: project.base_url.replace( /^https?:\/\// , "" ),
      attrs: { href: project.base_url , target: "_blank" , rel: "noopener noreferrer" , title: I18n.get( "projects.address_hint" ) },
    } );
    if ( project.member ) this.onFollow( link , project );
    return Dom.el( "div" , { children: [ link ] } );
  },

  // A plain link to the project opens it as the browser left it, usually
  // still signed in; the portal only notes it for "recently opened". Plain
  // links also let Cmd/Ctrl-click and middle-click open it in a background
  // tab, which a page cannot do by itself.
  onFollow( link , project ) {
    if ( this.readOnly ) return;
    const mark = () => { Api.markProjectOpened( project.id ).then( ( answer ) => this.replace( answer.project ) ).catch( () => {} ); };
    link.addEventListener( "click" , mark );
    link.addEventListener( "auxclick" , ( event ) => { if ( event.button === 1 ) mark(); } );
  },

  memberActions( project ) {
    const open = Dom.el( "a" , {
      class: "btn btn-primary btn-sm",
      attrs: { href: project.base_url , target: "_blank" , rel: "noopener noreferrer" , title: I18n.get( "projects.open_hint" ) },
      children: [ Dom.el( "i" , { class: "bi bi-box-arrow-up-right me-1" , attrs: { "aria-hidden": "true" } } ) , Dom.el( "span" , { text: I18n.get( "projects.open_button" ) } ) ],
    } );
    this.onFollow( open , project );
    if ( this.readOnly ) return { main: [ open ] , menu: this.linkItems( project ) };
    const signIn = Dom.el( "button" , {
      class: "btn btn-outline-primary btn-sm",
      attrs: { type: "button" , title: I18n.get( "projects.sign_in_hint" ) },
      children: [ Dom.el( "i" , { class: "bi bi-box-arrow-in-right me-1" , attrs: { "aria-hidden": "true" } } ) , Dom.el( "span" , { text: I18n.get( "projects.sign_in_button" ) } ) ],
      on: { click: () => this.go( () => Api.openProject( project.id ) ) },
    } );
    const leave = this.menuItem( "bi-box-arrow-left" , I18n.get( "projects.leave_button" ) , () => this.onLeave( project ) );
    leave.classList.add( "btn-outline-danger" );
    const menu = [
      ...this.linkItems( project ),
      this.menuItem( project.favorite ? "bi-star-fill text-warning" : "bi-star" , I18n.get( project.favorite ? "projects.unstar" : "projects.star" ) , () => this.onStar( project ) ),
      this.menuItem( "bi-link-45deg" , I18n.get( "projects.new_link_button" ) , () => this.onNewLink( project ) ),
      this.menuItem( "bi-tags" , I18n.get( "projects.tags_button" ) , () => this.onTags( project ) ),
      project.own_key
        ? this.menuItem( "bi-key-fill" , I18n.get( "projects.own_key_remove" ) , () => this.onRemoveOwnKey( project ) )
        : this.menuItem( "bi-key" , I18n.get( "projects.own_key_button" ) , () => this.onOwnKey( project ) ),
      leave,
    ];
    return { main: [ open , signIn ] , menu: menu };
  },

  // The project's board and code, when an admin gave their links.
  linkItems( project ) {
    const items = [];
    if ( /^https?:\/\//.test( project.board_share_url || "" ) ) items.push( this.menuItem( "bi-kanban" , I18n.get( "projects.board_button" ) , project.board_share_url ) );
    if ( /^https?:\/\//.test( project.github_url || "" ) ) items.push( this.menuItem( "bi-github" , I18n.get( "projects.github_button" ) , project.github_url ) );
    return items;
  },

  // Asks for a link and opens it in a new tab, so the portal stays where it
  // is. The tab has to be opened now, before the await, or the browser takes
  // it for a popup. Where the browser blocks it anyway, this tab goes there.
  // The browser decides whether the new tab comes to the front; focus() only
  // asks to stay here.
  async go( ask ) {
    const tab = window.open( "about:blank" , "_blank" );
    if ( tab ) window.focus();
    try {
      const answer = await ask();
      if ( tab ) {
        tab.opener = null;
        tab.location.href = answer.login_url;
        await this.refresh();
      } else {
        window.location.assign( answer.login_url );
      }
    } catch ( error ) {
      if ( tab ) tab.close();
      App.showError( error.message );
      await this.refresh();
    }
  },

  // The same fresh link Open makes, put on the clipboard instead of opened:
  // for signing in on another device or browser. Safari only lets a page
  // write the clipboard during the click, so the write starts now with the
  // link still to come (a ClipboardItem holding a promise); browsers without
  // that get writeText once it arrives, and failing both the link is shown
  // to copy by hand.
  async onNewLink( project ) {
    const asked = Api.openProject( project.id ).then( ( answer ) => answer.login_url );
    asked.catch( () => {} );
    let copied = false;
    try {
      if ( window.ClipboardItem && navigator.clipboard && navigator.clipboard.write ) {
        const blob = asked.then( ( url ) => new Blob( [ url ] , { type: "text/plain" } ) );
        await navigator.clipboard.write( [ new ClipboardItem( { "text/plain": blob } ) ] );
        copied = true;
      }
    } catch ( error ) { /* falls through to the next way */ }
    let url;
    try {
      url = await asked;
    } catch ( error ) {
      App.showError( error.message );
      await this.refresh();
      return;
    }
    if ( !copied ) {
      try {
        await navigator.clipboard.writeText( url );
        copied = true;
      } catch ( error ) { /* shown below instead */ }
    }
    if ( copied ) Dom.toast( I18n.get( "projects.new_link_copied" ) , "ok" );
    else await this.showLink( project , url );
    await this.refresh();
  },

  showLink( project , url ) {
    return Dom.handOver( {
      show: true , value: url ,
      title: I18n.get( "projects.new_link_heading" ).replace( "{name}" , () => project.name ),
      label: I18n.get( "projects.new_link_label" ),
      help: I18n.get( "projects.new_link_help" ),
    } );
  },

  find( id ) {
    return this.all.find( ( project ) => project.id === id );
  },

  // Changes one tile in place from the card the server answered.
  replace( card ) {
    const index = this.all.findIndex( ( project ) => project.id === card.id );
    if ( index >= 0 ) this.all[ index ] = card;
    this.fillTags();
    this.render();
  },

  async onStar( project ) {
    const before = project.favorite;
    const set = async ( value ) => this.replace( ( await Api.favoriteProject( project.id , value ) ).project );
    try {
      await Undo.run( {
        label: I18n.get( before ? "projects.undo_unstar" : "projects.undo_star" ),
        do: () => set( !before ),
        undo: () => set( before ),
      } );
    } catch ( error ) { App.showError( error.message ); }
  },

  async onTags( project ) {
    const before = project.tags.slice();
    const set = async ( tags ) => this.replace( ( await Api.tagProject( project.id , tags ) ).project );
    const saved = await Dom.form( {
      title: I18n.get( "projects.tags_heading" ).replace( "{name}" , () => project.name ),
      fields: [ { name: "tags" , label: I18n.get( "projects.tags_label" ) , help: I18n.get( "projects.tags_help" ) , value: before.join( ", " ) , maxLength: 330 } ],
      save: ( values ) => set( values.tags.split( "," ).map( ( tag ) => tag.trim() ).filter( Boolean ) ),
    } );
    if ( saved === null ) return;
    const after = this.find( project.id ).tags.slice();
    Undo.record( { label: I18n.get( "projects.undo_tags" ) , undo: () => set( before ) , redo: () => set( after ) } );
  },

  async onLeave( project ) {
    try {
      await Undo.run( {
        label: I18n.get( "projects.undo_leave" ).replace( "{name}" , () => project.name ),
        toast: true,
        do: async () => {
          await Api.leaveProject( project.id );
          await this.refresh();
        },
        undo: async () => this.replace( ( await Api.restoreProjectMembership( project.id ) ).project ),
      } );
    } catch ( error ) { App.showError( error.message ); }
  },

  // Your own key on that project: the way in for an account the portal's key
  // cannot make links for (the project's owner, its admins), or one you had
  // before the portal. The key is sent once and never shown again.
  async onOwnKey( project ) {
    const saved = await Dom.form( {
      title: I18n.get( "projects.own_key_heading" ).replace( "{name}" , () => project.name ),
      fields: [ {
        name: "key" , type: "password" , required: true , maxLength: 400 ,
        label: I18n.get( "projects.own_key_label" ) , help: I18n.get( "projects.own_key_help" ),
      } ],
      save: ( values ) => Api.setOwnProjectKey( project.id , values.key ),
    } );
    if ( saved === null ) return;
    Dom.toast( I18n.get( "projects.own_key_saved" ).replace( "{name}" , () => saved.remote_name ) , "ok" );
    await this.refresh();
  },

  async onRemoveOwnKey( project ) {
    if ( !( await Dom.confirm( I18n.get( "projects.own_key_remove_confirm" ) ) ) ) return;
    try {
      await Api.removeOwnProjectKey( project.id );
      await this.refresh();
    } catch ( error ) { App.showError( error.message ); }
  },
};
