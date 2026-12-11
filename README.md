# SC25K Go

A retro, SNES-styled **Couch to 5K** trainer you host yourself.

It is the Go rewrite of [SC25K](https://github.com/pedrOfsilveira/sc25k): same
cartridge UI and 9-week / 27-session program, but instead of Quasar + Supabase
it is **one ~12 MB binary and one SQLite file**. No cloud
services, no build step for the front-end.

```
┌──────────── sc25k (single Go binary) ─────────────┐
│  web/static (embedded)   HTML · CSS · vanilla JS   │
│  internal/server         net/http routes + JSON    │
│  internal/store          SQLite, migrations, plan  │
└───────────────────────────┬────────────────────────┘
                            │
                     data/sc25k.db
```

## Features

- Full C25K plan (9 weeks × 3 days), seeded automatically on first start.
- Guided workout: countdown per interval, next interval, total progress bar,
  sound + vibration cues, screen wake lock, skip warm-up, pause and quit.
- The timer is derived from timestamps, so locking the phone, switching apps or
  reloading the page never makes it drift; an interrupted workout is restored.
- XP: full reward on first clear, 50 % on repeats, partial XP when quitting.
  Weeks unlock when the previous week is cleared.
- Run history ("MEMORY CARD") and a profile page with stats and settings.
- 11 trophies (first run, 3 runs in a week, comeback, halfway, 5K hero…)
  computed from your history and announced the moment you unlock them.
- English and Brazilian Portuguese, picked from the phone's language and
  switchable in the profile (strings in `web/static/js/i18n.js`).
- Works offline: a service worker caches the app and all 27 workouts, and runs
  that can't reach the server (no signal mid-park) are queued on the phone and
  synced automatically later. Installable as a PWA ("Add to Home Screen").
- Optional photo per run (camera or gallery), resized on the phone and
  re-encoded on the server with metadata (GPS) stripped.
- Share card: a 1080×1350 image of the finished run (photo or cartridge art,
  XP, week/day, time) through the phone's share sheet, or downloaded.
- Several players per instance, each with a password and private history, plus
  a ranking. The first player is the admin and adds the others; creating it
  needs a one-time code printed in the server log, so nobody else can claim
  a fresh instance.
- Optional outer password (HTTP Basic Auth) to hide the whole app.
- One-click backup for admins: a zip with the database and all photos.
- Runner's shop, as in the original: list a reward for another player
  ("PIZZA NIGHT", 800 XP); they buy it with XP and get a ticket to claim it.

## Quick start

Requirements: [Go 1.26+](https://go.dev/dl/). No C compiler needed.

```sh
go run .
# → open http://localhost:8080
```

The database is created at `data/sc25k.db` and photos go to `data/photos/`.
Delete the `data` directory to start over.

Build a release binary:

```sh
go build -trimpath -ldflags "-s -w" -o sc25k .
./sc25k -addr :8080 -db /path/to/sc25k.db
```

Cross-compile for a Linux VPS from Windows (PowerShell):

```powershell
$env:GOOS="linux"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"; go build -trimpath -ldflags "-s -w" -o sc25k .
```

## Configuration

Flags override environment variables.

| Flag      | Environment          | Default          | Description |
| --------- | -------------------- | ---------------- | ----------- |
| `-addr`   | `SC25K_ADDR`, `PORT` | `:8080`          | Listen address. `PORT` (Fly.io, PaaS) is used when `SC25K_ADDR` is unset. |
| `-db`     | `SC25K_DB`           | `data/sc25k.db`  | SQLite file. The directory is created if missing. |
|           | `SC25K_PASSWORD`     | *(empty)*        | Enables HTTP Basic Auth for everything except `/healthz`. Any username works. |
|           | `SC25K_CLIENT_IP_HEADER` | *(empty)*    | Proxy header holding the client IP, for login rate limiting. Only set behind a proxy. |
|           | `SC25K_PHOTOS_DIR`   | `<db dir>/photos`| Where run photos are stored. |
|           | `SC25K_SETUP_CODE`   | *(random)*       | First-run code for creating the admin. By default a random one is stored in the database and printed to the log. |
|           | `SC25K_LOG_FORMAT`   | `text`           | `json` for structured logs. |
|           | `SC25K_DEV_STATIC`   | *(empty)*        | Serve the UI from this directory instead of the embedded copy (e.g. `web/static`), so front-end edits need only a browser refresh. |
| `-version`|                      |                  | Print the version and exit. |

## Development

```sh
go vet ./...
go test ./...                               # store + HTTP tests on temp databases
SC25K_DEV_STATIC=web/static go run .        # live-edit the UI
```

PowerShell: `$env:SC25K_DEV_STATIC="web/static"; go run .`

### Project layout

```
main.go                     config, logging, HTTP server, graceful shutdown
internal/store/
  store.go                  open DB, run migrations, seed the plan
  migrations/0001_init.sql  schema (append new NNNN_*.sql files, never edit old ones)
  plan.go                   the 27 C25K sessions + validation
  rewards.go                XP rules
  users.go                  accounts, passwords, sessions, ranking
  shop.go                   shop offers, wallet, settings
  badges.go                 trophy rules (derived from run history)
  queries.go                stages, runs, progress, profile
internal/server/
  server.go                 routes, static files, middleware (auth, CSP, logs)
  handlers.go               JSON handlers
  auth.go                   login, sessions, rate limit, player admin
  backup.go                 zip backup download (admin)
  shop.go                   shop endpoints
  photos.go                 photo upload/download, resize + re-encode
web/
  embed.go                  go:embed of web/static
  static/                   index.html, css/app.css, js/{i18n,app}.js, sw.js, fonts, images
deploy/                     systemd unit and Caddyfile for a VPS
docs/                       API reference and deployment guide
goals.md                    roadmap and design decisions
```

### Changing the training plan

Edit `internal/store/plan.go`. The plan is re-seeded on every start (session
ids are stable: `id = (week-1)*3 + day`), and `go test ./...` validates it.
Run history is never touched by the seed.

### Changing the schema

Add `internal/store/migrations/0002_something.sql`. Migrations run in order at
startup, each in a transaction, and are recorded in `schema_migrations`.

## Deployment

See **[docs/deploy.md](docs/deploy.md)** for Fly.io and VPS (systemd + Caddy)
instructions, backups and upgrades. In short:

```sh
fly launch --no-deploy --copy-config
fly volumes create sc25k_data --size 1
fly secrets set SC25K_PASSWORD='a-long-password'
fly deploy
```

Prebuilt binaries and a container image are published for every version tag:

```sh
git tag v0.1.0 && git push origin v0.1.0
# → GitHub release with linux/windows/macOS binaries
# → ghcr.io/pedrofsilveira/sc25kgo:v0.1.0
```

## Testing

`go test ./...` covers the store and the HTTP API. The browser workout loop
has a 5-minute manual checklist in **[docs/testing.md](docs/testing.md)**.

## API

JSON over HTTP, documented in **[docs/api.md](docs/api.md)**.

## Credits

UI, artwork, fonts and training plan come from the original
[SC25K](https://github.com/pedrOfsilveira/sc25k). MIT licensed — see
[LICENSE](LICENSE).
