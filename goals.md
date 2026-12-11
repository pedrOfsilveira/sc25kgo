# SC25K Go — goals and roadmap

## Product goal

A lightweight Couch to 5K app that is fast to start, simple to use, and easy to
maintain. It keeps the retro SNES look of the original
[SC25K](https://github.com/pedrOfsilveira/sc25k) but replaces Quasar/Vue +
Supabase with **one small Go binary + one SQLite file** you can self-host on a
VPS or Fly.io.

The first release does one thing well: guide a runner through the complete
9-week, 27-session C25K program and remember their progress.

## Principles

- Ship one small Go binary with embedded migrations, seed data and web assets.
- Use SQLite (pure-Go driver, no CGO) for persistence.
- Prefer the Go standard library (`net/http` routing, `log/slog`, `embed`).
- Plain HTML, CSS and vanilla JavaScript; no SPA framework, no build step.
- Usable on a phone, no third-party network requests (fonts/images are local).
- Add features only when they improve the core run experience.

## Architecture decisions (from the Supabase version)

| Supabase version            | Go version                                     |
| --------------------------- | ---------------------------------------------- |
| Supabase Postgres + RLS     | SQLite file, every query scoped to the player              |
| Supabase Auth (accounts)    | Name + password with session cookies; optional outer HTTP Basic Auth (`SC25K_PASSWORD`) when exposed on the internet |
| Supabase Storage (photos)   | JPEG files on disk next to the database (optional photo per run) |
| Plan in `src/data/treinos.js` | Plan in Go (`internal/store/plan.go`), seeded into SQLite at startup |
| Random XP on the client     | Deterministic XP computed on the server        |
| Quasar components / SCSS    | Hand-written CSS ported from the original styles |
| Vercel                      | Docker image → Fly.io (volume) or VPS (systemd + Caddy) |

## Phase 0 — make the core reliable ✅

- [x] Fix `/api/usser/{id}`; consistent JSON errors (`400`/`404`/`500`).
- [x] JSON field names, empty arrays as `[]`.
- [x] Transactional run recording with server-side rewards.
- [x] SQLite foreign keys and uniqueness/order constraints.
- [x] Replace the checked-in development database with embedded, versioned
      migrations and idempotent seed data.
- [x] Graceful shutdown, server timeouts, env-based configuration.
- [x] Pure-Go SQLite driver (`modernc.org/sqlite`) so builds need no C compiler.
- [x] Drop Chi in favour of the Go 1.22+ `net/http` pattern router.

## Phase 1 — MVP: complete workout loop ✅ (first implementation)

### Training plan

- [x] Seed all 9 weeks / 27 sessions (same plan as the original app).
- [x] Store every warm-up, walk, run and cool-down interval in order.
- [x] Validate the plan (types, durations, warm-up first, cool-down last) in tests.
- [x] Show session duration and interval summary before a run starts.

### Run experience

- [x] Home screen with the cartridge grid, today's mission and XP.
- [x] Workout screen: current interval, countdown, next interval, total progress.
- [x] Start, pause, resume, skip warm-up and cancel (with confirmation).
- [x] Timer derived from timestamps, so backgrounding/reloading keeps it right.
- [x] Sound and vibration cues with toggles; screen wake lock while running.

### Progress

- [x] One local profile; no sign-up.
- [x] Record completed and canceled runs with elapsed time and progress.
- [x] Full XP on first completion, 50% on repeats, partial XP on cancel.
- [x] XP update + run insert in one transaction.
- [x] Next recommended session and run history ("MEMORY").
- [x] Weeks unlock when the previous week is complete; repeats allowed.
- [x] Runs that fail to save (offline) are queued in the browser and retried;
      each carries an id and its finish time, so retries never double-count
      and late syncs keep the real date.

## API

| Method | Path                | Purpose                                   |
| ------ | ------------------- | ----------------------------------------- |
| GET    | `/healthz`          | Process + database health                 |
| GET    | `/api/stages`       | All 27 sessions with durations            |
| GET    | `/api/stages/{id}`  | One session and its intervals             |
| GET    | `/api/progress`     | Profile, next session, completion summary |
| GET    | `/api/runs`         | Run history (newest first)                |
| POST   | `/api/runs`         | Record a completed or canceled run        |
| GET    | `/api/profile`      | Profile and preferences                   |
| PATCH  | `/api/profile`      | Update name / sound / vibration           |

Full details in [docs/api.md](docs/api.md).

## Phase 2 — quality and release ✅

- [x] Store tests on a temporary SQLite database (seed, rewards, repeats, cancel).
- [x] Handler tests with `httptest` (success, validation, not-found, auth).
- [x] Transaction rollback test (a trigger makes the XP update fail).
- [x] CI: `go vet ./...`, `go test -race ./...`, `docker build` on every push.
- [x] Manual smoke-test checklist for the workout loop ([docs/testing.md](docs/testing.md)).
- [x] Dockerfile (multi-arch, cross-compiled), `fly.toml`, systemd unit and backup notes.
- [x] Tagged releases: pushing `vX.Y.Z` builds linux/amd64, linux/arm64,
      windows/amd64 and darwin/arm64 binaries + SHA256SUMS, and pushes
      `ghcr.io/pedrofsilveira/sc25kgo` (`.github/workflows/release.yml`).
- [ ] First deploy (Fly.io or VPS) and a full smoke test on a phone.
- [ ] Automated browser test of the workout loop (Playwright), if manual
      checks start to hurt.

## Phase 3 — nice to have, from the original app

Reconsider only once the 27-session journey is reliable and in use:

- [x] PWA: service worker caches the shell and all 27 workouts; the app opens
      and runs fully offline, runs sync later.
- [x] Share card: 1080×1350 canvas image (photo or cartridge art, XP,
      week/day, time) via the Web Share API or download.
- [x] Photo evidence: optional photo per run, resized on the phone, re-encoded
      on the server (EXIF/GPS stripped), stored in `SC25K_PHOTOS_DIR`.
- [x] Multiple profiles on one instance: login, admin, private history.
- [x] Badges: 11 trophies derived from run history (no extra tables),
      announced on unlock, shown in the profile.
- [x] Languages: English + pt-BR (unaccented, the pixel fonts have no
      accents), auto-detected and switchable.
- [x] Ranking by XP.
- [x] Admin backup download (database + photos in one zip).
- [x] First-run setup code from the server log (no race to claim a new instance).
- [x] Rest-day tip when starting a run less than 20 h after the last one.
- [x] Shop: players list rewards for each other and buy them with XP
      (wallet = lifetime XP − spent; the ranking keeps lifetime XP).
