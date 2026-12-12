# Plan: move apps and people between groups

Goal: split the Default group (everything from before instances) into real
groups such as Family, without losing any app data and without changing any
app. Both moves are portal-only: each app instance stays where it is, with its
accounts and data. Only which group's catalog points at it changes.

Status: built and live. Deployed by autodeploy (move routes since commit 33,
now 45). Run on live data on 2026-12-10: Main -> Family (4 apps, 4 people) and
Main -> School (2 apps, 1 person), all answered 200. The step 8 rehearsal on a
restored copy was not done.
One change from the plan below: a person move parks their memberships on
apps that stay behind, the same way an app move parks those of people who
stay, so moving people and apps in either order ends the same way.

## What is true today

- A group is a portal instance: its own `app.db` under `instances/<iid>/`
  (users, sessions, keys, login links, projects, memberships, people,
  icons). The owner's `control.db` holds the registry and control apps.
- A catalog entry (`models.Project`) is a base URL plus an admin key into one
  app instance. `AdminKey` is sealed with the container's `SecretKey`
  (`SealRemoteKey`), not with the group's root key, so a sealed key can be
  copied between groups as it is.
- A membership (`models.Membership`, key `user_id|project_id`) ties a portal
  user to their account on the app (`RemoteUserID`, optional sealed
  `PersonalKey`).
- People (`BucketPeople`, `BucketAccountLinks`, `BucketAccountSnapshots`,
  `BucketPeopleDismissed`) key accounts as `"<project_id>:<remote_user_id>"`.
- `Project.BlockedUserIDs` lists portal user ids.
- Two-factor secrets are sealed with the group's root key
  (`store.Root()`, `PurposeTOTP`), so they must be re-sealed when a user moves.
- No route moves anything between groups. `addGroupApps` refuses an app the
  group already has, matched by base URL.

## Rules both moves keep

1. One app instance belongs to one group. A move is always a move, never a
   copy, so no app instance is reachable from two groups.
2. Owner seats (`IsSeat()`) and service accounts (`KindService`) never move.
   Each group keeps its own.
3. A group never loses its last instance admin to a move.
4. Owner only, on the control side (`RequireControl`), like every other
   `/api/owner/groups*` route.
5. Every move has a dry run that answers exactly what will happen, and the UI
   shows it before the owner confirms.
6. Both orders work: moving the people first and then their apps gives the
   same result as moving the apps first and then the people.

## The move journal (control.db)

New bucket `group_moves` in `control.db`. Each record:

```
Move {
  ID, Kind ("app" | "person"), State ("pending" | "done" | "failed"),
  FromIID, ToIID, FromID, ToID,       // project or user id on each side
  Parked []Membership,                // see "Parked memberships"
  StartedAt, FinishedAt, Note
}
```

It does three jobs:

- **Crash safety.** A move writes two databases, which no single transaction
  covers. Order: journal `pending` → write the target → delete from the
  source → journal `done`. On startup, a `pending` move is finished if the
  target already holds the copy (found by `MovedFrom`, below), and otherwise
  marked `failed` with the source untouched.
- **Id mapping.** Later moves look up "project 7 in Default is project 3 in
  Family" and "user 12 in Default is user 2 in Family" here.
- **Audit.** The Instances screen can list past moves.

Each copied row carries `MovedFrom { IID, ID }` (new optional field on
`Project` and `User`), so the copy can be found again and a resumed move never
writes it twice.

## Parked memberships

When an app moves, people who stay behind lose their way in through the
portal. Their account in the app is untouched; only the portal's membership
row goes. Those rows are kept in the app's `Move.Parked`. If one of those
people moves to the same group later, their membership is restored from
there. That is what makes rule 6 hold.

## 1. Move an app to another group

`POST /api/owner/groups/{iid}/apps/{project_id}/move`
`{ to_iid, dry_run }`

Refused when:
- the target group is archived (410), or the project does not exist (404);
- the target already has an entry for the same base URL (409): that app
  already has an instance for that group, so the two cannot merge;
- the project's key is a control key (cannot happen in a group catalog, but
  checked).

Steps, in the target group:
1. Copy the `Project` row with a new id. Keep the sealed `AdminKey`, links,
   share URL (re-sealed if it is sealed with the root key: check
   `SealedShare` on the way), `KeyFacts`, health and capabilities. Set
   `MovedFrom`. Put it last in `Position`.
