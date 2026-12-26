Paste this into a new Claude session opened in `~/.claude/skills`:

---

ProjectPortal is taking portal contract v4 and will run each group (Family,
School) as an isolated portal instance, with a matching instance in every app.
When the portal creates an app instance with its control key
(`POST /api/owner/instances`), the group's first admin becomes that app
instance's `instance_admin`, and the portal works inside the instance through
the `portal_key` service account (INST-33). Two things in the templates stop
that from working. Fix both, in go-webserver and python-webserver together.

Work on `master` only. Don't commit: leave that to `gitPushUpdate.sh`.

Before you start, read `webserver-spec/spec/14-instances.md` (INST-21,
INST-26, INST-27, INST-33) and `PLAN-instances.md`.

1. **New capability `instance_admin_sign_in` (contract stays 4).**
   - Today INST-26 lets only the seat act on an `instance_admin`. So the
     portal's service account can never make a repeat login link for a group
     admin, and Open fails after the first time.
   - Allow exactly one thing more: a **control-made** portal service account
     (the one `portalKeyIn` in `server/routes/owner_instances.go` makes, and
     the Python twin) may call `POST /api/admin/users/{id}/reissue-login` on an
     `instance_admin` of its own instance.
   - Nothing else on the ladder changes. It may not change the role, disable,
     revoke, delete, reset two-factor, or touch another account kind. No
     other admin and no other service account gets this.
   - Mark the account when it is made (e.g. `made_by_control: true` on the
     user record), and check that mark, not the name.
   - Log it with the usual actor fields.
   - List `instance_admin_sign_in` in `/api/me` capabilities while
     `instances` and `api_keys` are on.
2. **`owner_sign_in` on for control-made portal accounts.**
   - `portalKeyIn` calls `models.ConnectPortal(store, 0, ...)`, so the new
     service account starts with `SignsInOwner` off. The owner, as the seat,
     then can't be signed into that instance from the portal.
   - A control-made account is the owner's own delegation: start it with
     `owner_sign_in` on. Accounts made by Connect keep today's default.
3. **Everywhere it belongs:**
   - Spec INST-26 and INST-33, and `04-api-keys-mcp.md`.
   - Both templates, both SKILL.md "Portal contract" sections (capability
     table, Instances paragraph), and both `UPGRADING.md` files (an entry
     apps take with `instances`).
   - The ladder matrix and conformance tests, and `scripts/contract_check.sh`.
   - Regenerate the API docs.

4. **Test gap found while ProjectPortal took `instances`.**
   - `TestTheSpecSaysWhoMayCallEachRoute` (Go `server/routes/mcp_parity_test.go`,
     and its Python twin if there is one) walks every route with the owner's
     own admin key.
   - Since INST-33, `GET` and `POST /api/owner/instances` take only a control
     key (a service account's key in control). The owner's person key gets
     404 there, and api.json lists `apiKey`, so the walk reports them as
     "a key is turned away".
   - ProjectPortal exempts that path in the walk. Fix it properly in the
     templates: call those two routes with a real control key in the walk, so
     it checks something.

5. **Bug: a 503 `instance_offline` reaches callers as a 500.**
   - `refusal.send` in Go `server/routes/admin.go` sends every status >= 500
     through `serverError`, the generic 500. So
     `refuse( fiber.StatusServiceUnavailable , ... ).coded( apidoc.CodeInstanceOffline )`
     in `acquireInstance` (`owner_instances.go`) never answers 503.
   - ProjectPortal fixed its copy: a 503 that carries a code passes through.
     Do the same, or better, in both templates (check the Python twin). Add a
     test that an offline instance answers 503 `instance_offline` with
     `Retry-After`.

Each change needs tests in both templates that fail before it. Run the
changed test files, not the full suites, unless I say so.

At the end, report:
- what changed;
- the exact `/api/me` capability name and the reissue-login refusal for every
  case that is still refused;
- the `UPGRADING.md` entries.
