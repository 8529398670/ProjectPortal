# Cross-project notes

The portal only works when the apps in its catalog speak the same API. This file
records the changes other projects need, as we find them.

Each entry is either:
- **fixed here**: small enough that it was changed in that repo directly, with the date, or
- **plan to paste**: a self-contained brief to paste into a new Claude session opened in that project.

Newest entries go at the top of each section.

---

## All catalog apps (go-webserver / python-webserver)

### 2026-12-14, plan to paste: account_transfer (move one app account to another instance)

ProjectPortal's Directory will offer "Move to another instance" on each app
account (one person on one app), beside the moves it already has for whole
apps and portal accounts. That needs the app to carry one account's data out
of one instance and into another: capability `account_transfer`, with
`POST /api/admin/users/{user_id}/export` (a streamed gzip'd tar) and
`POST /api/admin/users/{user_id}/import`, the portal relaying between them.
The contract is now `~/.claude/skills/webserver-spec`: AUTH-79 to AUTH-88
in `spec/03-auth.md` (bundle format under Wire formats) and the in-process
move INST-42 to INST-46 in `spec/14-instances.md`, FILE-33, the events
in `08-background.md`, `transfer.max_bytes`. It supersedes
`PROMPT-account-transfer.md` where they differ (the manifest's `app` is the
slug; 413 is `too_large`; files come before parts in the bundle; import may
merge into an account the person already has). Templates: in progress as of
2026-12-14. It builds on the `user_data_copy` registry. After
it lands, each app needs the steps below. The app list is the
`project_portal` section of `~/WORKSPACE/PROJECTS/MAP.yaml` (27 apps besides
the portal, PublicTransportationPlanner and TypeRacer the newest);
IOSWebAppPushNotifications is still on contract v1 and goes last. For each:
1. the webserver-upgrade that brings the two routes and the registry's
   `Export`/`Import`;
2. `Export`/`Import` on each part it registered with a custom `Copy` (parts
   made with the helper get them for free; until then such a part is moved
   without its data and listed in `not_transferred`);
3. Check now in ProjectPortal's Catalog, so the portal sees the capability.

ProjectPortal's own half, once one app has the capability:
- Directory: the menu item on an app account, shown only where the app lists
  `account_transfer`, its key works, the account is not the owner, a seat or
  a service account, and another active instance has the same app (matched
  by control app / base URL). The target picker lists only those instances.
- Which call: when both instances are in the same app container (the same
  control app), one `POST /api/owner/instances/{iid}/users/{user_id}/move`
  with the control key (capability `account_move`, INST-42 to INST-46): it
  creates or merges the account, moves the data and deletes the source in
  the app, with `dry_run` for the plan. Only when they are in different
  containers, relay `export` into `import` (capability `account_transfer`)
  as below.
- Flow (two containers): pick the receiving account: the account the same person already has
  in that instance's app (import merges into it), else create one (username,
  display name, role, expiry from the manifest; a username taken there is
  refused before anything is written); export, import with `dry_run` to show the plan
  (parts, clashes, `not_transferred`), confirm, export again and import for
  real, then delete the source account; on any failure before the delete,
  delete the target account if it made one and leave the source untouched.
  Never keep a bundle once its import has answered (AUTH-88).
- Journal it in `group_moves` (kind `account`) like the other moves, so a
  restart mid-way finishes or rolls back.
- People: the new account is placed with the person in the target group who
  owns the same portal user, if that person moved there; otherwise unplaced.
  The source account's links and snapshots go.
- Show the new account's login link to hand over, as the person move does.

### 2026-12-11, plan to paste: user_data_copy (copy one person's data to another)

