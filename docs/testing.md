# Testing SC25K

## Automated

```sh
go vet ./...
go test ./...          # add -race on Linux/macOS (needs CGO)
```

| Package           | What is covered |
| ----------------- | --------------- |
| `internal/store`  | Plan validation (27 sessions, warm-up first, cool-down last), migrations + seed on a fresh database, re-opening an existing database (idempotent seed, history kept), XP rules (first / repeat / cancel / clamping), run validation, progress and next session, transaction rollback when the XP update fails, profile updates. |
| `internal/server` | Every endpoint through `httptest`: success, `400` validation, `404`, unknown fields, multiple JSON objects, Basic Auth on/off (`/healthz` stays open), static files, CSP header, `405` on non-GET static requests. Photos: upload → downscaled JPEG → list → download → delete, plus non-image, unknown run, bad id and oversized uploads. |

Each test opens its own SQLite file in a temporary directory, so tests are
independent and leave nothing behind. CI (`.github/workflows/ci.yml`) runs
vet, tests with the race detector, a CGO-free build and `docker build` on
every push and pull request.

## Manual smoke test (before a release)

The workout loop lives in the browser and depends on timers, audio and
device APIs, so check it by hand on a real phone. It takes about 5 minutes.

Start from an empty database:

```sh
go run . -db data/smoke.db
```

Open the app on the phone (same Wi-Fi: `http://<your-pc-ip>:8080`, or a
deployed instance).

### Home

- [ ] Onboarding shows on first visit (3 steps, BACK/NEXT, START! closes it) and not again after a reload.
- [ ] "?" opens the help dialog.
- [ ] Week 1 is unlocked; weeks 2–9 show a lock and a toast when tapped.
- [ ] Scrolling zooms the cartridge in the middle of the screen; captions are not covered.
- [ ] TODAY'S MISSION shows WEEK 1 · DAY 1 and opens the overview when tapped.

### Workout

- [ ] Week 1 → Day 1 → overview shows 30 MIN, 8x run cycles, reward 115 XP.
- [ ] START RUN → workout screen, timer at 05:00, "PRESS START" blinking.
- [ ] Green button starts; the countdown moves; the screen does not dim.
- [ ] Green button pauses; the countdown stops; the page title shows the time while running.
- [ ] SKIP WARMUP jumps to RUN 01:00 and disappears.
- [ ] At the end of an interval there is a beep + vibration and the phase/GIF changes.
- [ ] Lock the phone for 30 s while running, unlock: the time moved on by ~30 s.
- [ ] Reload the page while running: "RUN RESTORED" toast, timer still correct and running.
- [ ] Red button → WARNING dialog; NO resumes (if it was running), YES saves and returns home.
- [ ] Quitting within the first minute shows "RUN DISREGARDED" and saves nothing.

To reach the end quickly, open the browser console and run:

```js
const w = JSON.parse(localStorage.getItem('sc25k.workout'));
w.activeMs = (w.stage.totalSeconds - 5) * 1000; w.runningSince = Date.now();
localStorage.setItem('sc25k.workout', JSON.stringify(w)); location.reload();
```

### Finish

- [ ] MISSION COMPLETE with confetti, victory sound and the XP counter animating to +115.
- [ ] The note says DAY SAVED and names the next session.
- [ ] CONTINUE → home: Week 1 shows one green pip, XP is 115, mission is Day 2.
- [ ] Repeating Week 1 Day 1 shows "REPEAT RUN — 50% XP" and awards 57 XP.

### Photo and share

- [ ] On MISSION COMPLETE, ADD PHOTO opens the camera/gallery; after upload the photo shows on the card and the button reads CHANGE PHOTO.
- [ ] SHARE opens the phone's share sheet with a 1080×1350 image (photo on top, title fits the width); on desktop it downloads the PNG.
- [ ] Without a photo the share image uses the week's cartridge art.
- [ ] MEMORY shows a thumbnail; tapping it opens the photo with REMOVE; runs without a photo have a PHOTO button.
- [ ] A photo taken with location enabled has no GPS data after download (`exiftool` or the phone's photo info).

### Players

- [ ] Fresh install opens NEW GAME and asks for the setup code from the server log; a wrong code is refused.
- [ ] An upgraded install keeps its XP after setup.
- [ ] Right after a run, the next workout overview shows the rest-day tip; a day later it does not.
- [ ] Admin adds a player, resets their password, deletes them (cancel first, then confirm).
- [ ] The new player starts at 0 XP, has an empty MEMORY and no PLAYERS panel.
- [ ] After logout the next player sees none of the previous one's data, offline too.
- [ ] RANKING lists everyone and highlights you.
- [ ] DOWNLOAD BACKUP gives a zip; restoring it into an empty data dir brings back players, runs and photos.

### Shop

- [ ] With one player only, SHOP explains that it needs two players.
- [ ] CREATE: list an item for another player; it shows under your offers as WAITING and can be deleted.
- [ ] The other player sees it under FOR ME; BUY NOW is disabled without enough XP.
- [ ] Buying asks for confirmation, shows the ticket, and lowers the wallet (not the ranking XP).
- [ ] Bought items show PAID and TICKET; the creator sees PAID and can no longer delete it.
- [ ] Five console ports fit a 360 px wide phone.

### Trophies and language

- [ ] First clear on an empty database shows "TROPHY UNLOCKED! FIRST STEP" under the XP.
- [ ] PROFILE → TROPHIES shows 1/11; locked trophies are grey with a progress bar.
- [ ] A phone in Portuguese opens in pt-BR; LANGUAGE switches instantly and survives a reload.
- [ ] In pt-BR no text falls back to a system font (no accented glyphs anywhere).

### Memory card and profile

- [ ] MEMORY lists the runs newest first with CLEAR / REPEAT / QUIT xx% badges.
- [ ] PROFILE: renaming saves (upper-cased), stats match, SOUND/VIBRATION toggles persist after reload.

### Offline

Needs HTTPS (or localhost) for the service worker.

- [ ] Open the app once online and wait a few seconds (it caches all 27 workouts).
- [ ] Airplane mode, close the tab, open the app again: home, cartridges and XP load.
- [ ] Still offline: pick any unlocked day, the overview opens and the run starts.
- [ ] Finish it (console shortcut above): "OFFLINE — RUN SAVED ON THIS DEVICE"; ADD PHOTO is hidden.
- [ ] MEMORY shows the run as WAITING SYNC.
- [ ] Sync it the next day: MEMORY shows the day it was run, not the day it synced.
- [ ] Lost answer: with a weak signal the run may save on the server while the phone queues it; after sync it appears once and XP is counted once.
- [ ] Turn airplane mode off: "1 OFFLINE RUN SYNCED!" and XP updates.

### Deployment

- [ ] `curl https://<host>/healthz` returns `{"database":"ok","status":"ok"}`.
- [ ] With `SC25K_PASSWORD` set, the browser asks for a password; wrong passwords are rejected.
- [ ] After a restart/redeploy, progress and history are still there.
