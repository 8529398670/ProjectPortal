# ProjectPortal

One front door for a collection of self-hosted web apps. People sign in to the
portal once, see a tile for each app they can use, and open any of them already
signed in. Admins manage the accounts on every app from the same place.

Each app stays its own server with its own accounts and data. The portal holds
an admin API key for each one and uses it to create accounts, make login links
and manage access. It works with apps built from the `go-webserver` and
`python-webserver` templates, or any app that serves the same API.

## What it does

- **Projects:** each person's own page of app tiles. Open, join, leave, star
  and tag apps.
- **Catalog:** the apps the portal knows about, with their address, admin key,
  health, and who may use or join each one.
- **Manage project:** run an app from outside: its accounts, roles, expiry
  dates, invite links and API keys. What is offered depends on what the app
  supports.
- **Directory:** matches the accounts one person has across all the apps.
- **Groups:** closed worlds, each with its own portal, people, and instance of
  each app. Nobody in one group sees another's. Apps and people can be moved
  between groups.

There is no signup form: people get in with a login link or a group invite
link. Passwords, PINs and two-factor sign-in are available too.

## Run it

Locally, with Go installed:

```bash
scripts/run.sh
```

In Docker. The first run writes `config/config.yaml` and `config/secret.key`
and stops so you can review the settings; run it again to start:

```bash
docker/run.sh
```

Then print a login link for the owner. Use `docker/login.sh` for the container:

```bash
scripts/login.sh
```

The default port is 25291. `docker/` also has scripts to update, restart,
restore a backup, rotate the key and follow the logs.

## Configuration and data

- `config/config.yaml` holds every setting; nothing is read from environment
  variables. See `config/config.example.yaml`.
- `config/secret.key` encrypts the database. **Back it up separately:** without
  it, neither the data nor its backups can be read, and backups leave it out by default.
- Data lives in `~/.config/projectportal/` by default, or in the directory set
  by `docker.data_dir` when running in Docker.

## Code

A Go server (Fiber, bbolt) with a plain JavaScript frontend compiled into the
binary.

| Path | What is there |
|---|---|
| `main.go` | Startup, and the command-line entry point |
| `server/routes/` | HTTP handlers |
| `server/models/` | Stored records |
| `server/portal/`, `server/remote/` | Checking the apps, and calling their APIs |
| `server/moves/`, `server/instances/` | Moves between groups, and the groups' separate databases |
| `static/` | The frontend |
| `config/` | Settings, UI text, and the generated API docs |
| `scripts/`, `docker/` | Run, build and deploy |
| `plans/` | Plans, briefs and working notes |

After changing a route or MCP tool, run `scripts/api_docs.sh` to regenerate the
docs. Run the tests with `go test ./...`.

## More

- [HTTP API](config/api.md) and [MCP tools](config/mcp.md)
- [TODO](plans/TODO.md)
- [What the apps need to work with the portal](plans/CROSS_PROJECT.md)
