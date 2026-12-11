# SC25K HTTP API

All endpoints speak JSON. Errors always look like:

```json
{ "error": "human readable message" }
```

| Status | Meaning |
| ------ | ------- |
| 400    | Invalid input (bad id, unknown field, failed validation) |
| 401    | Not logged in (or the outer `SC25K_PASSWORD` gate rejected the request) |
| 403    | Admins only, or a cross-origin write was blocked |
| 429    | Too many login attempts (10 per 15 min per client IP) |
| 404    | Unknown stage, run or endpoint |
| 413    | Photo upload too large |
| 500    | Unexpected server error (details are only in the server log) |

Request bodies must be a single JSON object (max 4 KB); unknown fields are
rejected. Timestamps are RFC 3339 UTC strings.

---

## `GET /healthz`

Process and database health. Never requires authentication.

```json
{ "status": "ok", "database": "ok" }
```

Returns `503` when the database is unreachable.

## Accounts

Log in to get an HttpOnly session cookie (180 days). Everything below needs
it, and runs, progress, badges and photos are always those of the logged-in
player. Passwords are PBKDF2-SHA256 hashes; only a hash of the session token
is stored.

| Method | Path | Body | Notes |
| ------ | ---- | ---- | ----- |
| GET | `/api/auth/state` | | `{needsSetup, user}`; public |
| POST | `/api/auth/setup` | `{name, password, setupCode}` | First run only: claims player 1 as admin. `setupCode` is printed in the server log; wrong code → `403` (rate limited like logins) |
| POST | `/api/auth/login` | `{name, password}` | Returns the profile |
| POST | `/api/auth/logout` | | `204` |
| POST | `/api/auth/password` | `{current, new}` | Logs out the other sessions |
| GET | `/api/ranking` | | `[{id, name, xp, cleared, runs}]` by XP |
| GET | `/api/users` | | Admin |
| POST | `/api/users` | `{name, password, isAdmin}` | Admin |
| DELETE | `/api/users/{id}` | | Admin; erases runs and photos |
| PUT | `/api/users/{id}/password` | `{password}` | Admin; logs that player out |
| GET | `/api/admin/backup` | | Admin; zip with `sc25k.db` (consistent copy via `VACUUM INTO`) and `photos/` |

Profiles also carry `id` and `isAdmin`. Passwords are 6-128 characters.

## `GET /api/stages`

All 27 sessions ordered by week and day.

```json
[
  {
    "id": 1, "week": 1, "day": 1,
    "name": "Week 1 Day 1",
    "summary": "Run 60s, walk 90s ×8",
    "totalSeconds": 1800,
    "runSeconds": 480,
    "xp": 115
  }
]
```

`xp` is what a first completion is worth. Stage ids are stable:
`id = (week - 1) * 3 + day`.

## `GET /api/stages/{id}`

One session plus its intervals in execution order. Interval `type` is one of
`warmup`, `walk`, `run`, `cooldown`; `duration` is in seconds.

```json
{
  "id": 13, "week": 5, "day": 1, "name": "Week 5 Day 1",
  "summary": "Run 5m, walk 3m ×2, run 5m",
  "totalSeconds": 2340, "runSeconds": 900, "xp": 155,
  "intervals": [
    { "type": "warmup", "duration": 300 },
    { "type": "run", "duration": 300 },
    { "type": "walk", "duration": 180 }
  ]
}
```

## `GET /api/progress`

Everything the home screen needs.

```json
{
  "profile": { "name": "RUNNER", "xp": 145, "soundEnabled": true, "vibrationEnabled": true, "createdAt": "2026-11-30T05:00:00Z" },
  "completedStageIds": [1],
  "completedCount": 1,
  "totalCount": 27,
  "nextStage": { "id": 2, "week": 1, "day": 2, "...": "..." },
  "totalRuns": 2,
  "totalRunSeconds": 2700
}
```

`nextStage` is the first session (by week/day) never completed, or `null`
when the whole program is done.

## `GET /api/runs?limit=50`

Run history, newest first. `limit` is 1–500 (default 50).

```json
[
  {
    "id": 2,
    "stage": { "id": 2, "week": 1, "day": 2, "...": "..." },
    "status": "canceled",
    "completedSeconds": 900,
    "elapsedSeconds": 900,
    "progress": 0.5,
    "isRepeat": false,
    "xpEarned": 30,
    "createdAt": "2026-11-30T05:21:10Z"
  }
]
```

## `POST /api/runs`

Record a finished or abandoned workout.

```json
{
  "stageId": 2,
  "status": "completed",
  "completedSeconds": 1800,
  "elapsedSeconds": 1834
}
```

| Field              | Notes |
| ------------------ | ----- |
| `stageId`          | Required, 1–27. |
| `status`           | `"completed"` or `"canceled"`. |
| `completedSeconds` | Seconds of the plan actually done. Ignored for `completed` (the full session counts); clamped to the session length for `canceled`. |
| `elapsedSeconds`   | Wall-clock time spent moving, pauses excluded. 0 – 21600. |
| `clientId`         | Optional. Random id (up to 64 of `A-Z a-z 0-9 - _`) chosen when the run ends. Sending the same id again returns the stored run with `"duplicate": true` and changes nothing, so retries are safe. |
| `finishedAt`       | Optional RFC 3339 time the run ended, so runs synced later keep their real date. Ignored (server time used) if it is in the future or over a year old. |

