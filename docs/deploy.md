# Deploying SC25K

SC25K is one process plus one SQLite file. Anything that can run a Linux
binary or a container and keep a file on disk can host it. Two documented paths (written
from the platform docs; **not yet exercised on a real server**):

- **[Fly.io](#flyio)** — container + persistent volume, HTTPS included.
- **[Your own VPS](#vps-systemd--caddy)** — binary + systemd + Caddy for HTTPS.

> **First run: the setup code.** Until the first player exists, the server
> prints a line like `setup_code=K7QM-2XDP` to its log on every start. The
> NEW GAME screen asks for it, so only someone who can read the log (you) can
> create the admin. Find it with `fly logs` or `journalctl -u sc25k`. It
> is stored in the database, so it stays the same across restarts, and it is
> deleted once setup is done. Set `SC25K_SETUP_CODE` to choose it yourself.
> `SC25K_PASSWORD` remains available as an extra outer gate if you want the
> whole app hidden.
>
> `SC25K_CLIENT_IP_HEADER` must only name a header your proxy overwrites or
> appends to; leave it empty when the app is reached directly.

---

## Fly.io

Prerequisites: [`flyctl`](https://fly.io/docs/flyctl/install/) and `fly auth login`.

```sh
# 1. Create the app from the bundled fly.toml (choose a unique name when asked)
fly launch --no-deploy --copy-config

# 2. Persistent storage for the database (same region as the app)
fly volumes create sc25k_data --size 1

# 3. Protect it
fly secrets set SC25K_PASSWORD='a-long-random-password'

# 4. Ship it
fly deploy
fly logs | grep setup_code   # the code for the NEW GAME screen
fly open
```

Notes:

- Keep **one machine**. SQLite lives on a single volume; `fly scale count 1`.
  The machine stops when idle and starts on the next request
  (`auto_stop_machines`), which keeps costs down.
- Health checks hit `/healthz`.
- Logs: `fly logs` (JSON, one line per API request).
- The image has no shell; the DB is at `/data/sc25k.db` on the volume.

### Backups on Fly

Fly takes daily volume snapshots (kept 5 days by default):
`fly volumes snapshots list sc25k_data`. For an extra copy on your machine:

```sh
fly ssh sftp get /data/sc25k.db ./sc25k-backup.db
```

Photos live in `/data/photos/` on the same volume (covered by the snapshots).

> Offline mode (service worker), the camera and the share sheet need HTTPS.
> Fly.io and the Caddy setup below provide it; plain `http://<ip>:8080`
> works only on `localhost`.

For a fully consistent copy while the app is running, see
[Backups](#backups) below (the image has no shell tools, so stop the app first
or copy the `-wal` file too).

---

## VPS (systemd + Caddy)

Written for Debian/Ubuntu; other systemd distros should be similar.

### 1. Build and copy the binary

From your machine (PowerShell):

```powershell
$env:GOOS="linux"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
go build -trimpath -ldflags "-s -w" -o sc25k .
scp sc25k deploy/sc25k.service deploy/Caddyfile user@your-vps:~
```

Use `GOARCH=arm64` for ARM servers (Oracle Ampere, Hetzner CAX, Raspberry Pi).

### 2. Install the service

```sh
sudo install -m 755 ~/sc25k /usr/local/bin/sc25k
sudo cp ~/sc25k.service /etc/systemd/system/

# optional but recommended: password
echo "SC25K_PASSWORD=a-long-random-password" | sudo tee /etc/sc25k.env
sudo chmod 600 /etc/sc25k.env

sudo systemctl daemon-reload
sudo systemctl enable --now sc25k
journalctl -u sc25k | grep setup_code   # the code for the NEW GAME screen
curl -s localhost:8080/healthz      # {"database":"ok","status":"ok"}
```

The unit uses `DynamicUser` + `StateDirectory`, so the database lives in
`/var/lib/sc25k/sc25k.db` owned by a throw-away system user, and the process
can't write anywhere else.

### 3. HTTPS with Caddy

Point a DNS record (e.g. `run.example.com`) at the VPS, then:

```sh
sudo apt install caddy
sudo cp ~/Caddyfile /etc/caddy/Caddyfile     # edit the domain first
sudo systemctl reload caddy
```

Caddy obtains and renews the TLS certificate automatically. The app only
listens on `127.0.0.1:8080`, so it is reachable only through Caddy.

### Docker instead of systemd

```sh
docker build -t sc25k .
docker run -d --name sc25k --restart unless-stopped \
  -p 127.0.0.1:8080:8080 -v sc25k-data:/data \
  -e SC25K_PASSWORD='a-long-random-password' sc25k
```

---

## Backups

The simplest backup: log in as an admin, open PROFILE → PLAYERS and press
**DOWNLOAD BACKUP**. You get a zip with a consistent copy of the database and
every photo, taken while the app keeps running. To restore, stop the app,
unzip it into the data directory (`sc25k.db` plus `photos/`), delete any
`sc25k.db-wal` / `sc25k.db-shm` there, and start the app.

For automatic backups on a server, use the options below.

The whole state is the SQLite database plus the `photos/` directory next to
it (`/data/photos` on Fly, `/var/lib/sc25k/photos` on the VPS). Photos are
plain JPEG files that are never modified after upload, so `cp -r` / `rsync`
is enough for them.

The database runs in WAL mode, so a plain `cp` of a live database can miss
recent writes. Safe options:

```sh
# online, consistent copy (needs the sqlite3 CLI)
sqlite3 /var/lib/sc25k/sc25k.db ".backup '/root/backups/sc25k-$(date +%F).db'"

# or: stop, copy, start
sudo systemctl stop sc25k && sudo cp /var/lib/sc25k/sc25k.db ~/sc25k.db && sudo systemctl start sc25k
```

A daily cron entry for the first option:

```cron
15 3 * * * sqlite3 /var/lib/sc25k/sc25k.db ".backup '/root/backups/sc25k-$(date +\%F).db'" && find /root/backups -name 'sc25k-*.db' -mtime +30 -delete
```

To restore: stop the service, replace the file (delete any `-wal`/`-shm` next
to it), start the service.

## Upgrades

1. Back up the database.
2. Replace the binary (`sudo install -m 755 sc25k /usr/local/bin/sc25k`) or
   `fly deploy`.
3. Restart (`sudo systemctl restart sc25k`).

Schema migrations and plan updates are applied automatically at startup, inside
transactions. If a migration fails the app refuses to start and leaves the
database unchanged — check `journalctl -u sc25k` / `fly logs`.
