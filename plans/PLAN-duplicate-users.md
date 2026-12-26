# Plan: duplicate a person, and copy one person's data into another

Goal: an admin can make a new person from an existing one (same role,
settings and apps), and, in apps that support it, copy what that person made
inside each app. The same app-side piece lets an admin copy one person's app
data into another existing person ("Import data from...").

Two layers:

- **Layer 1, ProjectPortal only.** Duplicate the person: portal account,
  settings, and a fresh account on every app they are on. No app changes.
  The new app accounts start empty.
- **Layer 2, webserver skills, then each app.** A contract capability that
  copies one account's data to another inside one app instance. ProjectPortal
  uses it where an app lists it.

Status: layer 1 built and live. Layer 2: ProjectPortal's side built
(`remote.CopyUserData`, `copy_data` on Duplicate, `POST
/api/admin/users/{user_id}/import-from`, UI, tests against a fake app); the
template side is specified in `PROMPT-user-data-copy.md`. Until an app takes
that upgrade, it shows as "starts empty" / "needs the webserver-upgrade".
Whether an app can copy is read from its last recorded check, not asked live. Changes from
the plan below, made while building it:
- No `username` on the copy: a username only exists with a password, and
  the copy has none, so nothing can clash.
- `skip_project_ids` (apps to leave out) instead of `project_ids`, so an
  empty list is never ambiguous.
- The theme is not sent to the copy's new app accounts; the person can send
  it from Appearance as usual.
- An instance admin's copy is an instance admin only when the owner makes
  it; anyone else's copy is an admin. A remote `instance_admin` role becomes
  `admin` on the app, with a note.

## What is true today

- A person is a `models.User` in the group's `app.db`. Their way into each
  app is a `models.Membership` (`RemoteUserID`, `RemoteRole`,
  `RemoteExpiresAt`, `Favorite`, `Tags`, optional sealed `PersonalKey`).
- ProjectPortal already makes accounts in apps: `remote.CreateUserAs`
  (`POST /api/admin/users` on the app, with name, role and expiry), used by
  joining a project (`routes/projects.go`) and by
  `POST /api/admin/projects/{project_id}/remote-users`
  (`routes/admin_manage.go`).
- Themes reach apps through `remote.SetUserTheme` (capability `user_theme`,
  `routes/theme_share.go`).
- Inside an app, only core records are the template's (users, sessions,
  keys, links, files, themes, shortcuts). Everything the app itself stores
  against a `user_id` is the app's own (spec AUTH-24), so no generic code can
  copy it today.
- `server/moves` moves people and apps between groups. It is a move, never a
  copy, and none of this plan changes it.

## Rules both layers keep

1. A copy is a new account with a new id. Nothing is shared between the
   original and the copy afterwards: no session, key, login link, password,
   PIN or two-factor secret is copied.
2. Owner seats (`IsSeat()`) and service accounts (`KindService`) are never
   duplicated or copied from or into.
3. Same ladder as changing a role: an admin may only duplicate, copy from or
   copy into an account ranked below their own. The owner may do all three.
4. Every action has a dry run that says exactly what will happen, and the UI
   shows it before the admin confirms.
5. Every action is audited in ProjectPortal, and in each app it touches.
6. Within one group only. Copying across groups is later work (see the end).

## Layer 1: duplicate a person (ProjectPortal)

`POST /api/admin/users/{user_id}/duplicate`
`{ display_name?, skip_project_ids?, copy_data?, dry_run }`

- Every app the person is active on, except `skip_project_ids`. The admin
  can untick apps.
- `copy_data` is Layer 2 (ignored, and reported, for apps without it).

Refused when:
- the source is the owner seat or a service account (409);
- the ladder forbids it (403);
- the group is at its account limit (the same check that creating a user
  makes).

Steps:
1. Create the user: the new `display_name`, and the source's `Role`,
   `ExpiresAt`, `Shortcuts`, `Themes`, `ThemesBuiltIns`, `ThemeID` and
   `ThemeShareOff`. No username, password, PIN or two-factor.
2. Add the new user to every project's `BlockedUserIDs` that blocks the
   source, so the copy has no more access than the original.
3. For each chosen app, make an account there with `remote.CreateUserAs`
   (the new display name, the source membership's `RemoteRole` and
   `RemoteExpiresAt`) and write the membership with `Via: joined`,
   `Favorite` and `Tags` copied. No `PersonalKey` is copied.
4. Issue a one-use login link for the new person (`IssueLoginLink`,
   `OnceLink`), returned like `createGroup` returns the first admin's.

Apps are separate servers, so step 3 cannot be one transaction. The portal
user is written first. Each app that refuses or is offline is reported per
app in the reply ("Media Tracker: offline, not added"). The admin can add it
later with the normal Join, so nothing is rolled back. Accounts already made
in other apps stay.

Dry run answers: the new person's name and role, each app with the role they
get there, apps that will be skipped (offline, refused, owner-only), and for
each app whether its data can be copied (Layer 2) or the account starts
empty.

Naming: display names are not unique in ProjectPortal or in apps, so they
never clash. Left out, the name is "<name> (copy)".

