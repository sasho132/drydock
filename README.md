<div align="center">

<img src="docs/logo.svg" width="88" height="88" alt="">

# Drydock

**Refit your containers. Safely.**

A Docker auto-updater that pulls new images, recreates containers from their
exact configuration, verifies the replacement is healthy, and **automatically
rolls back when it is not.**

<img src="docs/dashboard.png" alt="Drydock dashboard showing containers, pending updates with their reasons, and recent activity" width="940">

<sub>The embedded dashboard: live status, per-container actions, and an audit trail.</sub>

</div>

---

Drydock is built around one rule: **a failed update should never leave your
service down.** If the new container crashes, fails its healthcheck, or does
not answer its health port, Drydock puts the previous container back and tells
you why.

```
┌──────────┐   pull    ┌───────────┐  verify  ┌────────────┐
│  check   │ ────────▶ │ recreate  │ ───────▶ │  healthy?  │
└──────────┘           └───────────┘          └─────┬──────┘
                            ▲                       │ no
                            │      ┌───────────┐    │
                            └──────│ rollback  │ ◀──┘
                                   └───────────┘
```

## Highlights

| Capability | What it gives you |
|---|---|
| Verified updates | Docker healthcheck, TCP/HTTP probe, crash-loop detection |
| Automatic rollback | Previous container restored when the new one fails; the bad image is held |
| Manual rollback | `drydock rollback <container>` restores a previous image ID |
| Crash-safe | Interrupted or killed updates are finished or undone at the next start |
| Update control | Approvals, minimum image age, maintenance windows, semver tag policies |
| Persistent history | Before/after image IDs and config snapshots in a JSON store |
| Flexible scheduling | Global interval or cron, plus per-container schedules |
| Dependency-aware | Links, `depends-on`, Compose `depends_on`, cycle detection |
| Registry-aware | Multi-arch digest matching, 429 backoff, TLS verification, private auth |
| Config as code | Strict YAML, labels, environment variables, and flags |
| Notifications | Webhook, Slack, Discord, ntfy, and email |
| Observability | Structured logs, Prometheus metrics, and a JSON API |
| Embedded dashboard | Live jobs, per-container actions, and an audit trail |
| Concurrency | Dependency levels updated in parallel, safely |

## Quick start

Drydock is published as a multi-platform image (`linux/amd64`,
`linux/arm64`) at `ghcr.io/sasho132/drydock`. Save this as
`docker-compose.yml` in an empty folder:

```yaml
services:
  drydock:
    image: ghcr.io/sasho132/drydock:latest
    container_name: drydock
    restart: unless-stopped
    # Time to finish or undo an update that is in flight when Drydock stops.
    stop_grace_period: 2m
    # The group that owns the Docker socket: 0 on Docker Desktop; on Linux,
    # the number from: stat -c '%g' /var/run/docker.sock
    group_add:
      - "0"
    labels:
      drydock.enable: "false"   # Drydock never updates itself
    environment:
      DRYDOCK_INTERVAL: 6h
      DRYDOCK_API_ENABLED: "true"
      # Read from .env; Compose refuses to start while it is unset.
      DRYDOCK_UI_PASSWORD: ${DRYDOCK_UI_PASSWORD:?set DRYDOCK_UI_PASSWORD in .env}
    ports:
      - "127.0.0.1:8080:8080"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - drydock-data:/var/lib/drydock

volumes:
  drydock-data:
```

On Linux, replace the group number. Put the dashboard password in a `.env` file
beside it, which Compose reads automatically and which only you can read:

```bash
echo "DRYDOCK_UI_PASSWORD=$(openssl rand -base64 24)" > .env
chmod 600 .env
cat .env        # note the password
```

Then see what Drydock would do, without changing anything, and start it:

```bash
docker compose run --rm drydock check
docker compose up -d
```