The server decides the reward (see `internal/store/rewards.go`):

| Case                 | XP |
| -------------------- | -- |
| First completion     | `100 + 10·week + 5·day` |
| Repeat completion    | half of the above |
| Canceled             | `floor(XP that completing would pay × progress ÷ 2)` |

A run is a repeat if the session already had a `completed` run finished before it. When an older run is synced after newer ones of the same session (offline queue), the newer ones are re-marked as repeats and their extra XP is taken back, so the totals match an in-order sync.

A session counts as cleared once it has at least one `completed` run. The run
insert and the XP update happen in one transaction.

Response `201`:

```json
{ "run": { "id": 3, "xpEarned": 120, "isRepeat": false, "...": "..." },
  "profile": { "name": "RUNNER", "xp": 265, "...": "..." },
  "newBadges": ["first-run"] }
```

`newBadges` lists the trophies this run unlocked (usually `[]`).

## `GET /api/badges`

Every trophy, in display order, with its progress. Badges are computed from
the run history on each request (nothing is stored), so rule changes apply
retroactively. Names and descriptions are translated by the UI from the id.

```json
[
  { "id": "first-run", "unlocked": true, "unlockedAt": "2026-11-30T05:20:52Z", "progress": 1, "goal": 1 },
  { "id": "halfway", "unlocked": false, "progress": 3, "goal": 14 }
]
```

| id               | Unlocks when |
| ---------------- | ------------ |
| `first-run`      | first completed session |
| `week-1`         | all 3 days of week 1 cleared |
| `on-fire`        | 3 completed runs within 7 days |
| `comeback`       | a session cleared after having quit it before |
| `regular`        | 10 completed runs (repeats count) |
| `twenty-minutes` | week 5 day 3 (20 min non-stop) cleared |
| `halfway`        | 14 different sessions cleared |
| `photographer`   | 5 runs with a photo |
| `xp-1000`        | 1000 XP earned |
| `ten-hours`      | 10 hours moving (`progress`/`goal` in minutes) |
| `five-k`         | all 27 sessions cleared |

`unlockedAt` is the time of the run that crossed the goal. The rules live in
`internal/store/badges.go`.

## Shop

Players list rewards for each other and buy them with XP. The wallet
balance is lifetime XP minus what was spent; ranking and trophies keep
using lifetime XP.

| Method | Path | Body | Notes |
| ------ | ---- | ---- | ----- |
| GET | `/api/shop` | | `{wallet: {earned, spent, balance}, forMe: [...], mine: [...], players: [{id, name}]}` |
| POST | `/api/shop/offers` | `{recipientId, title, price}` | Title 1–60 chars (upper-cased), price 1–99999 XP, not for yourself |
| POST | `/api/shop/offers/{id}/buy` | | Only offers made for you; `400` if already bought or not enough XP. Returns `{offer, wallet}` |
| DELETE | `/api/shop/offers/{id}` | | Only your own offers, only while not bought |

An offer is `{id, title, price, creator: {id, name}, recipient: {id, name}, createdAt, purchasedAt}`
(`purchasedAt` is `null` while it is for sale).

## Run photos

Optional photo evidence, one per run. Runs that have one include
`"photoUrl": "/api/runs/3/photo?v=run-3-1796….jpg"` in `GET /api/runs`
(the `v` parameter changes when the photo is replaced, so the URL is
cacheable forever).

### `PUT /api/runs/{id}/photo`

Body: the raw image bytes (`image/jpeg` or `image/png`, max 8 MB, max
6000 px per side) — not multipart. The server decodes the image, scales it
down to at most 1600 px on the longest side and stores it as JPEG. Re-encoding
drops all metadata, including EXIF GPS location. Replacing a photo deletes the
old file.

```json
{ "photoUrl": "/api/runs/3/photo?v=run-3-1796064202748757800.jpg", "newBadges": [] }
```

`400` for anything that is not a decodable JPEG/PNG, `404` for an unknown run,
`413` when the body is too large.

### `GET /api/runs/{id}/photo`

The JPEG, or `404` when the run has no photo.

### `DELETE /api/runs/{id}/photo`

Removes the photo. `204` on success.

Photos are stored as files in `SC25K_PHOTOS_DIR` (default: a `photos`
directory next to the database).

## `GET /api/profile`

```json
{ "name": "RUNNER", "xp": 265, "soundEnabled": true, "vibrationEnabled": true, "createdAt": "..." }
```

## `PATCH /api/profile`

Any subset of:

```json
{ "name": "pedro", "soundEnabled": false, "vibrationEnabled": true }
```

`name` is trimmed, upper-cased and must be 1–24 characters. Returns the
updated profile.
