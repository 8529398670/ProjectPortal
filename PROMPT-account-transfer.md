Superseded: the contract now lives in `~/.claude/skills/webserver-spec` (AUTH-79 to
AUTH-88 in `spec/03-auth.md`), written 2026-12-14. Where this plan differs, the
spec wins. Kept for the history of the design.

Paste this into a new Claude session opened in `~/.claude/skills`:

---

ProjectPortal is adding "Move to another instance" for one account on one
app: in its Directory, the menu on Dad's TodoBoards account moves that
account, with everything Dad made there, from this group's TodoBoards
instance to another group's TodoBoards instance. The two are separate
instances (separate databases, separate root keys), often on the same
server, not always. `user_data_copy` cannot do it: it copies between two
accounts inside one instance, in one transaction. Add a contract capability
that carries one account's data out of one instance and into another, in
go-webserver and python-webserver together.

Work on `master` only. Don't commit: leave that to `gitPushUpdate.sh`. The
repo may have other uncommitted work in progress: leave those files alone.

Before you start, read `webserver-spec/spec/03-auth.md` (AUTH-21 to AUTH-29
and the `user_data_copy` block beside AUTH-24), `04-api-keys-mcp.md` (the
portal contract and capability table), `06-files.md`, `08-background.md`
(webhook events), `12-structure.md` (the user-data registry), and the
instances spec (`14-instances.md`).

## The contract (ProjectPortal will be built against exactly this)

Capability `account_transfer`, listed in `/api/me` capabilities whenever
both routes exist. Contract version stays 4, like `user_data_copy`.

The portal relays: it reads the export from the source instance and streams
it, unchanged, into the import on the target instance. The apps never talk
to each other, so no app needs to reach another app's address.

### Export

`POST /api/admin/users/{user_id}/export`, body `{}`.

Answers 200 with `Content-Type: application/x-transfer+gzip`: a gzip'd tar,
streamed (never built whole in memory or on disk), holding:

- `manifest.json`:
  ```
  {
    "format": 1,
    "app": "<the app's name from config, as /api/me gives it>",
    "exported_at": "<RFC 3339>",
    "account": { "id": 12, "username": "dad", "display_name": "Dad",
                 "role": "user", "expires_at": null },
    "parts": [ { "name": "files", "records": 3 },
               { "name": "boards", "records": 4 } ],
    "not_transferred": [ { "name": "games", "reason": "shared with other players" } ]
  }
  ```
- `parts/<name>.jsonl`: one JSON record per line, in registration order.
- `files/<record id>`: each file's plaintext bytes (decrypted with the
  source instance's key; re-encrypted under new keys on import).

Never exported: password, PIN, two-factor, sessions, API keys, login
links, invite links, webhooks. The account signs in at the target through
the portal's login link.

### Import

