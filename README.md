# Health

Health is a live dashboard for one Linux server and the self-hosted apps on it, made for the person
who runs them: the server's CPU, memory, disks and network, every app's state, and alerts on the
phone when something goes down. It is one Go binary with no database, served at
`health.<your domain>` and installable as a home-screen app.

## What it does

- **The server at a glance:** CPU, memory, memory pressure, disk use broken down by what the space is
  for, network, uptime and load, refreshed live.
- **Every app's state:** whether its systemd unit runs and its health address answers, how much memory
  it uses, out-of-memory warnings, and a "last 7 days" strip of its outages. The list of apps comes
  from Deploy's app list; the infrastructure units that keep the server running are shown smaller
  beside them.
- **A watchdog:** a unit that has been down for 30 seconds is restarted once, and after a minute an
  alert goes out (and another when it is back). It stands back while a deploy is restarting the app on
  purpose, and leaves switched-off apps alone.
- **Alerts on the phone:** standard Web Push straight to the Health home-screen app, with ntfy as the
  fallback when no phone took the alert. Other scripts on the server can send alerts the same way
  through a local inbox.
- **Deploys in flight:** what Deploy is installing and each push on its way, read from Deploy. Health
  only shows this; it cannot deploy anything.
- **Optional tabs**, each off until set up:
  - **Claude:** per-turn time, tokens and cost from Claude Code sessions (OpenTelemetry) and the
    account's usage limits, and the tasks finished per minute of work, day by day.
  - **Pi:** the health of a Raspberry Pi at home reached over a WireGuard tunnel, plus a home internet
    speed test every 3 hours.
  - **Deals:** offers from a separate cheaper-server watcher, with a history of what changed.
- **Real opening times:** the apps on the domain can report how long they took to open on the phone,
  and Health keeps a week of those numbers.
- **For other apps:** two small public, CORS-enabled routes, `/api/fleet` (each app up or down) and
  `/api/services` (switched on or off), for a launcher page on the domain.

## How it works

- Go standard library only; the pages and scripts in `static/` are built into the binary. Data that
  must survive restarts (outages, seen warnings, when a service ran out of memory, opening times, cached app icons, optional
  archives, the phones signed up for alerts and Health's own push key) is kept as small JSON and
  JSON-lines files in its data folder.
- It reads systemd, `/proc` and cgroup files for the numbers.
- **The dashboard needs no root.** The seven things that do are done by a second process of the same
  program, `vps-health helper`, which only the dashboard's account can reach, over a unix socket: restarting
  a watched unit that is down, folder sizes, the workspace container (Docker and its processes), the
  WireGuard peer, the app list out of Deploy's config file, and the two reads of the Claude account's
  usage. A request names a job and nothing else (a restart also names the unit), and the secrets the
  jobs come across stay in the helper. `ops/` has the systemd units; `rootjobs/` is the door, `helper.go`
  the list of jobs. Without `HEALTH_HELPER` the dashboard does these jobs itself and has to run as root.
- It reads Deploy's config file (never writes it) and Deploy's loopback port `127.0.0.1:8203/state`.
- The dashboard listens on `127.0.0.1:8200` only; put Caddy or another reverse proxy in front. A
  second loopback port, `127.0.0.1:8201`, is the alert inbox for local scripts and refuses anything
  that came through a proxy. The Claude tab's OpenTelemetry listener sits on the Docker bridge at
  `172.17.0.1:4318`, so sessions inside a container can reach it.
- Sign-in is not handled here: Health asks a separate sign-in service who the cookie belongs to
  (`GET /api/me`) and keeps each answer 15 seconds. While that service restarts, a cookie it already
  approved keeps working: the owner's until the cookie expires, anyone else's for 5 minutes. Every
  route declares the privilege it needs (view or edit) or is marked public, and a test fails the
  build otherwise.
- It can run as two copies (`vps-health@a` on port 8200 and `@b` on 8205) that Deploy switches
  between, for deploys with no downtime. `vps-health.service` in this repo is an example unit.

## Running it

You need Go 1.27.5 or newer (see `go.mod`) and a Linux server with systemd for the numbers to mean
anything.

```
git clone https://github.com/<owner>/vps-health
cd vps-health
go vet ./... && go test ./...
go build -o vps-health .
```

Releases are built with the version set at link time: `go build -ldflags "-X main.version=v1"`.

To start it:

```
BASE_DOMAIN=example.org HEALTH_DIR=./data DEPLOY_DIR=./deploy ./vps-health
```

Then `http://127.0.0.1:8200/version` answers at once. The dashboard itself sends you to the sign-in
service at `auth.<domain>`, so it needs that service running. On a real server run it under an account of
its own with the root helper beside it (see `ops/`).

## Settings

Environment variables, for example in an environment file the systemd unit loads:

| Name | What it does | Default |
|---|---|---|
| `BASE_DOMAIN` | Your domain (required). Health is `health.<domain>`, the sign-in `auth.<domain>`. | none |
| `PORT` | The dashboard's port. | `8200` |
| `HEALTH_DIR` | Health's data folder. | a fixed system folder, see `site/site.go` |
| `HEALTH_HELPER` | The root helper's socket. Empty: the dashboard does the root jobs itself. | empty |
| `DEPLOY_DIR` | Deploy's data folder, where its app list (`deploy-config.json`) is read. | a fixed system folder, see `deploys/deploys.go` |
| `AUTH_ME_URL` | Where the sign-in service answers who is signed in. | `http://127.0.0.1:8209/api/me` |
| `NTFY_URL` | An ntfy topic for alerts no phone took. Empty: such alerts are only logged. | empty |
| `CODER_CONTAINER` | A workspace container to watch and show with the apps. | empty |
| `CLAUDE_USAGE` | `on`: read the Claude account's usage and sign-in from that container (needs `CODER_CONTAINER`). | off |
| `CLAUDE_CREDENTIALS` | Where Claude Code's sign-in file sits inside the container. | `~/.claude/.credentials.json` of the container's user |
| `CLAUDE_PROMPT_ARCHIVE` | `on`: keep every prompt's text in the data folder, so the Claude tab survives restarts. | off |
| `SESSIONS_API` | A session list to read Claude session names from, so the Claude tab shows names, not ids. | `http://127.0.0.1:8221/api/sessions` |
| `HUB_ADDR` | The home Pi's address on the WireGuard tunnel. Empty: no Pi tab. | empty |
| `HUB_USER` | The ssh user on the Pi. | `pi` |
| `HUB_KEY` | The ssh key for the Pi, which the Pi accepts for one status command only. A systemd credential named `hub-key` goes first. | a key file in root's `.ssh` folder, see `pi/pi.go` |
| `HUB_TUNNEL` | The WireGuard interface the Pi is on. | `wg0` |
| `DEALS_DIR` | Where a server-deal watcher writes `offers.json`. Empty: no deals tab. | empty |

Switches take `on`, `true`, `1` or `yes`.

## Licence

MIT, see LICENSE.
