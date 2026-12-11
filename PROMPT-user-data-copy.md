Paste this into a new Claude session opened in `~/.claude/skills`:

---

ProjectPortal is adding "Duplicate a person" and "Import data from someone"
(`PLAN-duplicate-users.md` in ProjectPortal, layer 2). ProjectPortal can
already make the copy's accounts on each app; what it cannot do is copy what
a person made inside an app, because those records are the app's own
(spec AUTH-24). Add a contract capability that does it, in go-webserver and
python-webserver together.

Work on `master` only. Don't commit: leave that to `gitPushUpdate.sh`. The
repo may have other uncommitted work in progress: leave those files alone.

Before you start, read `webserver-spec/spec/03-auth.md` (AUTH-21 to
AUTH-29), `04-api-keys-mcp.md` (the portal contract and capability table),
`06-files.md`, `08-background.md` (webhook events) and `12-structure.md`
("Where a new feature goes").

## The contract (ProjectPortal is being built against exactly this)

Capability `user_data_copy`, listed in `/api/me` capabilities whenever the
route exists. Contract version stays 4, like `instance_admin_sign_in`.

`POST /api/admin/users/{user_id}/copy-from`, where `user_id` is the account
that receives the copy.

Request:

```
{ "from_user_id": 12, "on_name_clash": "suffix", "dry_run": false }
```

- `on_name_clash`: `suffix` (default), `merge` or `skip`.
  - `suffix`: a record whose name the target already has is copied with
    " (from <source display name>)" added, cut to the field's limit.
  - `merge`: where a part supports it, the copied items go into the
    target's record of that name. A part that does not support merging
    treats `merge` as `suffix`.
  - `skip`: a record whose name the target already has is not copied.

Reply (200, the same shape for a dry run, which writes nothing):

```
{
  "dry_run": false,
  "parts": [
    { "name": "files", "copied": 3, "merged": 0, "skipped": 0, "clashes": [] },
    { "name": "playlists", "copied": 4, "merged": 1, "skipped": 0, "clashes": ["Favorites"] }
  ],
  "not_copied": [ { "name": "games", "reason": "shared with other players" } ]
}
```

`parts` and `not_copied` are always arrays, in registration order.
`clashes` lists the names that clashed (at most 50; a part with more says
so by its count alone).

Who may call it, and refusals:
- Admin session, admin API key, or the portal's service account key. Role
  ADMIN.
- 400 when `from_user_id` is the same account, or `on_name_clash` is not
  one of the three.
- 404 when either account does not exist.
- 409 when either account is the owner, an owner seat or a service account.
- 403 with the usual codes (`owner_required`, `owner_protected`) when the
  caller may not act on either account under the owner rule (the same
  check as reissue-login, applied to both accounts).

Behaviour:
- One transaction in the app's database: all parts or none.
- The template copies by itself: the account's themes and shortcuts
  (replacing the target's only where the target has none of its own), and
  with feature `files`, each file as a new record with a new id and a new
  file key, the bytes re-encrypted under it, so deleting one copy never
  touches the other. Name clashes follow `on_name_clash` (`merge` is
  `suffix` for files).
- Never copied: sessions, API keys, login links, invite links, webhooks,
  password, PIN, two-factor.
- Audit log entry with the usual actor fields, and a webhook event
  `user.data_copied` with `from_user_id`, `to_user_id` and the per-part
  counts (not on a dry run).

## The user-data registry (what each app adds)

Each app declares the records it keeps for a person, in order, so later
parts can point at copies earlier parts made:

- Go: `models.RegisterUserData( models.UserData{ Name: "playlists", Copy: copyPlaylists } )`
  where `Copy( tx , from , to *User , ids *IDMap , options CopyOptions ) ( PartReport , error )`.
- Python: `register_user_data( name , copy )` with the same arguments.
- `IDMap` maps old ids to new ones per part (`ids.Set( "playlists" , old , new )`,
  `ids.Get( "playlists" , old )`).
- A helper for the common case, a bucket/table whose records carry `user_id`
  and a `name`: one call registers it with new ids, clash handling and the
  id map done. An app writes its own `Copy` only for records that point at
  other records.
- A part may instead be registered as not copied, with a reason
  (`RegisterUserDataNotCopied( "games" , "shared with other players" )`):
  records shared between people (a game, a conversation) are not copied
  by default.
- The template's own parts (themes and shortcuts, files) register first.

## Everywhere it belongs

- Spec: a rule block next to AUTH-24 in `03-auth.md`, the route and
  capability in `04-api-keys-mcp.md` (plus an MCP tool
  `admin_copy_user_data`), the event in `08-background.md`, the registry in
  `12-structure.md`.
- Both templates, both SKILL.md "Portal contract" sections, both
  `UPGRADING.md` files (an entry that tells an existing app to take the
  route and register its own parts, with an example of the helper and of a
  custom `Copy`).
- Conformance tests in both templates: ladder refusals; all-or-nothing (a
  part that fails leaves nothing behind); the three clash modes; files get
  new ids and keys and still read back; dry run writes nothing; the webhook
  event; a not-copied part is reported.
- `scripts/contract_check.sh` lists the capability.
- Regenerate the API docs in both templates.

Run the changed test files, not the full suites, unless I say so.

At the end, report:
- what changed, per file area;
- anything in the contract above you had to change, and why (ProjectPortal
  is being built against it, so any change needs saying);
- the `UPGRADING.md` entries.