ProjectPortal's Duplicate (with "copy their data too") and Import data call
`POST /api/admin/users/{user_id}/copy-from` on apps that list capability
`user_data_copy`; others get an empty account, or are skipped. The contract
and the template work are in `PROMPT-user-data-copy.md` (in progress in the
skills repo as of this entry). After it lands, each app needs:
1. the webserver-upgrade that brings the route and the user-data registry;
2. its own parts registered: each record type it keeps per person, with the
   one-line helper where records carry `user_id` and `name`, a custom `Copy`
   where records point at other records, and shared records (games, chats)
   registered as not copied with a reason;
3. Check now in ProjectPortal's Catalog, so the portal sees the capability.

### 2026-12-11, status: owner 2FA and control apps

Owner two-factor is on (control side) and the portal holds a working control key
for 20 apps (adds Rig Trainer, MRI Knowledge Explorer): AIS Counter, Backroad Route Finder, Catan, Connections, E2EEDB,
GetSetServer, Image Upload Server, Media Tracker, PDF Tools, PRMA, Photo Editor,
QR Code Organizer, Sudoku, TodoBoard, Vocab Trainer, VideoToSlides, World of
Flags, WSWO History. `auth.two_factor` was switched on in the live config of QR
Code Organizer, Media Tracker and AIS Counter for this.

Done on 2026-12-11:
- Sudoku, Connections, Catan, Vocab Trainer and World of Flags took the
  `instances` upgrade (with agent-keys, key-mint-button and brand). Each live
  data dir was backed up (`manage backup` plus `data.before-instances-<UTC>`
  beside it on the EliteDesk), the move was rehearsed on a copy, and the live
  move ran on first start into instance "Default".
- `two_factor` added to VideoToSlides and Vocab Trainer (`add-feature`). Vocab's
  2FA UI is fitted to its own multi-page frontend; its control session reaches
  `/account.html` through an Instances / Account tab bar.
- Owner-seat note: the seat's Account screen now says its two-factor lives on
  the owner's own account (Back to Instances, then Account). In both templates
  and every app with two_factor. GetSetServer has it uncommitted, held back with
  unrelated work in progress (`kv_url`).
- webserver-upgrade `apply` now refuses while a script in `static/js/` calls a
  `Dom.` helper the staged `dom.js` lacks (TodoBoard's Dom.onPress / Dom.swap
  errors: the required `instances` step brought scripts needing helpers from
  upgrades it had left out).

Open:
- E2EEDB: leaves `instance_admin_sign_in` off on purpose (reissue-login stays
  session-only, `server/routes/account.go`). The portal note about it is expected.
- MRI Experiment Designer: on instances (live move done 2026-12-11); owner 2FA
  and Connect still to do. Rig Trainer and MRI Knowledge Explorer are connected.
- Rook: rebuilt on the current template on 2026-12-11 (Rook commit 79), on
  contract v4 with instances (Default and School); on skills #80 since commit 83.
- ZoteroWebDAV: no live container on the EliteDesk; check where it runs.
- Template: `owner_instances_test.go` uses `fmt` without importing it when
  `two_factor` is pruned (seen in Vocab Trainer).

### The contract the portal relies on (reference)
Every project in the catalog must serve these (see `server/remote/remote.go`):

| Call | Used for | Key |
|---|---|---|
| `GET  /api/me` | who a key is, and at what role | admin or own |
| `GET  /api/health` | the up/down check, every 5 minutes | none |
| `POST /api/admin/users` | Join: make an account, answer a login link | admin |
| `POST /api/admin/users/{id}/reissue-login` | Open: a fresh login link | admin |
| `GET  /api/admin/users` | matching portal people to existing accounts | admin |
| `POST /api/account/login-link` | Open with someone's own key | own key, with Sign-in links on |
| `POST /api/portal/owner-login-link` | Join/Open for the portal's owner, as the app's owner (`owner_sign_in`) | admin (service account, owner opted in) |
| `GET  /api/owner/instances` | Control → Apps: list an app's instances (v4, `instances`) | control key |
| `POST /api/owner/instances` | creating a group: make the app instance, get its `portal_key` (v4) | control key |
| `POST /api/admin/users/{id}/reissue-login` on an `instance_admin` | Open for a group's admin (`instance_admin_sign_in`) | the control-made portal key |
| `POST /api/owner/instances/{iid}/rename` | after moving an app instance to another group: take the group's name | control key |
| `POST /api/owner/instances/{iid}/admins` | after a move: `{user_id, on}` makes the target group's admin `instance_admin` (or removes the old one) | control key |