2. Copy its `ProjectIcon` under the new id.
3. For each membership on it: if the member has already moved to the target
   (journal), write it under their target user id and the new project id.
   Otherwise park it.
4. Re-key the people buckets for this project (`AccountLinks`,
   `AccountSnapshots`, `PeopleDismissed`) to the new project id. A `Person`
   whose every account moved goes along; one with accounts on both sides is
   split into two people with the same display name, one per group.
5. `BlockedUserIDs`: keep only users that have moved, mapped to their target
   ids.

Then in the source group: delete the project, its memberships, icon and
people rows (hard delete, not the undo window: the data now lives in the
target).

Dry run answers: the app, the target group, the members who move with it,
the members who will be parked (by name), and any refusal.

## 2. Move a person to another group

`POST /api/owner/groups/{iid}/people/{user_id}/move`
`{ to_iid, dry_run }`

Refused when: the user is an owner seat or a service account; they are the
source group's last instance admin; the target is archived; their username
is already taken in the target (409, the owner renames one first).

Steps, in the target group:
1. Create the user with a new id and the same display name, role, expiry,
   PIN hash, username, password hash, and shortcuts and themes as they are
   stored on the user record. Re-seal the two-factor secret from the source
   root key to the target root key. Set `MovedFrom`.
2. Memberships: for each project in the source that has already moved to the
   target (journal), take the membership from that move's `Parked` list and
   write it under the new ids. Memberships on apps that are still in the
   source are reported, not carried. The dry run lists them, so the owner
   can move those apps too, or accept that the person loses them.
3. People: add their accounts on carried projects to the target's people
   buckets, under the same rule as in step 4 of the app move.
4. Issue a one-use login link (`IssueLoginLink`, `OnceLink`), returned in the
   reply the same way `createGroup` returns the first admin's.

Then in the source group: end every session, API key and login link of the
user (`RevokeAccess`), and delete the user and their remaining memberships.
Their accounts inside apps that stay in the source are untouched.

Dry run answers: the person, the target group, the apps they keep, the apps
they lose, and any refusal.

## UI (owner's Instances screen, Groups card)

- Each group row expands to its apps and people (`groupContents` already
  lists the apps; add people).
- Each app and each person gets **Move to…** with a group picker. The dry run
  is shown as a confirm dialog ("Media Tracker moves to Family with Ann and
  Bo. Cy stays in Default and loses it."). Confirm runs it.
- **Move several**: tick apps and people in one group and move them
  together. The server runs people first, then apps, in one request, so all
  memberships carry. Add `POST /api/owner/groups/{iid}/move` with
  `{ to_iid, project_ids, user_ids, dry_run }` and have the two single routes
  call the same code.
- After a person move, show the login link with Copy, as `createGroup` does.

All new text goes in `config/language.yaml`.

## What stays the same on the app side

Nothing in any app changes, and no app needs an upgrade for this. Two loose
ends, both for `CROSS_PROJECT.md`:
- The app instance keeps its old name ("Default") inside the app. A
  control-key route to rename an instance would fix that; log it as a plan
  for the template.
- The target group's admin is not `instance_admin` inside a moved app
  instance; the source group's admin still is. Until the template has a
  control-key route to appoint one, the owner can do it in the app's
  control session.

## Tests (server/routes, alongside groups_test.go)

- App move: project, icon, memberships of moved people and people rows
  arrive with new ids; the source has none of them; the key still opens.
- Person move: the user arrives with a new id, password and PIN work, the
  two-factor code from the old secret still verifies, a login link is
  issued, every old credential is dead in the source.
- Both orders (people then app, app then people) end in the same state.
- Parked memberships come back when the person follows.
- Refusals: duplicate base URL, last instance admin, owner seat, service
  account, taken username, archived target, non-owner caller (404).
- Crash: stop after the target write and before the source delete; startup
  finishes the move, and nothing is duplicated.
- Dry run writes nothing.

## Order of work

1. Journal bucket, `MovedFrom` fields, startup resume. Tests.
2. App move (model function + route + dry run). Tests.
3. Person move, with two-factor re-seal. Tests.
4. Batch route, so a group can be split in one go.
5. UI on the Groups card, language.yaml text.
6. `scripts/contract_check.sh`, regenerate routes and API docs.
7. CROSS_PROJECT.md entries for the two app-side loose ends.
8. Before running it on live data: `manage backup`, then try the move on a
   restored copy of the live backup on the Mac mini.