UI (Users card): **Duplicate** on each person. A dialog with the new
name, a checklist of their apps (each marked "data can be
copied" or "starts empty"), then the dry run as a confirm step, then the
login link with Copy. All text in `config/language.yaml`.

## Layer 2: copy one account's data to another (webserver skills)

### The contract

New capability `user_data_copy`, listed in `/api/me` capabilities. Contract
version stays 4, like `instance_admin_sign_in`.

`POST /api/admin/users/{to_user_id}/copy-from`
`{ from_user_id, on_name_clash, dry_run }`

- Both accounts are in the same instance, so no data passes through
  ProjectPortal and files never leave the server.
- `on_name_clash`: `suffix` (default: "Favorites" becomes
  "Favorites (from Ann)"), `merge` (where a part supports it: items go into
  the existing record with that name), or `skip`.
- Admin key or the portal's service account key. Same ladder: the caller
  outranks both accounts, and neither is the owner, a seat or a service
  account. 404 for a missing account, 403 for the ladder.
- **One transaction** in the app's database: all or nothing for that app.
- Reply: per part, how many records were copied, merged and skipped, and
  the clashes, e.g.
  `{ parts: [ { name: "playlists", copied: 4, merged: 1, skipped: 0, clashes: ["Favorites"] } ], not_copied: [ { name: "games", reason: "shared with other players" } ] }`.
  A dry run gives the same reply and writes nothing.
- Audit log entry, and a webhook event `user.data_copied`
  (`from_user_id`, `to_user_id`, counts).

### What the template copies by itself

- **Files** (feature `files`): each file is copied as a new record with a
  new id and a new file key, the bytes re-encrypted under it, so deleting one
  never touches the other. Name clashes follow `on_name_clash`.
- **Themes and shortcuts** stored on the account.
- Not copied: sessions, API keys, login links, invite links, webhooks (an
  admin's setup, not a person's data), two-factor, password, PIN.

### What each app adds: a user-data registry

Each app declares the records it keeps for a person, in a fixed order, so
later parts can refer to earlier ones:

- Go: `models.RegisterUserData( models.UserData{ Name: "playlists", Copy: copyPlaylists } )`,
  where `Copy( tx , from , to , ids *IDMap , options ) ( PartReport , error )`.
- Python: the same, as `register_user_data( name , copy )`.
- `IDMap` maps old ids to new ones per part, so a later part (playlist
  items) can point at the copies an earlier part (playlists) made.
- A helper covers the common case, a bucket or table whose rows carry
  `user_id` and a `name`: one line registers it, with new ids, clash
  handling and the id map done for it. Apps write a `Copy` function only for
  records that point at other records.
- **Shared records are not copied by default.** A game with other players or
  a chat conversation belongs to several people; copying it would put the
  copy into other people's things. An app lists such parts as `not_copied`
  with a reason, unless it decides otherwise.

The capability is listed only when the app has registered at least one
part, so an app that has not opted in does not claim it.

### Where it goes in the skills

- Spec: a new rule block in `03-auth.md` next to AUTH-24 (what is copied,
  ladder, one transaction), the route in `04-api-keys-mcp.md`'s capability
  table, the event in `08-background.md`, the registry in
  `12-structure.md` "Where a new feature goes".
- Both templates (go-webserver and python-webserver), both SKILL.md
  "Portal contract" sections, both `UPGRADING.md` files (an entry that tells
  an app what to register).
- Conformance: tests for the ladder, all-or-nothing, the three clash modes,
  files re-keyed, dry run writes nothing. `scripts/contract_check.sh`.
- Regenerate the API docs.

### Rolling it out to apps

`webserver-upgrade` brings the route and the registry into each app. Then
each app needs its own registrations, a small piece of work per app,
starting with the one used most. Each app's entry goes in `CROSS_PROJECT.md`.

## ProjectPortal's side of Layer 2

- `remote.CopyUserData( ctx , base_url , key , to , from , on_name_clash , dry_run )`
  and the capability constant `CapUserDataCopy` in `remote/manage.go`.
- **Duplicate** (Layer 1) with `copy_data`: after making the account in an
  app that lists the capability, call `copy-from` there. Its dry run
  includes that app's counts and clashes.
- **Import data from...** on a person:
  `POST /api/admin/users/{user_id}/import-from`
  `{ from_user_id, project_ids?, on_name_clash, dry_run }`.
  For each app both people are on, call `copy-from` with their two
  `RemoteUserID`s. Apps only the source is on are listed; the admin can
  tick "give them an account there first", which runs Layer 1's step 3
  for that app before copying.
- It is an admin action only. A person cannot pull someone else's data in
  for themselves: that would need the other person's consent, which is out
  of scope here.
- Both routes audit per app, and report per app as Layer 1 does.

## Tests (ProjectPortal, server/routes)

- Duplicate: the new user has the source's role, themes, shortcuts and
  expiry, and none of their credentials; a membership per chosen app with
  the source's role; blocked projects carried; a login link issued.
- Refusals: owner seat, service account, ladder, taken username, account
  limit, non-admin caller.
- An app offline during duplicate: the others succeed, the reply names the
  failure, the portal user exists.
- Dry run writes nothing, here or in any app (fake app server).
- Layer 2 calls only go to apps that list `user_data_copy`; others are
  reported as "starts empty".
- Import-from: only shared apps are called, with the right remote ids.

## Order of work

1. Layer 1 model function, route and dry run, with tests.
2. Layer 1 UI on the Users card, language.yaml text.
3. Regenerate routes and API docs, `scripts/contract_check.sh`.
4. Skills: spec, both templates, conformance tests, UPGRADING entries
   (a paste-in prompt for a session in `~/.claude/skills`, as with
   `PROMPT-portal-contract-v4.md`).
5. ProjectPortal: `remote.CopyUserData`, `copy_data` on Duplicate,
   Import data from..., UI, tests.
6. Apps, one at a time: upgrade, then register their parts.

## Later, not in this plan

- Copying across groups: an export bundle from one app instance imported
  into another (the app ids, file keys and instance root keys all differ).
  Same registry, with an export/import pair instead of `copy-from`.
- A person asking for their own data to be copied from someone who
  agrees.