If an app falls out of sync (Check now shows a refused key, or Join/Open answers
424, which the portal used to send as 502), check it against this table first. The usual fix is the `webserver-upgrade`
skill run in that app.

### 2026-12-10, plan to paste: contract v4, groups (one isolated portal per group)
The portal is taking the `instances` upgrade itself. Each group (Family,
School) becomes a portal instance with its own people and catalog. Creating a
group from the portal's control scope does this:
- it makes a same-named instance in each app the owner ticks (`POST
  /api/owner/instances` with that app's control key);
- it stores the reply's `portal_key` in the group's catalog;
- the group's first admin becomes `instance_admin` in every one of those app
  instances.

Two template changes are needed first:
- **`instance_admin_sign_in`.** The control-made portal account may reissue
  login links for instance admins.
- **`owner_sign_in` on for control-made accounts.**

The full brief is in `PROMPT-portal-contract-v4.md`: paste it into a session in
`~/.claude/skills`. It also asks that session to fix a test gap:
`TestTheSpecSaysWhoMayCallEachRoute` turns away the owner's person key on the
control-key-only instance routes.

**Status, 2026-12-10: done in the templates** (go-webserver and
python-webserver in `~/.claude/skills`, skills commit 72;
not yet rolled out to any app, which is a `webserver-upgrade` run per app):
- `instance_admin_sign_in` is listed in `/api/me` while API keys are on. The
  service account a control key makes in a new instance is marked
  `made_by_control`, and only it (besides the seat) may call
  `POST /api/admin/users/{id}/reissue-login` on an `instance_admin`. Every
  other change to an instance admin still answers it `403` `owner_required`,
  and so does `reissue-login` from any other caller.
- That account starts with `owner_sign_in` on. Connect-made accounts keep
  today's default (off).
- `TestTheSpecSaysWhoMayCallEachRoute` (and the Python twin) now calls the
  control-key routes with a real control key, and checks the owner's own key
  gets 404 there. ProjectPortal's exemption in its walk can go when it next
  takes the template.
- A 503 `instance_offline` from a control route is now sent as a 503 with
  `Retry-After` in both templates (it was folded into a 500).
- The two routes from the "moving an app instance between groups" entry
  below are in too.

**Done on the portal side (deployed; live groups Main, Family and School since 2026-12-10):**
- **Took `instances`** (go-webserver 9b49a22 → cf6336d). The portal's jobs run
  per group. The join locks and the icon cache are keyed by group.
- **`server/remote` reads v4.** It reads `scope` and `instance` from
  `/api/me`, and has `ListInstances`, `CreateInstance` and the new refusal
  codes.
- **Key checks.**
  - A control key pasted into a group's catalog is refused.
  - A two-part key on a v4 app is flagged `legacy_key`.
- **Control → Apps and Groups** are on the owner's Instances screen
  (`/api/owner/apps*`, `/api/owner/groups*`).
- **Open for a group's admin** needs the app to list
  `instance_admin_sign_in`. Until it does, Open answers 409 saying so.

Deploying it moves the portal's live data one way: today's people and catalog
become the first group. Back up first. After that lands, run `webserver-upgrade` in each catalog
app to take `instances` (one-way data move: back up first), then in each app's
control session use Connect, and paste the control key into the portal's
Control → Apps.

### 2026-12-10, plan for the template: moving an app instance between groups
The portal can now move an app from one group to another (Instances →
Groups → Move…, `POST /api/owner/groups/{iid}/move`). It moves the catalog
entry only: the app instance stays where it is, with its accounts and data,
and the portal's key for it goes along unchanged. No app needs a change for
that, but two loose ends remain on the app side:
- **The instance keeps its old name.** An app instance moved from Default to
  Family is still called "Default" inside the app. Fix: a control-key route
  to rename an instance (`POST /api/owner/instances/{iid}/rename`, admin key
  in the control scope), so the portal can rename it to the target group's
  name after a move.
- **The target group's admin is not the instance's admin.** The source
  group's admin stays `instance_admin` in a moved app instance, and the new
  group's admin is not. Fix: a control-key route to appoint an instance
  admin in an instance (by account id, or by making the account with a
  one-use link, like `POST /api/owner/instances` does for the first admin).
  Until then, the owner does it in the app's own control session.

Neither is urgent: moved people keep their accounts in the app, and the
portal signs them in as before.

**Status, 2026-12-10: both routes are in the templates** (not yet in any
app; they arrive with the next `webserver-upgrade` run). A control key may
now call `POST /api/owner/instances/{iid}/rename` (`{name}`) and
`POST /api/owner/instances/{iid}/admins` (`{user_id, on}`, acting as the
seat; a service account is refused `403` `service_account`; `503`
`instance_offline` while restored). Appointing works by account id only: to
make the target group's admin the instance admin, the portal makes their
account with the instance's `portal_key` (`POST /api/admin/users`), appoints
it with the control key, then reissues their link with the instance key
(`instance_admin_sign_in`). Portal side still to do: call these after a
move.

### 2026-11-28, plan to paste: `owner_sign_in`, the portal's owner is each app's owner
Join and Open no longer make the portal's owner a "user" account of their own
on each app. They sign the owner in as that app's owner. The portal calls
`POST /api/portal/owner-login-link` with its service account key, and only
on apps whose `/api/me` lists `owner_sign_in`. The app answers a one-time,
15-minute login link for its owner, and `user_id`. The app refuses (403) until
its owner switches on **Sign me in from ProjectPortal** on the ProjectPortal
card (API keys screen), or ticks it when connecting (it's ticked by default).
That switch is `POST /api/owner/portal/owner-sign-in {user_id, on}`.

Until an app has it, Join/Open for the owner answers 409, saying to update
the app and switch the setting on. It never makes a stray account. The
first Open on an app the owner had already joined moves the portal's record
onto the owner. The old account stays on the app, unused: delete it there.

The route and capability are in both webserver skills (Portal contract,
`api_keys` feature). Paste this into a session in each catalog app:

> Run the webserver-upgrade skill to bring in the `owner_sign_in` portal-contract
> capability (`POST /api/portal/owner-login-link`,
> `POST /api/owner/portal/owner-sign-in`, the "Sign me in from ProjectPortal"
> switch on the ProjectPortal card). Then run the tests and
> `scripts/contract_check.sh` against the local app.

After deploying, switch it on in each app, then Check now in the portal's
Catalog so it picks up the capability.

### 2026-11-26, plan to paste: `user_theme`, one theme in every app
The portal now sends the theme someone uses (Appearance → "Use my theme in all
my apps", on by default) to each app they are on. It calls
`POST /api/admin/users/{id}/theme` with `{"theme": <Theme>}` using its service
account key, and only on apps whose `/api/me` lists the `user_theme`
capability. Other apps show as "Skipped" on the Appearance screen.

The route and capability belong in both webserver skills (Portal contract
section, `appearance` feature). Once they are there, paste this into a session
in each catalog app:

> Run the webserver-upgrade skill to bring in the `user_theme` portal-contract
> route (`POST /api/admin/users/{id}/theme`, capability `user_theme`, part of the
> `appearance` feature). Then run the tests and `scripts/contract_check.sh`
> against the local app.

After deploying, Check now in the portal's Catalog picks up the new capability.

### 2026-11-23, portal only, nothing to do in the apps: apps are off until allowed
Each catalog app is now off for every portal user until an admin allows it for
them (Users → Apps, or the Access screen). People only see, and can only Join,
the apps they are allowed. Admins see everything. The first start after deploy
runs migration 1: each person keeps the apps they already have an account on,
and nothing else. The apps themselves need no change.

### The portal contract: the skills are the source of truth (v3, 2026-11-22)
The binding wire format now lives in the webserver skills, the same text in
both: the "Portal contract" section of `~/.claude/skills/go-webserver/SKILL.md`
and `~/.claude/skills/python-webserver/SKILL.md`. It covers the routes,
`/api/me`'s fields, the capabilities, the refusal codes, service accounts and
rotation. `server/remote/` is written against that section. Change the
contract there, in both skills, and not here.

v3 in brief:
- `"contract": 3`. ProjectPortal works through a service account the app's
  owner connects (Connect on the owner's API keys screen, or
  `manage portal-connect`).
- `/api/me` adds `key` (grants and expiry), `owner`, `kind`, `skill` and
  `skill_commit`.
- Every 4xx carries a `code`.
- `POST /api/keys/self/rotate`.
- Admin actions and webhooks name the actor.
- Check a live app with `scripts/contract_check.sh <url>`, the key on stdin.

The v2 parts (viewer role, account expiry, invite-link roles, key minting) are
unchanged, and the skills' section spells them out too.

### 2026-11-22, upgraded, not yet committed or deployed: `admin_sessions`
The portal's People screen (phase 3b) shows each account's devices through
`GET /api/admin/users/{id}/sessions`, capability `admin_sessions` (skills commit
`608cadf`, upgrade `admin-sessions`). `webserver-upgrade` has applied it, tests
passing, in ZoteroWebDAV, QRCodeOrganizer, MediaTracker, PaperReferenceManagerAddons,
TodoBoard, MRIExperimentalDesignPlanner, Rook and ProjectPortal. Each still needs
a commit with its `gitPushUpdate.sh`, then Check now in the portal.
Not upgraded, being further behind: AIS Counter, E2EEDB, iPB, VocabTrainer.
Until an app has it, People shows "Not listed" for that app's devices and
suggests matches by name only.

Notes from the rollout:
- TodoBoard's Devices entry lives in its own row menu, which now follows the
  same ladder (`seesSessions`) as the template's button.
- Rook builds `/api/me` as a map and has no `sessions_test.go`. It got the
  `admin_sessions` line in `capabilities()` and a `devices` test helper in
  `server/routes/sessions_helpers_test.go`. Its admin screen is the owner's
  alone, so there is no button change.
- Older test failures, already on the committed code and not caused by the
  upgrade: PaperReference `test_list_ops.test_cite` (the list of citation styles
  differs) and the MRI planner's 4 `test_actions.ToolArgumentsTest` errors
  (`'Call' object has no attribute 'bind'`).

### Known gap: apps that cannot make a sign-in link for a key
Attaching your own key only checks `GET /api/me`, so the card says "Signs you in
as …" even on an app whose `POST /api/account/login-link` turns keys away. Open
then fails. Since 2026-11-20 the portal words that refusal ("switch on Sign-in
links for that key… or it needs updating"). Each app that still answers 403
`this endpoint requires a signed-in session, not an API key` there needs the
fix below, one app at a time as they come up.

---

## Rook (`~/WORKSPACE/PROJECTS/Games/Rook`)

### 2026-11-22, fixed here: any admin may run accounts, so the portal's own admin works
Manage project answered "forbidden (403)": every `/api/admin/users*` route had
`use=[handlers.RequireOwner]`, so only the owner could manage accounts, and the
portal works through a "ProjectPortal" admin account of its own. Those routes
now use `RequireAccountAdmin` (`server/routes/admin_games.go`), which follows
the template's ladder (`models.MaySuperActOn`): any admin runs players'
accounts, nobody touches the owner's account, and only the owner touches
another admin's. Still the owner's alone: game settings, everyone's API keys,
key minting for accounts (`/api/admin/users/{id}/keys`), logs. Rook's own
Admin screen is still shown to the owner only. Tests: `server/routes/account_admin_test.go`.
Not committed or deployed yet.

### 2026-11-20, plan to paste: let a key make its own account a sign-in link
Found when a portal user attached their own Rook key and Open failed. Rook was
scaffolded from go-webserver at `145e4d48` and its login-link route is still
`access=SESSION_ONLY` (`server/routes/account.go`, `CreateMyLoginLink`). The
comment in `server/security/security.go` already describes `APIKey.MaySignIn`,
but the field and the route change were never brought in.

> Run the `webserver-upgrade` skill in this app and take the upgrade that lets an
> API key make its own account a login link once that account switched **Sign-in
> links** on for the key (the `MaySignIn` flag on API keys, set from a browser
> session on the API keys card). Check TodoBoard
> (`~/WORKSPACE/PROJECTS/TodoBoard/server/routes/account.go`, `createMyLoginLink`)
> for how it should end up. `POST /api/account/login-link` must take an API key
> with that flag on. It must accept `{ "max_uses": 1, "expires_in_minutes": 15 }`,
> cap a key's link at once and 15 minutes, and answer `{ "login_path": "/login/…" }`.
> Every link must record the key that made it, and revoking the key must void it
> (`VoidLinksMintedByKeyTx`). A key without the flag still gets 403. Keep it
> browser-only for minting keys themselves. Add tests (key with flag gets 200 and a
> login_path; key without gets 403; revoking the key voids the link), regenerate the
> API docs, and check the portal: attach a Rook key with Sign-in links on, then
> **Open** and **Make a new login link** both work.
>
> Also check the admin-key routes the portal uses (`/api/admin/users`,
> `/api/admin/users/{id}/reissue-login`). They answer "browser session only" in
> `config/api.md` too, which would also break Join for Rook.

---

## TodoBoard (`~/WORKSPACE/PROJECTS/TodoBoard`)

### 2026-11-19: View-only board links for portal users. Nothing required.
TodoBoard already has view-only share links (`server/models/share_link.go`,
mode `view`, served at `/s/<id>.<secret>`). The portal stores one per project
(Catalog → "TodoBoard view-only link"), and everyone who may see the project gets
a Board button. To make one: open the board in TodoBoard → Share → mode **View**
→ copy the link → paste it into the project in the portal.

### Optional, plan to paste: let an admin API key mint view-only board links
Not needed today. It would let the portal make and rotate the links itself
instead of the admin pasting them. It loosens a deliberate rule (share links are
browser-session only), so decide before running it.

> In TodoBoard, `POST /api/boards/{board_id}/shares` (`createShareLink` in
> `server/routes/sharing.go`) is `access=SESSION_ONLY`, so only a browser session
> can mint a share link. Allow an **admin-role API key** to call it too, but
> **only for `mode: "view"` board links** (no `card_id` and no `list_id`).
> Comment and edit links, and any non-admin key, stay session-only and get 403 with a
> clear message. Keep the owner-of-the-board check (`access.Manage`). Record an
> audit entry naming the key. Add tests for: admin key + view → 201 and
> `share_path`; admin key + edit → 403; user key + view → 403; session unchanged.
> Regenerate the API docs (`scripts/api_docs.sh`) and update the route's
> description. Expose it over MCP as `create_view_share` if the MCP tool list is
> generated from `mcp=` on routes.

---

## ProjectPortal (this repo)

### Follow-up idea: check that each project's view-only link still works
The project-health job (`server/jobs/portal.go`, `server/portal/check.go`) could
call TodoBoard's public `GET /api/shared` with `X-Share-Token: <id>.<secret>` (the
part after `/s/`) and flag a revoked or expired link on the Catalog row, so
people never get a dead Board button.
