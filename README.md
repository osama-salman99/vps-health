# Health

A dashboard for one server and the apps on it, at `health.<your domain>`: the server's
CPU, memory, disks and network, every app's state (read from Deploy's app list), alerts
on the phone, and optional tabs for Claude Code usage, a Raspberry Pi hub at home and
cheaper-server deals. Written in Go, one binary, no database.

Sign-in is the shared `osmosis_sso` cookie made by the login app. Health holds no key to check
it: it asks the login app (`GET /api/me` on its loopback door) and keeps each answer 15 seconds.
While the login app restarts, a cookie it already said yes to keeps working: the owner's until
the cookie expires, anyone else's for 5 minutes.

## Settings

Environment variables, e.g. in files the unit loads (see `vps-health.service`).

| Setting | What it is |
|---|---|
| `BASE_DOMAIN` | Your domain (required): Health is `health.<domain>`, the sign-in `auth.<domain>` |
| `AUTH_ME_URL` | Where the login app answers who is signed in (default `http://127.0.0.1:8209/api/me`) |
| `PORT` | The dashboard's port (default 8200) |
| `HEALTH_DIR` | Health's data folder (default `/opt/vps-health`) |
| `DEPLOY_DIR` | Deploy's folder, where its app list is read (default `/opt/deploy`) |
| `NTFY_URL` | An ntfy topic for alerts no phone took; empty: such alerts are only logged |
| `CODER_CONTAINER` | The Coder workspace container, shown with the apps |
| `CLAUDE_USAGE=on` | Read the Claude account's usage and sign-in from the container (needs `CODER_CONTAINER`) |
| `CLAUDE_CREDENTIALS` | Where Claude Code's sign-in sits in the container (default `/home/coder/.claude/.credentials.json`) |
| `CLAUDE_PROMPT_ARCHIVE=on` | Keep every prompt's text in the data folder, so the Claude tab survives restarts |
| `HUB_ADDR` | The home hub's address on a WireGuard tunnel; empty: no Pi tab |
| `HUB_USER`, `HUB_KEY`, `HUB_TUNNEL` | Its ssh user (default `pi`), key (default `/root/.ssh/hub_status`) and tunnel (default `wg0`) |
| `DEALS_DIR` | Where a server-deal watcher writes `offers.json`; empty: no deals tab |

The Claude tab reads OpenTelemetry from Claude Code sessions on the Docker bridge
(`172.17.0.1:4318`).

## Build and test

```
go vet ./... && go test ./...
go build -o vps-health .
```
