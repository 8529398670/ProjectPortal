// Every call to the server goes through here, so the things that are easy to
// forget -- sending the cookie, attaching the CSRF token, turning a non-2xx
// response into a real Error -- happen once instead of at each call site.
const Api = {
  csrfToken: null,

  async request( path , options ) {
    const settings = options || {};
    let response;
    try {
      response = await fetch( path , {
        method: settings.method || "GET",
        // The session cookie is the only credential; without this an
        // authenticated request silently arrives as an anonymous one.
        credentials: "same-origin",
        headers: settings.headers || { "Content-Type": "application/json" },
        body: settings.raw || ( settings.body ? JSON.stringify( settings.body ) : undefined ),
      } );
    } catch ( networkError ) {
      // Never reached the server, so only the browser can log it. Its own
      // words for this ("Failed to fetch") mean nothing to anyone reading them.
      Track.failed( path , 0 );
      throw new Error( I18n.get( "errors.network" ) || networkError.message );
    }

    // Which build answered: a page left open across a deploy hears about it
    // here (fresh.js). Not every page loads fresh.js.
    if ( typeof Fresh !== "undefined" ) Fresh.heard( response.headers.get( "X-App-Version" ) );

    let payload = {};
    try {
      payload = await response.json();
    } catch ( parseError ) {
      payload = {};
    }

    if ( !response.ok ) {
      if ( response.status >= 500 ) Track.failed( path , response.status );
      // 401 only ever means "no session": a wrong password is a 400 and a
      // wrong code a 403. Api.me() reports it instead, for the page to decide.
      if ( response.status === 401 && path !== "/api/me" && App.currentUser ) this.sessionEnded();
      const error = new Error( this.failureText( payload , response ) );
      error.status = response.status;
      // The whole body, for callers that need more than the code (the
      // Settings screen's problems list, a 409's current version).
      error.payload = payload;
      throw error;
    }
    return payload;
  },

  // The session is gone (it expired, or was signed out from another device), so
  // nothing on this page can work. Say so, rather than leaving every button to
  // fail one at a time.
  sessionEnded() {
    window.location.replace( "/signed-out/ended" );
  },

  // A failure on the server's side comes with a reference, which is the one
  // thing that lets whoever reads it out be matched to a line in the log.
  failureText( payload , response ) {
    // No words at all (HTTP/2 has no status text, and a proxy in front may
    // answer with its own page): the status is still worth saying.
    const status = I18n.get( "errors.status" );
    const text = payload.error || response.statusText || ( status ? status.replace( "{status}" , response.status ) : "" );
    if ( !payload.request_id ) return text;
    const worded = I18n.get( "errors.reference" );
    return worded ? worded.replace( "{reference}" , payload.request_id ) : text;
  },

  // Any state-changing call carries the per-session CSRF token in the body.
  // Wrapping it here means a new endpoint cannot forget it.
  async post( path , body ) {
    return this.request( path , {
      method: "POST",
      body: Object.assign( {} , body || {} , { csrf_token: this.csrfToken } ),
    } );
  },

  async me() {
    try {
      const payload = await this.request( "/api/me" );
      this.csrfToken = payload.csrf_token;
      return payload;
    } catch ( error ) {
      if ( error.status === 401 ) return { authenticated: false };
      throw error;
    }
  },

  // The one POST with no CSRF token: there is no session yet to hold one.
  // The server guards it by requiring this JSON body instead -- see the
  // login route on the server side.
  login( credential ) {
    return this.request( "/api/login" , { method: "POST" , body: { credential: credential } } );
  },

  // What the signed-out page needs: whether passwords are on, and the salt.
  loginOptions() { return this.request( "/api/login/options" ); },

  // Signing in by password, and giving the code an account with two-factor
  // on is asked for. No session yet, so the same rule as login().
  passwordLogin( username , digest ) {
    return this.request( "/api/login/password" , { method: "POST" , body: { username: username , password_digest: digest } } );
  },
  finishSignIn( challenge , code ) {
    return this.request( "/api/login/two-factor" , { method: "POST" , body: { challenge: challenge , code: code } } );
  },

  // Invite links: no session yet either, so the same JSON-body rule as
  // login() applies. The credential always goes in the body.
  joinInfo( credential )                { return this.request( "/api/join/info" , { method: "POST" , body: { credential: credential } } ); },
  joinMatch( credential , name )        { return this.request( "/api/join/match" , { method: "POST" , body: { credential: credential , display_name: name } } ); },
  joinCreate( credential , name )       { return this.request( "/api/join/create" , { method: "POST" , body: { credential: credential , display_name: name } } ); },
  joinClaim( credential , userId , pin ) {
    return this.request( "/api/join/claim" , { method: "POST" , body: { credential: credential , user_id: userId , pin: pin || "" } } );
  },

  // expect is the name the caller believes is stored. The server refuses
  // with a 409 when it is not, so an undo never overwrites a rename made
  // somewhere else in the meantime.
  rename( displayName , expect ) {
    const body = { display_name: displayName };
    if ( expect !== undefined ) body.expect = expect;
    return this.post( "/api/account/rename" , body );
  },
  setPin( pin )                { return this.post( "/api/account/pin" , { pin: pin } ); },
  // The whole set of changed keys; {} puts them all back. See shortcuts.js.
  setShortcuts( shortcuts )    { return this.post( "/api/account/shortcuts" , { shortcuts: shortcuts } ); },
  // Your whole list of themes (null: back to the defaults), the built-in
  // themes it has seen and the one you use; or only the one you use. See theme.js.
  setThemes( themes , id , builtins ) { return this.post( "/api/account/themes" , { themes: themes , theme_id: id , builtins: builtins || 0 } ); },
  setTheme( id )               { return this.post( "/api/account/theme" , { theme_id: id } ); },
  setThemeShare( on )          { return this.post( "/api/account/theme-share" , { on: on } ); },
  sendTheme( theme )           { return this.post( "/api/account/theme/send" , { theme: theme } ); },
  // The themes everyone without their own list sees; null is the built-in ones.
  themeDefaults()              { return this.request( "/api/admin/theme-defaults" ); },
  setThemeDefaults( themes , builtins ) { return this.post( "/api/admin/theme-defaults" , { themes: themes , builtins: builtins || 0 } ); },
  // digest is what password.js derived; the password itself is never sent.
  // An empty digest removes the password.
  setPassword( username , digest , code ) {
    return this.post( "/api/account/password" , { username: username , password_digest: digest , code: code } );
  },
  startTwoFactor()             { return this.post( "/api/account/two-factor/start" ); },
  confirmTwoFactor( code )     { return this.post( "/api/account/two-factor/confirm" , { code: code } ); },
  disableTwoFactor( code )     { return this.post( "/api/account/two-factor/disable" , { code: code } ); },
  // options is LoginLinks.body: how often and how long the link works.
  createMyLoginLink( options ) { return this.post( "/api/account/login-link" , options ); },
  cancelMyLoginLink()          { return this.post( "/api/account/login-link/cancel" ); },
  logout()                     { return this.post( "/api/logout" ); },
  // The one POST with no CSRF token, like login: opening a view link spends it.
  // auto is the page opening it with no button pressed; a link not made for
  // that answers 409 and spends nothing.
  openView( credential , auto ) {
    const body = { credential: credential };
    if ( auto ) body.auto = true;
    return this.request( "/api/view" , { method: "POST" , body: body } );
  },
  // View links: this account shown read-only to whoever holds the link.
  // options is ViewLinks.body: label, uses and expiry, with defaults left out.
  viewLinks()                  { return this.request( "/api/account/view-links" ); },
  createViewLink( options )    { return this.post( "/api/account/view-links" , options ); },
  revokeViewLink( linkId )     { return this.post( "/api/account/view-links/" + encodeURIComponent( linkId ) + "/revoke" ); },
  userViewLinks( userId )      { return this.request( "/api/admin/users/" + userId + "/view-links" ); },
  createUserViewLink( userId , options ) { return this.post( "/api/admin/users/" + userId + "/view-links" , options ); },
  revokeUserViewLink( userId , linkId ) {
    return this.post( "/api/admin/users/" + userId + "/view-links/" + encodeURIComponent( linkId ) + "/revoke" );
  },
  // Mirrors (admin only): one account's data kept copied into another's.
  mirrors( userId )            { return this.request( "/api/admin/mirrors" + this.query( { user_id: userId } ) ); },
  createMirror( fromUserId , toUserId , twoWay , onNameClash ) {
    return this.post( "/api/admin/mirrors" , { from_user_id: fromUserId , to_user_id: toUserId , two_way: twoWay , on_name_clash: onNameClash } );
  },
  syncMirror( mirrorId )       { return this.post( "/api/admin/mirrors/" + encodeURIComponent( mirrorId ) + "/sync" ); },
  deleteMirror( mirrorId , removeCopies ) {
    return this.post( "/api/admin/mirrors/" + encodeURIComponent( mirrorId ) + "/delete" , { remove_copies: removeCopies } );
  },
  listTeam( offset )           { return this.request( "/api/team" + this.query( { offset: offset } ) ); },
  // params is what Pager.params answers: the table's sort and search, or nothing.
  listUsers( offset , params ) { return this.request( "/api/admin/users" + this.query( { offset: offset , ...params } ) ); },
  userSessions( userId , offset ) { return this.request( "/api/admin/users/" + userId + "/sessions" + this.query( { offset: offset } ) ); },
  revokeUserSession( userId , sessionId ) {
    return this.post( "/api/admin/users/" + userId + "/sessions/" + encodeURIComponent( sessionId ) + "/revoke" );
  },
  createUser( name , role , options ) { return this.post( "/api/admin/users" , Object.assign( { display_name: name , role: role } , options ) ); },
  renameUser( userId , name , expect ) { return this.post( "/api/admin/users/" + userId + "/rename" , { display_name: name , expect: expect } ); },
  setUserRole( userId , role ) { return this.post( "/api/admin/users/" + userId + "/role" , { role: role } ); },
  setUserExpiry( userId , expiresAt ) { return this.post( "/api/admin/users/" + userId + "/expiry" , { expires_at: expiresAt } ); },
  duplicateUser( userId , body )  { return this.post( "/api/admin/users/" + userId + "/duplicate" , body ); },
  importUserData( userId , body ) { return this.post( "/api/admin/users/" + userId + "/import-from" , body ); },
  mergeUser( userId , body ) { return this.post( "/api/admin/users/" + userId + "/merge-from" , body ); },
  reissueLogin( userId , options ) { return this.post( "/api/admin/users/" + userId + "/reissue-login" , options ); },
  cancelLoginLink( userId )    { return this.post( "/api/admin/users/" + userId + "/cancel-login-link" ); },
  setDisabled( userId , flag ) { return this.post( "/api/admin/users/" + userId + "/disabled" , { disabled: flag } ); },
  revokeAccess( userId )       { return this.post( "/api/admin/users/" + userId + "/revoke-access" ); },
  deleteUser( userId )         { return this.post( "/api/admin/users/" + userId + "/delete" ); },
  resetTwoFactor( userId )     { return this.post( "/api/admin/users/" + userId + "/reset-two-factor" ); },
  setPasswordAccess( userId , allowed ) {
    return this.post( "/api/owner/users/" + userId + "/password-access" , { allowed: allowed } );
  },
  // The portal: your projects, and the admin's catalog (projects.js,
  // catalog.js, access.js).
  listProjects( offset )         { return this.request( "/api/projects" + this.query( { offset: offset } ) ); },
  joinProject( id )              { return this.post( "/api/projects/" + id + "/join" ); },
  openProject( id )              { return this.post( "/api/projects/" + id + "/open" ); },
  markProjectOpened( id )        { return this.post( "/api/projects/" + id + "/opened" ); },
  favoriteProject( id , value )  { return this.post( "/api/projects/" + id + "/favorite" , { favorite: value } ); },
  tagProject( id , tags )        { return this.post( "/api/projects/" + id + "/tags" , { tags: tags } ); },
  leaveProject( id )             { return this.post( "/api/projects/" + id + "/leave" ); },
  restoreProjectMembership( id ) { return this.post( "/api/projects/" + id + "/restore" ); },
  setOwnProjectKey( id , key )   { return this.post( "/api/projects/" + id + "/own-key" , { key: key } ); },
  removeOwnProjectKey( id )      { return this.post( "/api/projects/" + id + "/own-key/remove" ); },
  listCatalog( offset , params ) { return this.request( "/api/admin/projects" + this.query( { offset: offset , ...params } ) ); },
  createProject( fields )        { return this.post( "/api/admin/projects" , fields ); },
  editProject( id , fields )     { return this.post( "/api/admin/projects/" + id + "/edit" , fields ); },
  setProjectKey( id , key )      { return this.post( "/api/admin/projects/" + id + "/key" , { admin_key: key } ); },
  checkProject( id )             { return this.post( "/api/admin/projects/" + id + "/check" ); },
  rotateProjectKey( id )         { return this.post( "/api/admin/projects/" + id + "/rotate-key" ); },
  deleteProject( id )            { return this.post( "/api/admin/projects/" + id + "/delete" ); },
  restoreProject( id )           { return this.post( "/api/admin/projects/" + id + "/restore" ); },
  userProjects( userId , offset , params ) { return this.request( "/api/admin/users/" + userId + "/projects" + this.query( { offset: offset , ...params } ) ); },
  projectAccess( id , offset , params ) { return this.request( "/api/admin/projects/" + id + "/access" + this.query( { offset: offset , ...params } ) ); },
  // onProject is what happens to their account on the project itself:
  // "keep", "disable" or "revoke" (Manage project, contract v2).
  setProjectAccess( id , userId , allowed , onProject ) {
    return this.post( "/api/admin/projects/" + id + "/access/" + userId , { allowed: allowed , on_project: onProject || "" } );
  },
  // options: { role , expires_in_days }, both optional.
  grantProject( id , userId , options ) { return this.post( "/api/admin/projects/" + id + "/grant/" + userId , options ); },
  // People across the catalog (people.js). An account is { project_id, remote_user_id }.
  people()                       { return this.request( "/api/admin/people" ); },
  syncPeople()                   { return this.post( "/api/admin/people/sync" ); },
  linkPeople( accounts , personId ) { return this.post( "/api/admin/people/link" , { accounts: accounts , person_id: personId || 0 } ); },
  unlinkPerson( account )        { return this.post( "/api/admin/people/unlink" , account ); },
  dismissPeople( a , b )         { return this.post( "/api/admin/people/dismiss" , { a: a , b: b } ); },
  mergePeople( into , from )     { return this.post( "/api/admin/people/merge" , { into: into , from: from } ); },
  editPerson( id , name , notes ) { return this.post( "/api/admin/people/" + id , { display_name: name , notes: notes } ); },
  createPersonPortalUser( id , body ) { return this.post( "/api/admin/people/" + id + "/portal-user" , body ); },
  remoteUsers( id , q , offset ) { return this.request( "/api/admin/projects/" + id + "/remote-users" + this.query( { q: q , offset: offset } ) ); },
  linkRemoteUser( id , userId , remoteUserId ) { return this.post( "/api/admin/projects/" + id + "/link/" + userId , { remote_user_id: remoteUserId } ); },
  removeProjectMember( id , userId , onProject ) {
    return this.post( "/api/admin/projects/" + id + "/members/" + userId + "/remove" , { on_project: onProject || "" } );
  },
  // Manage project (manage.js): an app's own accounts, invite links and keys.
  remoteUserPath( id , remoteUserId , action ) {
    return "/api/admin/projects/" + id + "/remote-users/" + remoteUserId + ( action ? "/" + action : "" );
  },
  createRemoteUser( id , fields )             { return this.post( "/api/admin/projects/" + id + "/remote-users" , fields ); },
  remoteLoginLink( id , remoteUserId )        { return this.post( this.remoteUserPath( id , remoteUserId , "login-link" ) ); },
  setRemoteRole( id , remoteUserId , role )   { return this.post( this.remoteUserPath( id , remoteUserId , "role" ) , { role: role } ); },
  setRemoteExpiry( id , remoteUserId , days ) { return this.post( this.remoteUserPath( id , remoteUserId , "expiry" ) , { expires_in_days: days } ); },
  setRemoteDisabled( id , remoteUserId , flag ) { return this.post( this.remoteUserPath( id , remoteUserId , "disabled" ) , { disabled: flag } ); },
  revokeRemoteAccess( id , remoteUserId )     { return this.post( this.remoteUserPath( id , remoteUserId , "revoke-access" ) ); },
  deleteRemoteUser( id , remoteUserId )       { return this.post( this.remoteUserPath( id , remoteUserId , "delete" ) ); },
  remoteInviteLinks( id )                     { return this.request( "/api/admin/projects/" + id + "/invite-links" ); },
  createRemoteInvite( id , fields )           { return this.post( "/api/admin/projects/" + id + "/invite-links" , fields ); },
  revokeRemoteInvite( id , linkId )           { return this.post( "/api/admin/projects/" + id + "/invite-links/" + encodeURIComponent( linkId ) + "/revoke" ); },
  remoteKeys( id , remoteUserId )             { return this.request( this.remoteUserPath( id , remoteUserId , "keys" ) ); },
  mintRemoteKey( id , remoteUserId , fields ) { return this.post( this.remoteUserPath( id , remoteUserId , "keys" ) , fields ); },
  revokeRemoteKey( id , keyId )               { return this.post( "/api/admin/projects/" + id + "/keys/" + encodeURIComponent( keyId ) + "/revoke" ); },
  // onProject "disable" or "revoke", on every project they are on.
  actOnProjectAccounts( userId , onProject )  { return this.post( "/api/admin/users/" + userId + "/project-accounts" , { on_project: onProject } ); },
  listInvites( offset , params ) { return this.request( "/api/admin/invite-links" + this.query( { offset: offset , ...params } ) ); },
  createInvite( label , maxUses , days , role ) {
    return this.post( "/api/admin/invite-links" , { label: label , max_uses: maxUses , days: days , role: role || "user" } );
  },
  renameInvite( linkId , label , expect ) {
    return this.post( "/api/admin/invite-links/" + encodeURIComponent( linkId ) + "/rename" , { label: label , expect: expect } );
  },
  // days left out keeps the expiry.
  setInviteLimits( linkId , maxUses , days ) {
    return this.post( "/api/admin/invite-links/" + encodeURIComponent( linkId ) + "/limits" , days === null ? { max_uses: maxUses } : { max_uses: maxUses , days: days } );
  },
  switchOnInvite( linkId )     { return this.post( "/api/admin/invite-links/" + encodeURIComponent( linkId ) + "/switch-on" ); },
  revokeInvite( linkId )       { return this.post( "/api/admin/invite-links/" + encodeURIComponent( linkId ) + "/revoke" ); },
  deleteInvite( linkId )       { return this.post( "/api/admin/invite-links/" + encodeURIComponent( linkId ) + "/delete" ); },
  restoreInvite( linkId )      { return this.post( "/api/admin/invite-links/" + encodeURIComponent( linkId ) + "/restore" ); },

  // API keys. createKey's expiresInDays is passed through as-is including null,
  // because the server reads absent as "use the default" and 0 as "never
  // expires" -- collapsing them here would lose the distinction.
  listKeys( offset , params )  { return this.request( "/api/keys" + this.query( { offset: offset , ...params } ) ); },
  createKey( name , role , expiresInDays ) {
    return this.post( "/api/keys" , { name: name , role: role , expires_in_days: expiresInDays } );
  },
  // expect is the name it is replacing: see Undo in the frontend reference.
  renameKey( keyId , name , expect ) {
    return this.post( "/api/keys/" + encodeURIComponent( keyId ) + "/rename" , { name: name , expect: expect } );
  },
  setKeyExpiry( keyId , days ) {
    return this.post( "/api/keys/" + encodeURIComponent( keyId ) + "/expiry" , { expires_in_days: days } );
  },
  // Whether one of your own keys may make a login link for your account.
  setKeySignIn( keyId , on ) {
    return this.post( "/api/keys/" + encodeURIComponent( keyId ) + "/sign-in" , { may_sign_in: on } );
  },
  revokeKey( keyId )           { return this.post( "/api/keys/" + encodeURIComponent( keyId ) + "/revoke" ); },
  deleteKey( keyId )           { return this.post( "/api/keys/" + encodeURIComponent( keyId ) + "/delete" ); },
  restoreKey( keyId )          { return this.post( "/api/keys/" + encodeURIComponent( keyId ) + "/restore" ); },
  listAllKeys( offset , params ) { return this.request( "/api/admin/keys" + this.query( { offset: offset , ...params } ) ); },
  createKeyFor( userId , name , role , expiresInDays ) {
    return this.post( "/api/admin/keys" , { user_id: userId , name: name , role: role , expires_in_days: expiresInDays } );
  },
  renameAnyKey( keyId , name , expect ) {
    return this.post( "/api/admin/keys/" + encodeURIComponent( keyId ) + "/rename" , { name: name , expect: expect } );
  },
  setAnyKeyExpiry( keyId , days ) {
    return this.post( "/api/admin/keys/" + encodeURIComponent( keyId ) + "/expiry" , { expires_in_days: days } );
  },
  revokeAnyKey( keyId )        { return this.post( "/api/admin/keys/" + encodeURIComponent( keyId ) + "/revoke" ); },
  deleteAnyKey( keyId )        { return this.post( "/api/admin/keys/" + encodeURIComponent( keyId ) + "/delete" ); },
  restoreAnyKey( keyId )       { return this.post( "/api/admin/keys/" + encodeURIComponent( keyId ) + "/restore" ); },

  // Groups and control apps (portal contract v4, groups.js): the owner's
  // control session's alone, a 404 to anyone else.
  controlApps()                { return this.request( "/api/owner/apps" ); },
  addControlApp( name , baseURL , key ) {
    return this.post( "/api/owner/apps" , { name: name , base_url: baseURL , control_key: key } );
  },
  controlAppPath( id , verb )  { return "/api/owner/apps/" + encodeURIComponent( id ) + "/" + verb; },
  setControlKey( id , key )    { return this.post( this.controlAppPath( id , "key" ) , { control_key: key } ); },
  checkControlApp( id )        { return this.post( this.controlAppPath( id , "check" ) , {} ); },
  deleteControlApp( id )       { return this.post( this.controlAppPath( id , "delete" ) , {} ); },
  groups()                     { return this.request( "/api/owner/groups" ); },
  createGroup( name , adminName , appIDs ) {
    return this.post( "/api/owner/groups" , { name: name , admin_name: adminName , app_ids: appIDs } );
  },
  addGroupApps( iid , appIDs ) {
    return this.post( "/api/owner/groups/" + encodeURIComponent( iid ) + "/apps" , { app_ids: appIDs } );
  },
  removeGroupApp( iid , projectID ) {
    return this.post( "/api/owner/groups/" + encodeURIComponent( iid ) + "/apps/" + encodeURIComponent( projectID ) + "/remove" , {} );
  },  // Move apps and people to another group, people first. dryRun answers
  // what would happen and changes nothing.
  moveGroup( iid , toIID , projectIDs , userIDs , dryRun ) {
    return this.post( "/api/owner/groups/" + encodeURIComponent( iid ) + "/move" ,
      { to_iid: toIID , project_ids: projectIDs , user_ids: userIDs , dry_run: Boolean( dryRun ) } );
  },


  // The owner's Instances screen (spec 14-instances.md): the control
  // session's alone, a 404 to anyone else.
  instances()                  { return this.request( "/api/owner/instances" ); },
  ownerStorage()               { return this.request( "/api/owner/storage" ); },
  createInstance( name , adminName ) {
    return this.post( "/api/owner/instances" , adminName ? { name: name , admin_name: adminName } : { name: name } );
  },
  instancePath( iid , verb )   { return "/api/owner/instances/" + encodeURIComponent( iid ) + "/" + verb; },
  renameInstance( iid , name ) { return this.post( this.instancePath( iid , "rename" ) , { name: name } ); },
  setInstanceLimits( iid , limits ) { return this.post( this.instancePath( iid , "limits" ) , limits ); },
  setInstanceOverrides( iid , overrides ) { return this.post( this.instancePath( iid , "auth-overrides" ) , overrides ); },
  instanceAccounts( iid )      { return this.request( this.instancePath( iid , "accounts" ) ); },
  instanceDirectory( iid )     { return this.request( this.instancePath( iid , "directory" ) ); },
  syncInstanceDirectory( iid ) { return this.post( this.instancePath( iid , "directory/sync" ) , {} ); },
  signInAsPortalUser( iid , userId ) {
    return this.post( this.instancePath( iid , "directory/users/" + userId + "/login" ) , {} );
  },
  renamePortalAccount( iid , userId , name , expect ) {
    return this.post( this.instancePath( iid , "directory/users/" + userId + "/rename" ) , { display_name: name , expect: expect } );
  },
  signInAsAccount( iid , projectId , remoteUserId ) {
    return this.post( this.instancePath( iid , "directory/" + projectId + "/accounts/" + remoteUserId + "/login" ) , {} );
  },
  directoryAccountPath( iid , projectId , remoteUserId , verb ) {
    return this.instancePath( iid , "directory/" + projectId + "/accounts/" + remoteUserId + ( verb ? "/" + verb : "" ) );
  },
  setDirectoryRole( iid , projectId , remoteUserId , role ) {
    return this.post( this.directoryAccountPath( iid , projectId , remoteUserId , "role" ) , { role: role } );
  },
  setDirectoryExpiry( iid , projectId , remoteUserId , days ) {
    return this.post( this.directoryAccountPath( iid , projectId , remoteUserId , "expiry" ) , { expires_in_days: days } );
  },
  setDirectoryDisabled( iid , projectId , remoteUserId , disabled ) {
    return this.post( this.directoryAccountPath( iid , projectId , remoteUserId , "disabled" ) , { disabled: disabled } );
  },
  revokeDirectoryAccess( iid , projectId , remoteUserId ) {
    return this.post( this.directoryAccountPath( iid , projectId , remoteUserId , "revoke-access" ) , {} );
  },
  moveDirectoryAccount( iid , projectId , remoteUserId , toIID , onNameClash , dryRun ) {
    return this.post( this.directoryAccountPath( iid , projectId , remoteUserId , "move" ) , { to_iid: toIID , on_name_clash: onNameClash , dry_run: dryRun } );
  },
  deleteDirectoryAccount( iid , projectId , remoteUserId ) {
    return this.post( this.directoryAccountPath( iid , projectId , remoteUserId , "delete" ) , {} );
  },
  directoryKeys( iid , projectId , remoteUserId ) {
    return this.request( this.directoryAccountPath( iid , projectId , remoteUserId , "keys" ) );
  },
  revokeDirectoryKey( iid , projectId , remoteUserId , keyId ) {
    return this.post( this.directoryAccountPath( iid , projectId , remoteUserId , "keys/" + encodeURIComponent( keyId ) + "/revoke" ) , {} );
  },
  createDirectoryAccount( iid , projectId , personId , role ) {
    return this.post( this.instancePath( iid , "directory/" + projectId + "/accounts" ) , { person_id: personId , role: role } );
  },
  placeDirectoryAccount( iid , projectId , remoteUserId , personId , newName ) {
    const body = { project_id: projectId , remote_user_id: remoteUserId };
    if ( personId ) body.person_id = personId;
    else body.new_name = newName;
    return this.post( this.instancePath( iid , "directory/place" ) , body );
  },
  setInstanceAdmin( iid , userId , on ) { return this.post( this.instancePath( iid , "admins" ) , { user_id: userId , on: on } ); },
  archiveInstance( iid )       { return this.post( this.instancePath( iid , "archive" ) ); },
  restoreInstance( iid )       { return this.post( this.instancePath( iid , "restore" ) ); },
  enterInstance( iid )         { return this.post( this.instancePath( iid , "enter" ) ); },
  backToControl()              { return this.post( "/api/owner/control" ); },
  endLegacyCredentials()       { return this.post( "/api/owner/instances/legacy-credentials/end" ); },
  // The export is a file, not JSON: a refusal still is.
  async exportInstance( iid , includeKey ) {
    const response = await fetch( this.instancePath( iid , "export" ) , {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify( { include_key: includeKey , csrf_token: this.csrfToken } ),
    } );
    if ( !response.ok ) {
      let payload = {};
      try {
        payload = await response.json();
      } catch ( parseError ) { /* no body to read */ }
      const error = new Error( this.failureText( payload , response ) );
      error.status = response.status;
      throw error;
    }
    return response.blob();
  },

  // The one stream a page keeps open to hear what changed (changes.js).
  changesPath( topics )        { return "/api/changes" + this.query( { topics: topics } ); },

  // The activity log (owner only; the server answers anyone else with 404).
  // q is the search box as typed; the server parses it.
  logDays( query ) {
    return this.request( "/api/owner/logs/days" + this.query( { q: query } ) );
  },
  logDay( date , query , before ) {
    return this.request( "/api/owner/logs/days/" + encodeURIComponent( date ) + this.query( { q: query , before: before } ) );
  },
  logStreamPath()              { return "/api/owner/logs/stream"; },
  logDownloadPath( date )      { return "/api/owner/logs/days/" + encodeURIComponent( date ) + "/download"; },
  deleteLogDay( date )         { return this.post( "/api/owner/logs/days/" + encodeURIComponent( date ) + "/delete" ); },
  pruneLogs()                  { return this.post( "/api/owner/logs/prune" ); },
  ipNames()                    { return this.request( "/api/owner/logs/ip-names" ); },
  setIpName( target , name )   { return this.post( "/api/owner/logs/ip-names" , { target: target , name: name } ); },
  deleteIpName( target )       { return this.post( "/api/owner/logs/ip-names/delete" , { target: target } ); },

  // Background jobs (owner only). A run outlives the call that starts it.
  jobs()                       { return this.request( "/api/owner/jobs" ); },
  runJob( name )               { return this.post( "/api/owner/jobs/" + encodeURIComponent( name ) + "/run" ); },

  // Where this account is signed in.
  sessions( offset )           { return this.request( "/api/account/sessions" + this.query( { offset: offset } ) ); },
  labelSession( sessionId , label , expect ) {
    return this.post( "/api/account/sessions/" + encodeURIComponent( sessionId ) + "/label" , { label: label , expect: expect } );
  },
  revokeSession( sessionId )   { return this.post( "/api/account/sessions/" + encodeURIComponent( sessionId ) + "/revoke" ); },
  revokeOtherSessions()        { return this.post( "/api/account/sessions/revoke-others" ); },

  // config.yaml as the Settings screen (owner only). version is the one
  // settings() returned; the server refuses a save against any other.
  settings()                   { return this.request( "/api/owner/settings" ); },
  saveSettings( version , changes ) {
    return this.post( "/api/owner/settings" , { version: version , changes: changes } );
  },

  // "?a=1&b=2" from the fields that have a value, or "" when none do.
  query( fields ) {
    const params = new URLSearchParams();
    Object.entries( fields ).forEach( function ( entry ) {
      if ( entry[ 1 ] !== undefined && entry[ 1 ] !== null && entry[ 1 ] !== "" ) params.set( entry[ 0 ] , String( entry[ 1 ] ) );
    } );
    const text = params.toString();
    return text ? "?" + text : "";
  },
};