`POST /api/admin/users/{user_id}/import?on_name_clash=suffix&dry_run=false`,
body: the export, as is (`Content-Type: application/x-transfer+gzip`).
`user_id` is the account that receives the data; the portal makes it first
(with the manifest's username, display name, role and expiry) through the
existing user routes.

`on_name_clash` is `suffix` (default), `merge` or `skip`, exactly as in
`user_data_copy`, with " (from <manifest display name>)" as the suffix.

Reply (200, the same shape for a dry run, which writes nothing):

```
{
  "dry_run": false,
  "parts": [
    { "name": "files", "imported": 3, "merged": 0, "skipped": 0, "clashes": [] },
    { "name": "boards", "imported": 4, "merged": 0, "skipped": 0, "clashes": [] }
  ],
  "not_transferred": [ { "name": "games", "reason": "shared with other players" } ]
}
```

Arrays always present, in registration order; `clashes` at most 50.

### Who may call them, and refusals

- Admin session, admin API key, or the portal's service account key. Role
  ADMIN. The owner rule applies as for reissue-login (403 `owner_required`,
  `owner_protected`).
- 404 when the account does not exist.
- 409 when the account is the owner, an owner seat or a service account.
- Import only:
  - 400 `bad_bundle` when the body is not a well-formed bundle (bad gzip or
    tar, missing or unparsable manifest, a path outside `manifest.json`,
    `parts/`, `files/`, a file with no record that names it).
  - 409 `app_mismatch` when the manifest's `app` is not this app.
  - 409 `unknown_part` when the bundle has a part this app has not
    registered (the source is on a newer build); the message names it.
  - 409 `format_unsupported` when `format` is newer than this build reads.
  - 413 when the bundle, or the files in it, pass the account's upload limits
    or a new `transfer.max_bytes` in config (default 2 GiB).
- Both: the usual rate limit for admin writes.

### Behaviour

- Import is one transaction in the target's database: all parts or none.
  Files are written to a staging folder first and moved in only after the
  commit; on failure the staging folder is removed.
- Every imported record gets a new id. References between parts are mapped
  through the same `IDMap` as `user_data_copy`, so later parts point at the
  new ids.
- Each file gets a new id and a new file key, its bytes encrypted under it.
- Export changes nothing at the source. The portal deletes the source
  account afterwards, through the existing delete route, only once the
  import has answered 200.
- Audit log entries with the usual actor fields; webhook events
  `user.exported` (`user_id`, per-part counts) and `user.imported`
  (`user_id`, `from_app`, `from_username`, per-part counts). None on a dry
  run.
- No MCP tools for these two: a binary stream is no use to an agent. Say so
  in the capability table.

## The registry (what each app adds)

Extend the user-data registry so each part can also leave and enter an
instance. Where a part was registered with the helper (records carrying
`user_id` and `name`), the helper also gives it export and import: records
are written as JSON and read back with new ids and the clash rule. Apps add
code only for parts with a custom `Copy`:

- Go: `models.UserData{ Name , Copy , Export , Import }` with
  `Export( tx , user *User , out *PartWriter ) error` and
  `Import( tx , user *User , in *PartReader , ids *IDMap , options CopyOptions ) ( PartReport , error )`.
- Python: `register_user_data( name , copy , export=None , import_=None )`.
- A custom part registered with `Copy` but no `Export`/`Import` is reported
  in `not_transferred` with reason "not transferable yet", so an app that
  has not caught up still moves everything else and says what it left.
- Parts registered as not copied are not transferred either, with their
  reason.
- `PartWriter` / `PartReader` carry records and, for a file part, file
  streams; the template's own parts (themes and shortcuts, files) use them
  first.

## Everywhere it belongs

- Spec: a rule block next to the `user_data_copy` one in `03-auth.md`, the
  routes and capability in `04-api-keys-mcp.md`, the events in
  `08-background.md`, the registry extension in `12-structure.md`, the
  `transfer.max_bytes` key in the config schema.
- Both templates, both SKILL.md "Portal contract" sections, both
  `UPGRADING.md` files (an entry telling an existing app to take the routes
  and add `Export`/`Import` to each custom part, with an example).
- Conformance tests in both templates: the refusal ladder; a round trip
  between two instances of one server (records, references and files come
  back, with new ids and keys, and the files read); a Go export imported by
  the Python template and back (same bundle format); all-or-nothing on
  import (a failing part leaves no records and no files); the three clash
  modes; dry run writes nothing; `unknown_part`, `app_mismatch`,
  `bad_bundle` (including a tar path that tries `../`); the size limit; a
  part with no `Export` lands in `not_transferred`; webhook events.
- `scripts/contract_check.sh` lists the capability.
- Regenerate the API docs in both templates.

Run the changed test files, not the full suites, unless I say so.

At the end, report:
- what changed, per file area;
- anything in the contract above you had to change, and why (ProjectPortal
  is being built against it, so any change needs saying);
- the `UPGRADING.md` entries, and which kinds of app part need hand work.