That is enough: every six hours Drydock checks every running container,
updates the ones whose tag moved, and rolls back anything that fails to start.
Open <http://localhost:8080> and sign in as `admin` with the password from
`.env`. Leave out `DRYDOCK_API_ENABLED`, `DRYDOCK_UI_PASSWORD`, `ports`, and the
`.env` file to run without the [dashboard](#web-dashboard).

For LAN access, change `127.0.0.1` to `0.0.0.0`; if the port is reachable from
the internet, terminate TLS in a reverse proxy and keep `127.0.0.1`. Private
images need registry credentials; see [Private registries](#private-registries).

`latest` is the newest release. To control when Drydock itself changes, use a
version tag such as `ghcr.io/sasho132/drydock:v0.4.4` instead; the
[package page](https://github.com/sasho132/drydock/pkgs/container/drydock)
lists them all.

For a long-running server, use the full Compose file from this repository
instead: it adds a read-only filesystem, dropped capabilities, a healthcheck,
log rotation, and settings in `.env`. See [Deploy on a server](#deploy-on-a-server).

### Without Docker

With Go 1.25 or newer, install the binary and run it as a user who can reach
the Docker socket:

```bash
go install github.com/sasho132/drydock@latest
drydock check
```

State is kept in `$XDG_STATE_HOME/drydock/state.json`. `drydock version` shows
the module version you installed.

## Deploy on a server

The Compose file is production-shaped: nonroot user, read-only root filesystem,
all capabilities dropped, state on a named volume, log rotation, a built-in
healthcheck, and the dashboard bound to loopback by default.

### 1. Install on the server

Prerequisites: Docker Engine with the Compose plugin. Only two files are
needed, the Compose file and the `.env` template:

```bash
mkdir drydock && cd drydock
curl -fsSLO https://raw.githubusercontent.com/sasho132/drydock/main/docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/sasho132/drydock/main/.env.example -o .env

# Use the published image
sed -i "s|^# DRYDOCK_IMAGE=.*|DRYDOCK_IMAGE=ghcr.io/sasho132/drydock:latest|" .env
# Linux: give the container the group that owns the socket
sed -i "s|^DOCKER_GID=.*|DOCKER_GID=$(stat -c '%g' /var/run/docker.sock)|" .env
$EDITOR .env                # set DRYDOCK_UI_PASSWORD
chmod 600 .env

docker compose pull

# Optional: report what would change, without changing anything
docker compose run --rm drydock check

docker compose up -d
docker compose logs -f drydock
```

Keep your own changes out of `docker-compose.yml`, so that updating can replace
it: put them in a `docker-compose.override.yml` beside it, which Compose reads
automatically (see [Discord notifications](#discord-notifications) for an
example).

To build from source instead, clone the repository
(`git clone https://github.com/sasho132/drydock.git`), leave `DRYDOCK_IMAGE`
empty in `.env`, and run `docker compose up -d --build` in the clone.

The dashboard listens on `127.0.0.1:8080` by default. Reach it through an SSH
tunnel:

```bash
ssh -L 8080:127.0.0.1:8080 user@server
# open http://localhost:8080
```

For LAN access set `DRYDOCK_BIND=0.0.0.0` in `.env` (use a TLS reverse proxy if
it is reachable from the internet). Sign in as `admin` with
`DRYDOCK_UI_PASSWORD`; an empty password leaves the dashboard read-only.

### 2. Update Drydock itself

Drydock never updates its own container, so upgrade it deliberately:

```bash
cd drydock
# Newest Compose file; your .env and docker-compose.override.yml are kept
curl -fsSLO https://raw.githubusercontent.com/sasho132/drydock/main/docker-compose.yml
docker compose pull
docker compose up -d
```

With a version tag in `DRYDOCK_IMAGE`, change it to the new version first. Look
at the [`.env` template](https://github.com/sasho132/drydock/blob/main/.env.example)
now and then for new settings. When building from source, run `git pull` and
`docker compose up -d --build` in the clone.

History and rollback snapshots live in the `drydock-data` volume and survive
rebuilds:

```bash
docker run --rm -v drydock-data:/data -v "$PWD":/backup busybox \
  tar czf /backup/drydock-state.tgz -C /data .
```

### Container healthcheck

The `drydock` service defines a Docker healthcheck. Because the runtime image
is distroless and has no shell or `curl`, the check runs the binary itself:

```yaml
healthcheck:
  test: ["CMD", "/drydock", "healthcheck"]
  interval: 30s
  timeout: 10s
  retries: 3
  start_period: 15s
```

`drydock healthcheck` calls the local API's `/readyz` endpoint, which verifies
that the Docker daemon is reachable. If the API is disabled, it pings the
Docker daemon directly. It exits non-zero only when something is wrong, so
Docker reports the container as `unhealthy`.

```bash
docker compose ps                                  # STATUS column shows healthy
docker inspect -f '{{.State.Health.Status}}' drydock
docker inspect -f '{{json .State.Health}}' drydock  # last probe output
```

The healthcheck is informational: Docker does not restart an unhealthy
container. `restart: unless-stopped` still handles process exits.

### Publishing a release

For maintainers, and for forks that publish their own image. Log in to the
GitHub Container Registry once with a token that can write packages:

```bash
gh auth refresh -s write:packages
gh auth token | docker login ghcr.io -u <your-user> --password-stdin
```

Then tag the commit, push the tag, and run `make release`. It builds for
`linux/amd64` and `linux/arm64` with the version, commit, and date stamped in,
and pushes `ghcr.io/sasho132/drydock:<tag>` and `:latest`. When the commit has
several tags it uses the highest.

```bash
git tag v1.2.3 && git push origin v1.2.3
make release
```

`IMAGE=ghcr.io/<you>/drydock` publishes elsewhere, `PLATFORMS=linux/arm64`
narrows the platforms, `LATEST=false` leaves `latest` alone, and `PUSH=false`
only builds. Go cross-compiles for each platform natively, so no emulation is
needed. If `docker buildx` reports that multi-platform builds are not
supported, create a builder for them once: `docker buildx create --use`.

The image's labels link the package to the repository it was built from. A new
package on GitHub is private: make it public in its package settings, or run
`docker login ghcr.io` on every server that pulls it.

### Troubleshooting

| Symptom | Cause |
|---|---|
| `permission denied ... docker.sock` | `DOCKER_GID` does not match the socket's group |
| Dashboard says “read-only” | `DRYDOCK_UI_PASSWORD` is empty |
| `address already in use` | Change `DRYDOCK_PORT` in `.env` |
| `manifest unknown` on `docker compose pull` | The tag in `DRYDOCK_IMAGE` does not exist. Check it on the [package page](https://github.com/sasho132/drydock/pkgs/container/drydock), or leave it empty and build with `up -d --build` |
| `unauthorized` when pulling from `ghcr.io` | The package is private, as a fork's new package is. Make it public, or `docker login ghcr.io` on the server (see [Publishing a release](#publishing-a-release)) |
| The `drydock` row shows `rejected credentials` | An older build tried to update itself. Update Drydock; the Compose service now carries `drydock.enable: "false"` and self-detection is automatic |
| `refused anonymous access` | Without credentials, a registry refuses private and missing repositories, and Docker Hub also refuses an address that made too many anonymous requests. Check the image name; for a private image or Docker Hub's limit, add credentials (see [Private registries](#private-registries)) |
| `limiting requests from this address (429 Too Many Requests)` | The registry's rate limit. Docker Hub's limit is much higher with an account in `registry.auths`; checks of unchanged images do not count toward it |
| Dashboard unreachable from another machine | It is bound to `127.0.0.1`. Set `DRYDOCK_BIND=0.0.0.0` and open the firewall, or use an SSH tunnel |
| `drydock` shows `unhealthy` | Run `docker inspect -f '{{json .State.Health}}' drydock`. `/readyz` fails when the Docker socket is unreachable; also check that `DRYDOCK_API_ADDR` matches the port the API actually bound |
| Healthcheck logs `connection refused` | The API is still starting or `DRYDOCK_API_ADDR` points at a port where nothing is listening. Check `docker compose logs drydock` |
| Rootless Docker | Mount `${XDG_RUNTIME_DIR}/docker.sock` instead of `/var/run/docker.sock` and adjust `DOCKER_GID` |
| `go mod download` times out during `docker build` | Build containers bypass a VPN/Tailscale exit node. Build with host networking: `docker build --network=host ...` or `make docker DOCKER_NETWORK=host` |

## What an update actually does

For each container whose image digest changed:

1. **Pull** the new image (credential-aware, rate-limit aware). The old image
   is never removed.
2. **Snapshot** the container: config, host config, network attachments, and
   the exact image ID.
3. **Stop** it gracefully using its configured `StopSignal` and timeout.
4. **Rename** the old container aside (it is kept, not deleted).
5. **Create** a new container with the *same name and configuration* but the new
   image. Fields that merely mirrored the old image's defaults are dropped so
   the new image's defaults take effect; genuine user overrides are preserved.
6. **Start** it and **verify**:
   - Docker healthcheck → wait for `healthy` (the timeout is extended when it
     is too short for the first probe to finish);
   - otherwise `drydock.health-port` / `health-url` → TCP/HTTP probe;
   - otherwise stay `running` for the settle window without restarting.
7. **On success**: remove the old container, record history, optionally prune
   old images (keeping `keep_images` versions for rollback).
8. **On failure**: remove the half-created container, restore the old container
   under its original name, start it, and record a `rolled_back` entry.

## Safety model

- **Nothing is deleted before the replacement is proven healthy.** The old
  container stays stopped-but-present until verification succeeds.
- **A bad image is not retried.** After an automatic or manual rollback, that
  image is put on hold for the container and reported as pending until a
  different one is published. To try it again use **Retry update** in the
  dashboard, `drydock update --only NAME --force`, or `"force": true` in the
  API. A daemon started with `run --force` does not override holds. A failure
  with a passing cause (say, a database that was briefly down) is held too.
- **New images can age first.** With `min_age` (or `drydock.min-age`), an
  update waits until Drydock has known the new image that long, counted from
  the first check that found it. A release that is pulled or fixed within that
  time is never applied. A tag that changes more often than `min_age` is never
  applied automatically. **Update now** in the dashboard, `drydock update
  --only NAME --force`, or `"force": true` in the API skips the wait; `run
  --force` does not.
- **Dependents wait.** When a container's update fails, containers that depend
  on it are not updated in that run, nor while the failed image is on hold.
  Updating one on its own with `--only` or the dashboard is still possible. A
  registry that cannot be reached does not block anything.
- **Rollbacks use image IDs, not tags**, so a freshly pushed tag cannot
  impersonate the version you rolled back to.
- **The original tag is preserved** in the reserved label
  `io.drydock.image-ref` when a container is rebuilt from an image ID, so
  future updates keep following the tag.
- **Dependency order is respected.** Dependencies are updated before the
  containers that need them. Dependents keep running meanwhile and are not
  restarted because of it.
- **Interruptions are safe.** Stopping Drydock, hitting `--timeout`, or
  disconnecting from the API mid-update restores the previous container. If
  Drydock itself is killed, the next `drydock run` finishes or undoes the
  update, or starts the container again if it was only just being stopped.
  (`--rm` containers leave nothing to recover.) An update does not start when
  the state file cannot be written. Give it time to wind down:
  Compose sets `stop_grace_period: 2m`; with `docker run` use
  `--stop-timeout 120`.
- **Volumes follow the container.** Anonymous volumes are re-attached by name,
  including on rollback, so data is not left behind. (`--rm` containers are
  the exception: Docker deletes their anonymous volumes.)
- **No overlapping runs.** The API, scheduler, and manual commands take one
  lock, also across processes: `docker exec drydock /drydock update` waits for
  the daemon's cycle to finish, and the other way round. The lock is a file next
  to the state file (`state.json.lock`), so it only covers processes that share
  a state file, and needs Linux, macOS, or BSD. Without file locking Drydock
  logs a warning and continues.
- **State is written atomically** with mode `0600` (it contains env vars).
- **Drydock never updates itself.** Its Compose service carries
  `drydock.enable=false`, and containers are also matched against Drydock's own
  hostname/container ID. Update it deliberately.

## Configuration

Configuration comes from four layers, each overriding the previous:

```
defaults < config file < DRYDOCK_* environment < command-line flags
```

Per-container policy comes from labels, with an optional per-container
override in the config file (which wins over labels).

### Config file

```yaml
interval: 6h              # default check interval
# schedule: "0 4 * * *"   # or a cron expression / "@every 6h"
state_file: /var/lib/drydock/state.json   # image default; hosts use
                                        # $XDG_STATE_HOME/drydock/state.json

concurrency: 2            # containers updated in parallel
stop_timeout: 30s         # graceful stop window
health_timeout: 2m        # how long to wait for the new container to be healthy
settle: 3s                # stability window when there is no healthcheck
min_age: 0                # e.g. 24h or 7d: let new images age before applying them
window: ""                # e.g. "Mon-Fri 02:00-05:00": apply updates only then
rollback: true            # automatic restore on failure
cleanup: false            # remove old images after success
keep_images: 2            # ... but keep this many previous versions
remove_volumes: false     # remove anonymous volumes of the replaced container

include_stopped: false
monitor_only: false       # detect but never apply
label_enable: false       # true = only manage containers with enable=true
label_prefix: drydock
log_level: info
log_format: text          # or json

registry:
  retries: 3
  timeout: 30s
  insecure_skip_verify: false   # only for self-signed registries
  plain_http: false             # only for local test registries
  auths:
    ghcr.io:
      username: bot
      password: ${GHCR_TOKEN}

api:
  enabled: true
  addr: ":8080"
  token: ""               # required for API changes; empty disables them
  ui:
    enabled: true
    username: admin
    password: ${DRYDOCK_UI_PASSWORD}   # empty = read-only dashboard

notifications:
  - type: slack
    url: https://hooks.slack.com/services/...
    events: [failure, rollback]
  - type: webhook
    url: https://example.com/drydock
    headers:
      Authorization: Bearer ...
    events: [update, failure]

containers:
  postgres:
    monitor_only: true    # never auto-update the database
```

### Notification types

| `type` | `url` | Notes |
|---|---|---|
| `webhook`, `json` | any HTTP endpoint | The full report as JSON, with optional `headers` |
| `slack` | incoming-webhook URL | Text cut to Slack's 3000 characters, failures first |
| `discord` | `https://discord.com/api/webhooks/<id>/<token>` | Text cut to 2000 characters; never mentions anyone |
| `ntfy` | topic URL, e.g. `https://ntfy.sh/my-topic` | Failures get high priority; use `headers` for an access token |
| `email` | `smtps://host:465` or `smtp://host:587` | Needs `from` and `to`; `username` and `password` are optional |

```yaml
notifications:
  - type: ntfy
    url: https://ntfy.sh/my-drydock-topic
    events: [failure, rollback]
  - type: email
    url: smtps://smtp.example.com:465
    username: drydock@example.com
    password: ${SMTP_PASSWORD}
    from: Drydock <drydock@example.com>
    to: [ops@example.com]
```

Email uses TLS from the start with `smtps://`, and STARTTLS with `smtp://`
when the server offers it. Certificates are always verified, and a password
is never sent without TLS; without a password, a local relay may accept
plain SMTP. Email credentials go in `username` and `password`; an `smtp://` URL with
credentials is refused. A topic on the public ntfy.sh server can be
read by anyone who guesses its name, so pick an unguessable one or use access
tokens.

### Discord notifications

Notifications are configured in a config file, not through `DRYDOCK_*`
variables. With the Compose deployment:

1. In Discord, open **Server Settings → Integrations → Webhooks → New Webhook**,
   choose the channel, and **Copy Webhook URL**.
2. Add the URL to `.env`. Anyone with it can post to the channel, and `.env`
   is the file kept private (`chmod 600`):

   ```bash
   echo 'DISCORD_WEBHOOK_URL=https://discord.com/api/webhooks/...' >> .env
   ```

3. Create `drydock.yaml` beside it. It holds no secret, only the variable's
   name, and must stay readable by the container (`chmod 644 drydock.yaml`):

   ```yaml
   notifications:
     - type: discord
       url: ${DISCORD_WEBHOOK_URL}
       events: [failure, rollback, update]
   ```

4. Create `docker-compose.override.yml`, which Compose merges into
   `docker-compose.yml` automatically. Compose passes only the variables it
   lists into the container, so the URL is named here too:

   ```yaml
   services:
     drydock:
       volumes:
         - ./drydock.yaml:/etc/drydock/config.yaml:ro
       environment:
         DISCORD_WEBHOOK_URL: ${DISCORD_WEBHOOK_URL}
   ```

5. Check and apply:

   ```bash
   docker compose run --rm drydock validate   # "configuration valid"
   docker compose up -d
   ```

To see a message right away, add `success` to `events` for a moment and run
`docker compose run --rm drydock check`. If nothing arrives,
`docker compose logs drydock | grep -i notification` shows what Discord
answered. The same steps work for the other notification types.

Notification `events` decide which runs are reported; without any, every run is:

| Event | Sent when the run |
|---|---|
| `success` | had no failure and no automatic rollback |
| `failure` | had a failure or an automatic rollback |
| `update` | updated at least one container |
| `rollback` | rolled back at least one container, automatically or on request |

See [`docs/config.example.yaml`](docs/config.example.yaml) for the full file.

String values support `${VAR}` expansion from the process environment, so
secrets can stay out of the file:

```yaml
registry:
  auths:
    docker.io:
      username: your-user
      password: ${DOCKERHUB_TOKEN}
```

Configuration is strict: unknown keys are rejected, so typos fail at startup
instead of silently doing nothing.

### Environment variables

Common settings have a `DRYDOCK_*` equivalent: `DRYDOCK_CONFIG`,
`DRYDOCK_INTERVAL`, `DRYDOCK_SCHEDULE`, `DRYDOCK_SCOPE`,
`DRYDOCK_STATE_FILE`, `DRYDOCK_CONCURRENCY`, `DRYDOCK_KEEP_IMAGES`,
`DRYDOCK_CLEANUP`, `DRYDOCK_REMOVE_VOLUMES`, `DRYDOCK_ROLLBACK`,
`DRYDOCK_DRY_RUN`, `DRYDOCK_LABEL_ENABLE`, `DRYDOCK_LABEL_PREFIX`,
`DRYDOCK_MONITOR_ONLY`, `DRYDOCK_INCLUDE_STOPPED`, `DRYDOCK_STOP_TIMEOUT`,
`DRYDOCK_HEALTH_TIMEOUT`, `DRYDOCK_SETTLE`, `DRYDOCK_MIN_AGE`, `DRYDOCK_WINDOW`, `DRYDOCK_LOG_LEVEL`,
`DRYDOCK_LOG_FORMAT`, `DRYDOCK_API_ENABLED`, `DRYDOCK_API_ADDR`,
`DRYDOCK_API_TOKEN`, `DRYDOCK_UI_ENABLED`, `DRYDOCK_UI_USERNAME`,
`DRYDOCK_UI_PASSWORD`, `DRYDOCK_REGISTRY_INSECURE_SKIP_VERIFY`.
`DOCKER_HOST` and `DRYDOCK_DOCKER_HOST` select the daemon.

Registry `auths`, notifications, and per-container overrides are config-file
only. Any `${VAR}` used inside the config file is expanded from the container
environment, so tokens can be passed with `-e` or Compose `environment`.

### Version tags (semver)

By default a container follows its own tag: `postgres:16.4` gets whatever is
published as `16.4`. With `drydock.semver` (or `semver` in a per-container
override) Drydock also moves it to newer version tags:

| `semver` | From `16.4.1` it may move to | From `16.4` |
|---|---|---|
| `patch` | `16.4.2`, not `16.5.0` | nowhere (`16.4` already gets patches) |
| `minor` | `16.5.0`, not `17.0.0` | `16.5`, not `17.0` |
| `major` | `17.0.0` | `17.0` |

```yaml
services:
  db:
    image: postgres:16.4.1
    labels:
      drydock.semver: patch
```

- Only tags of the same shape count: the same number of parts, the same `v`
  prefix, and the same suffix. `1.25.3-alpine` only moves to other `-alpine`
  tags, and `1.2.3` never to `1.3.0-rc1`.
- Drydock picks the newest allowed tag that has an image for the container's
  platform. Without one, it follows the current tag as usual.
- Holds, minimum age, maintenance windows, approvals, and dependencies apply
  as to any update. A rollback returns to the previous tag, and the tag it
  rolled back from is held.
- **The new tag is not written back to your Compose file.** `docker compose
  up` recreates the container with the tag in the file, which moves it back.
  Update the file too, or let Drydock manage the container alone.
- Each check lists the repository's tags, one extra registry request per
  container. Tag lists are read up to 50 pages.

### Maintenance windows

`window` (or `DRYDOCK_WINDOW`, the `drydock.window` label, or a per-container
override) limits when updates are applied. Checks still run at any time, so an
update found outside the window waits as pending and is applied as soon as the
window opens, without waiting for the next scheduled check.

```yaml
window: "Mon-Fri 02:00-05:00; Sat,Sun 00:00-08:00"
```

- Separate ranges with `;`. Days are optional (every day when omitted) and can
  be listed (`Sat,Sun`) or ranged (`Mon-Fri`, `Fri-Mon`).
- A range that ends at or before its start runs past midnight and belongs to
  the day it starts on: `Fri 22:00-02:00` ends early on Saturday.
- Times are in the server's time zone. The image runs in UTC; set `TZ`, for
  example `TZ=Europe/Berlin`, to change it. On the night clocks go back, a
  window starting in the repeated hour may open at its first or its second
  occurrence.
- **Update now** in the dashboard, `drydock update --only NAME --force`, or
  `"force": true` in the API ignore the window; `run --force` does not.
  Rollbacks and crash recovery are never restricted.

### Container labels

| Label | Default | Meaning |
|---|---|---|
| `drydock.enable` | `true` | Managed? In `label_enable` mode, `true` is required |
| `drydock.monitor-only` | config | Detect updates, never apply |
| `drydock.approve` | `false` | Record a pending update; apply only with `--force` or the dashboard's **Approve & update** |
| `drydock.no-pull` | `false` | Never contact the registry; recreate only when the tag points to a different image locally |
| `drydock.schedule` | config | Per-container cron/duration |
| `drydock.depends-on` | – | Comma-separated container names that must update first |
| `drydock.stop-timeout` | config | Seconds or duration |
| `drydock.health-timeout` | config | Seconds or duration |
| `drydock.settle` | config | Seconds or duration |
| `drydock.semver` | – | `patch`, `minor`, or `major`: move to newer version tags; see [Version tags](#version-tags-semver) |
| `drydock.window` | config | Maintenance window; see [Maintenance windows](#maintenance-windows) |
| `drydock.min-age` | config | Wait this long after a new image is first seen; seconds, duration, or days (`7d`) |
| `drydock.health-port` | – | TCP port probed on the container IP |
| `drydock.health-url` | – | HTTP path probed on `health-port` |
| `drydock.cleanup` | config | Remove old images after success |
| `drydock.rollback` | config | Auto-restore on failure |
| `drydock.priority` | `0` | Higher updates first within a dependency level |
| `drydock.scope` | `""` | Only managed by an instance with the same `scope` |

Compose's `com.docker.compose.depends_on` is honoured automatically, so
Compose stacks update `db → cache → web` without any extra labels.

### Private registries

Drydock's registry client runs inside its own container, so it cannot see the
host's `docker login`. A private image needs credentials in Drydock's config:

```yaml
registry:
  auths:
    docker.io:
      username: your-user
      # Docker Hub: use a personal access token (read-only is enough)
      password: ${DOCKERHUB_TOKEN}
    ghcr.io:
      username: your-user
      password: ghp_...          # needs read:packages
```

Docker Hub accepts any of `docker.io`, `registry-1.docker.io`,
`index.docker.io`, or `https://index.docker.io/v1/` as the key. The
`${DOCKERHUB_TOKEN}` reference is expanded when the config file is loaded, so
pass it through Compose rather than committing it:

```yaml
services:
  drydock:
    environment:
      DOCKERHUB_TOKEN: ${DOCKERHUB_TOKEN}
```

```bash
# .env (chmod 600)
DOCKERHUB_TOKEN=dckr_pat_...
```

Mount the file read-only into the container:

```yaml
volumes:
  - ./drydock.yaml:/etc/drydock/config.yaml:ro
```

Or reuse Docker's own config file when it stores credentials directly:

```yaml
volumes:
  - ${HOME}/.docker/config.json:/config/config.json:ro
environment:
  DOCKER_CONFIG: /config
```

Credential helper binaries are deliberately not executed. If `config.json`
uses `credsStore` (common on Docker Desktop or with `pass`), use
`registry.auths` instead.

The same credentials are used for the registry digest check **and** for the
pull handed to the Docker daemon, so private repositories update normally.

## CLI

```bash
drydock run                  # long-running daemon (default)
drydock update               # one update cycle
drydock check                # report only; --exit-code exits 2 if updates exist
drydock containers           # list containers and resolved policy
drydock history --limit 20   # audit trail
drydock rollback web         # restore the image web ran before its last update
drydock validate             # validate config and exit
drydock healthcheck          # probe the running daemon; used by Compose
drydock version
```

The `healthcheck` command is what the Compose file runs: it probes `/readyz`
when the API is enabled and otherwise pings the Docker daemon, exiting
non-zero when something is wrong. It needs no shell, which matters because
the image is distroless.

Useful flags: `--config`, `--interval`, `--schedule`, `--only NAME`
(repeatable), `--force`, `--dry-run`, `--json`, `--timeout`, `--api`,
`--ui-password`, `--log-level debug`.

```bash
# Only check a single service, machine-readable, and fail CI if an update exists
drydock check --only web --json --exit-code

# Apply an update awaiting approval
drydock update --only web --force
```

## Web dashboard

The dashboard is compiled into the binary and served at `/` whenever the API is
enabled. There is no Node.js build step, no CDN, and no separate container: the
distroless image remains a single static binary.

```bash
drydock run --api --api-addr :8080 --ui-password "$DRYDOCK_UI_PASSWORD"
```

or:

```yaml
api:
  enabled: true
  addr: ":8080"
  ui:
    enabled: true
    username: admin
    password: ${DRYDOCK_UI_PASSWORD}
```

What you get:

- **Dashboard** — managed/pending/updated/failed/rollback counters, the
  container table with each container's state and what its next update is
  waiting for, per-container **Update** and **Rollback** buttons, pending
  updates with their reasons, and recent activity. **Approve & update**,
  **Retry update**, and **Update now** apply an update that approval, a hold, a
  minimum age, or a maintenance window would otherwise keep back. Updates found
  by monitor-only or dry-run checks are labelled instead, since nothing can be
  applied from the dashboard in those modes.
- **Containers** — filterable list and a detail page with image IDs, repo
  digests, labels, networks, the fully resolved policy, and per-container
  history.
- **History** — filter by container name or outcome.
- **Settings** — the effective configuration with every secret redacted.
- **Live jobs** — checks, updates, and rollbacks run in the background; the
  banner polls `/jobs/{id}` and refreshes the page when the job finishes.
- **Responsive** — on phones and tablets the container table becomes labelled
  cards; filters, banners, and action buttons stack instead of overflowing.

### Authentication and safety

- With no `api.ui.password`, the dashboard is **read-only**: it displays state
  but cannot update or roll back anything.
- With a password, a login page issues a signed, HttpOnly, `SameSite=Strict`
  session cookie valid for 12 hours. Changing the password invalidates all
  sessions.
- Every mutation needs a per-session CSRF token.
- Login attempts are rate-limited per IP.
- Responses carry a strict Content-Security-Policy (`script-src 'self'`,
  `frame-ancestors 'none'`), and no inline scripts or styles are used.
- The username defaults to `admin`; override it with `api.ui.username` or
  `--ui-username`.

The JSON API uses its own `api.token`. A dashboard session can read `/v1` but
never change anything through it; see [HTTP API](#http-api).

## HTTP API

Enable with `--api` / `api.enabled: true`.

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/healthz` | Liveness |
| `GET` | `/readyz` | Docker daemon reachability |
| `GET` | `/metrics` | Prometheus text format |
| `GET` | `/v1/version` | Version/uptime |
| `GET` | `/v1/containers` | Containers and resolved policy |
| `GET` | `/v1/history?limit=50` | Update history |
| `GET` | `/v1/pending` | Updates found but not applied, with the reason |
| `POST` | `/v1/check` | Run a check (synchronous) |
| `POST` | `/v1/update` | `{"containers":["web"],"dry_run":false,"force":false}` |
| `POST` | `/v1/rollback` | `{"container":"web"}` |
| `POST` | `/v1/jobs` | `{"kind":"check\|update\|rollback","container":"web"}` → `202` |
| `GET` | `/v1/jobs` | Recent background jobs |
| `GET` | `/v1/jobs/{id}` | Job status, report, and outcome |

Authentication:

| Endpoints | Access |
|---|---|
| `/healthz`, `/readyz`, `/metrics` | Always open, so probes and Prometheus need no secret |
| `POST /v1/*` | `Authorization: Bearer <token>`. Disabled (`403`) while `api.token` is empty |
| `GET /v1/*` | The token or a signed-in dashboard session. Open only when neither `api.token` nor a dashboard password is set |

History returned by the API leaves out container snapshots, because they
contain environment variables.

The Compose healthcheck uses `drydock healthcheck`, which probes `/readyz`
when the API is enabled and otherwise pings the Docker daemon. `/healthz` is
a liveness endpoint that does not touch Docker, while `/readyz` returns `503`
when the daemon is unreachable.

### Metrics

`drydock_updates_total{result="updated|failed|rolled_back|up_to_date|pending"}`,
`drydock_scans_total{result=...}`, `drydock_rollbacks_total`,
`drydock_notifications_total{result="sent|failed"}`, `drydock_runs_total`,
`drydock_last_run_timestamp_seconds` (absent until the first run),
`drydock_last_run_duration_seconds`,
`drydock_containers_managed`, `drydock_pending_updates`,
`drydock_build_info`.

## How the registry check works

Drydock asks the registry for the manifest of the container's tag, then compares
it with the digests Docker recorded when the image was pulled:

- It first asks only for the digest (a `HEAD` request). When that is one the
  container already has, the image is unchanged and the check is done. Docker
  Hub does not count these requests toward its pull rate limit, so routine
  checks of unchanged images cost nothing there. Only a changed image, or a
  registry that does not answer `HEAD`, costs a full manifest download.
- For a multi-arch image it selects the manifest matching the container's
  `os/architecture/variant`, and accepts a match against **either** the index
  digest or the platform manifest digest. This avoids false "update available"
  results when a registry exposes both an index and platform manifests.
- Credentials come from `registry.auths`, then Docker's `config.json`
  (`auths`, including every Docker Hub alias). Credential helper binaries are
  deliberately **not** executed by the daemon. See
  [Private registries](#private-registries).
- `429` responses honour `Retry-After`, `5xx` and network errors are retried
  with exponential backoff.
- Digest-pinned references (`repo@sha256:...`) are recognised as immutable and
  skipped.

## Security

The Docker socket is root-equivalent, and Drydock needs write access to it.
What Drydock does to reduce that risk:

- The container image runs as **non-root** (`nonroot`, uid 65532).
- Registry TLS verification is **on by default**; there is no blanket
  `InsecureSkipVerify`.
- Credential helpers are not executed; secrets stay in files/IDs you control.
- The state file is `0600` and written atomically.
- Health probes are restricted to the container's own IP and path, preventing
  label-driven SSRF.
- Drydock does not update its own container: the Compose service is labelled
  `drydock.enable=false`, and self-detection compares container IDs with the
  process hostname.

The Compose file applies the rest of the usual hardening: a read-only root
filesystem, all capabilities dropped, `no-new-privileges`, and the dashboard
bound to loopback. With `docker run`, add the same:

```bash
docker run ... \
  --user 65532:65532 --group-add "$(stat -c '%g' /var/run/docker.sock)" \
  --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  ghcr.io/sasho132/drydock:latest
```

Set `DRYDOCK_API_TOKEN` if anything uses the JSON API to change things; without
it those endpoints are disabled.

For a stricter setup, point `DOCKER_HOST` at a read/write socket proxy
(e.g. [`tecnativa/docker-socket-proxy`](https://github.com/Tecnativa/docker-socket-proxy)
with `CONTAINERS=1`, `IMAGES=1`, `NETWORKS=1`, `POST=1`).

## Development

Requirements: Go 1.25+, Docker (Engine or Docker Desktop), GNU Make, and Git.

On Linux, make sure your user can reach the Docker socket, then re-login:

```bash
sudo usermod -aG docker "$USER"
```

### Build and run from source

```bash
git clone https://github.com/sasho132/drydock.git
cd drydock
go mod download
make check        # gofmt check, go vet, unit tests
make build        # ./drydock
```

Running the binary on the host talks to your Docker daemon directly and sees
**every** container. For development, restrict it to a disposable target:

```bash
# disposable test container
docker run -d --name drydock-dev alpine:3.20 sleep 3600

# report only, changes nothing
go run . check --only drydock-dev --json

# dashboard on loopback with actions enabled and a throwaway state file
DRYDOCK_STATE_FILE=./drydock-state.json \
DRYDOCK_UI_PASSWORD=dev \
go run . run --api --api-addr 127.0.0.1:8080 --only drydock-dev
# open http://127.0.0.1:8080  (admin / dev)

# exercise the real update path
go run . update --only drydock-dev

# clean up
docker rm -f drydock-dev
rm -f drydock-state.json drydock-state.json.lock
```

Or use the Make target, which monitors everything without changing anything:

```bash
make dev                       # debug logs, loopback dashboard, monitor-only
make dev ONLY=drydock-dev      # restrict to one container
```

`--only` accepts an exact container name or an ID (12 or more characters) and
can be repeated.
`--monitor-only` records pending updates instead of applying them.
`DRYDOCK_STATE_FILE` keeps development history out of your real
`~/.local/state/drydock` file; `./drydock-state.json` is git-ignored.

### Development loop

- `go run . <command>` is usually fast enough; `make build` gives you
  `./drydock` for repeated runs.
- Dashboard templates and static assets are embedded with `go:embed`.
  Restart the process after editing anything under `internal/ui/`.
- `--log-level debug` (or `DRYDOCK_LOG_LEVEL=debug`) shows registry and
  decision details.
- If port 8080 is taken, use `--api-addr 127.0.0.1:18080`.
- `make hooks` once per clone: installs a pre-push hook that runs the format
  check, vet, and all tests with the race detector (needs a C compiler).
- `make check` before committing; `make test-race` for concurrency changes.

### Test targets

```bash
make test                              # unit tests
go test -run TestRun -v ./internal/engine/
go test ./internal/registry/ -v
make test-race
make smoke                             # real Docker: updates, rollbacks, recovery
make docker                            # container image
```

`make smoke` starts a temporary private registry and containers on port 5055,
then checks a real update, an automatic and a manual rollback, holds, anonymous
volumes, recovery after Drydock is killed mid-update, and a semver tag move,
and removes everything. It is the best validation for changes to the update
path.

### Test the container and Compose file

To run the same setup as production:

```bash
cp .env.example .env
# set DOCKER_GID (Linux) and DRYDOCK_UI_PASSWORD; leave DRYDOCK_IMAGE empty
# so Compose builds your checkout
docker compose up -d --build
docker compose logs -f drydock
# dashboard: http://127.0.0.1:8080 (or via SSH tunnel)
docker compose down
```

### Project layout

```
cmd/                 CLI and dependency wiring
internal/config/     YAML + env + flags, validation
internal/policy/     label resolution, selection, dependency planning
internal/docker/     Engine API: inspect, pull, recreate, rollback, verify
internal/registry/   token auth, multi-arch manifests, retries, TLS
internal/engine/     orchestration, history, notifications
internal/scheduler/  global and per-container schedules, wake-ups
internal/semver/     version tags and semver policies
internal/window/     maintenance windows
internal/state/      atomic JSON history, snapshots, pending updates, holds
internal/api/        HTTP API, health, Prometheus exposition
internal/notify/     webhook, Slack, Discord, ntfy, and email
internal/metrics/    dependency-free Prometheus registry
internal/ui/         embedded dashboard (templates + static assets)
```

See [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) for the reasoning behind the
recreate/rollback protocol.

## Limitations and roadmap

Known limits:

- Image signatures (cosign) are not verified.
- A semver tag move is not written back to your Compose file.
- `--rm` containers cannot be recovered after Drydock is killed mid-update.
- The lock between processes needs Linux, macOS, or BSD, and covers only
  processes that share a state file.

Not implemented yet:

- Multi-host / Swarm management
- Image diff or changelog in notifications
- A ready-made Grafana dashboard
- OpenTelemetry tracing
- Windows containers
- Custom notification templates beyond the built-in sinks
- Dashboard settings editing (configuration stays file/env based by design)

## License

MIT. See [`LICENSE`](LICENSE) and [`NOTICE`](NOTICE).
