<div align="center">

<img src="docs/logo.svg" width="88" height="88" alt="">

# Drydock

**Refit your containers. Safely.**

Drydock keeps your Docker containers up to date. It pulls new images,
recreates each container with its exact configuration, checks that the new one
is healthy, and **puts the old one back when it is not.**

<img src="docs/dashboard.png" alt="Drydock dashboard showing containers, pending updates with their reasons, and recent activity" width="940">

<sub>The built-in dashboard: live status, per-container actions, and a history of every change.</sub>

</div>

---

## Contents

1. [How it works](#how-it-works)
2. [Quick start](#quick-start)
3. [Install on a server](#install-on-a-server)
4. [Using Drydock](#using-drydock): dashboard, commands, rollbacks
5. [Controlling which updates apply](#controlling-which-updates-apply)
6. [Notifications](#notifications)
7. [Configuration](#configuration)
8. [HTTP API and metrics](#http-api-and-metrics)
9. [Security](#security)
10. [Troubleshooting](#troubleshooting)
11. [Development](#development)
12. [Limitations and roadmap](#limitations-and-roadmap)

## How it works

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

On a schedule (every six hours by default), Drydock asks each image's registry
whether the container's tag points to a new image. For each one that does:

1. **Pull** the new image. The old image is kept.
2. **Snapshot** the container: its configuration, networks, and exact image.
3. **Stop** it gracefully, with its own stop signal and timeout.
4. **Move the old container aside** under another name. It is kept, not deleted.
5. **Create** a new container with the same name and configuration but the new
   image. Settings that only repeated the old image's defaults are dropped, so
   the new image's defaults apply; your own settings are kept.
6. **Start and verify** it, in this order of preference:
   - the image's Docker healthcheck must report `healthy` (the wait is
     extended if it is too short for the first check to run);
   - otherwise the port in `drydock.health-port` must answer (over HTTP if
     `drydock.health-url` is set);
   - otherwise the container must keep running, without restarts, for the
     settle time.
7. **If it is healthy:** remove the old container and record the change. Old
   images are removed only if `cleanup` is on, and `keep_images` versions are
   always kept for rollbacks.
8. **If it is not:** remove the new container, put the old one back under its
   name, start it, and record a rollback.

### What keeps it safe

- **Nothing is deleted until the replacement is proven healthy.**
- **A bad image is not tried again.** After a rollback, automatic or manual,
  that image is put on hold for the container until a different one is
  published. See [Retrying and skipping the wait](#retrying-and-skipping-the-wait).
- **Rollbacks use image IDs, not tags**, so a newly pushed tag cannot pass for
  the version you went back to. The original tag is kept in the label
  `io.drydock.image-ref`, so later updates still follow it.
- **Interruptions are safe.** Stopping Drydock, hitting `--timeout`, or
  disconnecting from the API in the middle of an update puts the previous
  container back. If Drydock is killed, the next `drydock run` finishes or
  undoes the update. Give it time to wind down: the Compose file sets
  `stop_grace_period: 2m`. An update does not start when the state file cannot
  be written.
- **Volumes stay with the container.** Anonymous volumes are re-attached by
  name, also on rollback, so data is not left behind.
- **No two runs overlap.** The schedule, the dashboard, the API, and commands
  share one lock, also across processes: `docker exec drydock /drydock update`
  waits for a running cycle to finish.
- **History is saved safely.** The state file is written in one step and is
  readable only by Drydock (mode `0600`), because it contains container
  settings, including environment variables.
- **Drydock never updates itself.** Its own container is skipped by the
  `drydock.enable: "false"` label and by recognising its own container ID.
  Update Drydock yourself; see [Updating Drydock](#updating-drydock).

`--rm` containers are the exception to the last two recovery promises: Docker
deletes them, and their anonymous volumes, as soon as they stop.

## Quick start

Drydock is published for `linux/amd64` and `linux/arm64` at
`ghcr.io/sasho132/drydock`. Save this as `docker-compose.yml` in an empty
folder:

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

See what Drydock would do, without changing anything, then start it:

```bash
docker compose run --rm drydock check
docker compose up -d
```

That is all: every six hours Drydock checks every running container, updates
the ones whose tag moved, and rolls back anything that fails to start. Open
<http://localhost:8080> and sign in as `admin` with the password from `.env`.

- **No dashboard?** Leave out `DRYDOCK_API_ENABLED`, `DRYDOCK_UI_PASSWORD`,
  `ports`, and the `.env` file.
- **From another machine?** Change `127.0.0.1` to `0.0.0.0`. If the port can be
  reached from the internet, put a TLS reverse proxy in front instead.
- **Private images?** Drydock needs registry credentials; see
  [Private registries](#private-registries).
- **Which version?** `latest` is the newest release. To decide when Drydock
  itself changes, use a version tag such as `ghcr.io/sasho132/drydock:v0.4.4`;
  the [package page](https://github.com/sasho132/drydock/pkgs/container/drydock)
  lists them all.

For a long-running server, use the full Compose file instead: it adds a
read-only filesystem, dropped capabilities, a healthcheck, log rotation, and
settings in `.env`.

### Without Docker

With Go 1.25 or newer, install the program and run it as a user who can reach
the Docker socket:

```bash
go install github.com/sasho132/drydock@latest
drydock check
```

State is kept in `$XDG_STATE_HOME/drydock/state.json`.

## Install on a server

The repository's Compose file is built for servers: it runs as a non-root user
with a read-only filesystem and no extra capabilities, keeps state on a named
volume, rotates logs, has a healthcheck, and keeps the dashboard on `127.0.0.1`.

### Installing

You need Docker Engine with the Compose plugin, and only two files from this
repository: the Compose file and the `.env` template.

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
docker compose run --rm drydock check     # optional: what would change
docker compose up -d
docker compose logs -f drydock
```

Put your own changes in a `docker-compose.override.yml` beside the Compose
file, not in the file itself. Compose reads it automatically, and updating
Drydock replaces `docker-compose.yml`.
[Setting up a notification](#setting-up-a-notification) shows an example.

### Opening the dashboard

The dashboard listens on `127.0.0.1:8080`. From your own computer, reach it
through an SSH tunnel and open <http://localhost:8080>:

```bash
ssh -L 8080:127.0.0.1:8080 user@server
```

Sign in as `admin` with `DRYDOCK_UI_PASSWORD`. Without a password the dashboard
is read-only. For access from your network, set `DRYDOCK_BIND=0.0.0.0` in `.env`
and open the firewall; if it can be reached from the internet, use a TLS
reverse proxy.

### Updating Drydock

Drydock never updates its own container, so update it yourself:

```bash
cd drydock
# Newest Compose file; your .env and docker-compose.override.yml are kept
curl -fsSLO https://raw.githubusercontent.com/sasho132/drydock/main/docker-compose.yml
docker compose pull
docker compose up -d
```

If `DRYDOCK_IMAGE` names a version, change it to the new one first. Look at the
[`.env` template](https://github.com/sasho132/drydock/blob/main/.env.example)
now and then for new settings.

### Backing up

History and rollback snapshots live in the `drydock-data` volume and survive
updates. To copy them to a file:

```bash
docker run --rm -v drydock-data:/data -v "$PWD":/backup busybox \
  tar czf /backup/drydock-state.tgz -C /data .
```

### Building from source instead

Clone the repository (`git clone https://github.com/sasho132/drydock.git`), leave
`DRYDOCK_IMAGE` empty in `.env`, and run `docker compose up -d --build` in the
clone. To update, `git pull` and run the same command again.

### Health of the Drydock container

The Compose file gives Drydock a Docker healthcheck that runs
`/drydock healthcheck`: it asks the dashboard's server whether Docker is
reachable, or asks Docker directly when the dashboard is off.

```bash
docker compose ps                                   # STATUS shows healthy
docker inspect -f '{{json .State.Health}}' drydock  # last result
```

Docker does not restart an unhealthy container; `restart: unless-stopped` still
restarts Drydock if it exits.

## Using Drydock

### The dashboard

The dashboard is part of the program and served whenever the API is enabled
(`DRYDOCK_API_ENABLED=true`). It shows:

- **Dashboard:** counters for managed, pending, updated, failed, and rolled-back
  containers; every container with its state and what its next update is
  waiting for; pending updates with the reason each one waits; and recent
  activity. Each container has **Update** and **Rollback** buttons.
- **Containers:** a searchable list, and a page per container with its image,
  digests, labels, networks, the policy Drydock worked out for it, and its own
  history.
- **History:** every change, filtered by container or result.
- **Settings:** the configuration in effect, with every secret hidden.

Checks, updates, and rollbacks started from the dashboard run in the
background; a banner follows the job and refreshes the page when it is done.
On phones, tables turn into cards.

Signing in:

- Without `DRYDOCK_UI_PASSWORD` the dashboard is **read-only**.
- With one, the username is `admin` (change it with `DRYDOCK_UI_USERNAME`). A
  sign-in lasts 12 hours, and changing the password signs everyone out.
- Every action is protected against cross-site requests, sign-in attempts are
  rate-limited, and the pages run no outside or inline scripts.

### Commands

The same program runs as the background service and as one-off commands. With
Compose, run a command as `docker compose run --rm drydock <command>`.

```bash
drydock run                  # background service (the default)
drydock update               # one update cycle
drydock check                # report updates without applying them
drydock containers           # list containers and their policy
drydock history --limit 20   # recent changes
drydock rollback web         # put back the image web ran before its last update
drydock validate             # check the configuration
drydock healthcheck          # used by the Compose healthcheck
drydock version
```

Useful options: `--only NAME` (a container's exact name or an ID of 12 or more
characters; repeatable), `--force`, `--dry-run`, `--json`, `--timeout`,
`--config`, `--interval`, `--schedule`, and `--log-level debug`.

```bash
# Check one container and fail a CI job if an update exists (exit code 2)
drydock check --only web --json --exit-code
```

### Rolling back

`drydock rollback NAME`, or **Rollback** in the dashboard, puts back the exact
image a container ran before its last successful update, and holds the image
it rolled back from, so the next check does not reapply it. Rollbacks are never
limited by maintenance windows, and send a notification.

## Controlling which updates apply

By default every running container follows its tag and is updated as soon as a
check finds a new image. These settings change that. Most are labels on the
container (`drydock.<name>`), and many can also be set for all containers in
the [configuration](#configuration).

| To… | Use |
|---|---|
| Leave a container alone | `drydock.enable: "false"`, or `enabled: false` for it [in the config file](#without-changing-the-container); or set `label_enable` and opt containers in with `true` |
| Report updates but never apply them | `drydock.monitor-only: "true"` |
| Approve each update yourself | `drydock.approve: "true"` |
| Let new images wait before use | `drydock.min-age: 24h`, or `min_age` for all ([details](#minimum-image-age)) |
| Update only at certain times | `drydock.window: "Mon-Fri 02:00-05:00"`, or `window` for all ([details](#maintenance-windows)) |
| Follow newer version tags | `drydock.semver: patch` ([details](#version-tags-semver)) |
| Check one container more or less often | `drydock.schedule: "@every 1h"` or a cron expression |
| Use only images that are already on the host | `drydock.no-pull: "true"` |

### Without changing the container

Labels can only be added by recreating a container. To change how Drydock
treats a container without touching it, name it under `containers:` in
`drydock.yaml`, the config file you mount as in
[Setting up a notification](#setting-up-a-notification):

```yaml
containers:
  beszel-agent:           # the container's exact name
    enabled: false        # Drydock leaves it alone
  postgres:
    monitor_only: true    # report updates, never apply them
```

Keep anything else the file already has, such as `notifications:`. Drydock
reads the file when it starts, so check it and restart:

```bash
docker compose run --rm drydock validate
docker compose restart drydock
```

A setting here wins over the container's labels. The settings this accepts are
listed in [docs/configuration.md](docs/configuration.md#per-container-settings).

### Retrying and skipping the wait

Updates that wait are listed as pending, with the reason, in the dashboard and
in `drydock check`. You can apply one anyway:

- **Approve & update**, **Retry update**, or **Update now** in the dashboard,
- `drydock update --only NAME --force`,
- or `"force": true` in the [API](docs/api.md).

That applies an update that needs approval, retries an image on hold, and skips
the minimum age and the maintenance window. A service started with
`drydock run --force` approves updates automatically, but still respects holds,
minimum ages, and windows.

**Held images.** An image is held after it was rolled back, automatically or by
you, including when the failure had a passing cause, such as a database that
was briefly down. It stays held until a different image is published or you
retry it.

### Minimum image age

With `min_age: 24h` (or `7d`, `DRYDOCK_MIN_AGE`, or the `drydock.min-age` label),
an update waits until Drydock has known the new image that long, counted from
the first check that found it. A release that is withdrawn or fixed within that
time is never applied. A tag that changes more often than `min_age` is never
applied automatically.

### Maintenance windows

`window` (or `DRYDOCK_WINDOW`, the `drydock.window` label, or a per-container
override) limits when updates are applied. Checks still run at any time; an
update found outside the window waits and is applied as soon as the window
opens, without waiting for the next scheduled check.

```yaml
window: "Mon-Fri 02:00-05:00; Sat,Sun 00:00-08:00"
```

- Separate ranges with `;`. Days are optional (every day when left out) and can
  be listed (`Sat,Sun`) or ranged (`Mon-Fri`, `Fri-Mon`).
- A range that ends at or before its start runs past midnight and belongs to
  the day it starts on: `Fri 22:00-02:00` ends early on Saturday.
- Times are in the server's time zone. The image runs in UTC; set `TZ`, for
  example `TZ=Europe/Berlin`, to change it. On the night clocks go back, a
  window starting in the repeated hour may open an hour late.

### Version tags (semver)

By default a container follows its own tag: `postgres:16.4` gets whatever is
published as `16.4`. With `drydock.semver` (or `semver` in a per-container
override), Drydock also moves it to newer version tags:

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
  prefix, and the same suffix. `1.25.3-alpine` moves only to other `-alpine`
  tags, and `1.2.3` never to `1.3.0-rc1`.
- Drydock picks the newest allowed tag that has an image for the container's
  platform. Without one, it follows the current tag as usual.
- All the other settings in this section still apply. A rollback returns to the
  previous tag and holds the one it left.
- **The new tag is not written back to your Compose file.** `docker compose up`
  recreates the container with the tag in the file, which moves it back.
  Change the file too, or let Drydock alone manage the container.
- Each check reads the repository's list of tags: one extra registry request
  per container, up to 50 pages of tags.

### Dependencies

Containers are updated after the containers they depend on: those in
`drydock.depends-on` (comma-separated names) and in Compose's `depends_on`, so
a Compose stack updates `db → cache → web` without extra labels. A dependency cycle is reported as an error.

- Dependents keep running meanwhile and are not restarted because of it.
- **When a dependency's update fails,** its dependents wait: in that run, and
  while the failed image is on hold. You can still update one on its own with
  `--only` or the dashboard. A registry that cannot be reached blocks nothing.
- Containers without a dependency between them are updated in parallel, up to
  `concurrency` at once; `drydock.priority` (higher first) orders them.

Every label, with its default, is listed in
[docs/configuration.md](docs/configuration.md#container-labels).

## Notifications

Drydock can report each check to one or more services.

### Notification types

| `type` | `url` | Notes |
|---|---|---|
| `webhook`, `json` | any HTTP endpoint | The full report as JSON, with optional `headers` |
| `slack` | incoming-webhook URL | Text cut to Slack's 3000 characters, failures first |
| `discord` | `https://discord.com/api/webhooks/<id>/<token>` | Text cut to 2000 characters; never mentions anyone |
| `ntfy` | topic URL, e.g. `https://ntfy.sh/my-topic` | Failures get high priority; use `headers` for an access token |
| `email` | `smtps://host:465` or `smtp://host:587` | Needs `from` and `to`; `username` and `password` are optional |

`events` chooses which checks are reported; without it, every check is, even
when nothing changed:

| Event | Sent when the check |
|---|---|
| `success` | had no failure and no automatic rollback |
| `failure` | had a failure or an automatic rollback |
| `update` | updated at least one container |
| `rollback` | rolled back at least one container, automatically or on request |

### Setting up a notification

Notifications are set in a config file, not with `DRYDOCK_*` variables. This
example adds Discord to the [server install](#install-on-a-server); other types
work the same way.

1. In Discord, open **Server Settings → Integrations → Webhooks → New Webhook**,
   choose the channel, and **Copy Webhook URL**.
2. Add the URL to `.env`. Anyone with it can post to the channel, and `.env` is
   the file kept private (`chmod 600`):

   ```bash
   echo 'DISCORD_WEBHOOK_URL=https://discord.com/api/webhooks/...' >> .env
   ```

3. Create `drydock.yaml` beside it. It holds no secret, only the variable's
   name, and the container must be able to read it (`chmod 644 drydock.yaml`):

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
`docker compose logs drydock | grep -i notification` shows what the service
answered.

### Email and ntfy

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

- **Email** uses TLS from the start with `smtps://`, and STARTTLS with `smtp://`
  when the server offers it. Certificates are always checked, and a password
  is never sent without TLS; without a password, a local relay may accept plain
  SMTP. Credentials go in `username` and `password`; an `smtp://` URL that
  contains them is refused.
- **ntfy:** anyone who guesses a topic name on the public ntfy.sh server can
  read it, so pick one nobody will guess, or use access tokens.

## Configuration

Settings come from four places, each overriding the one before:

```
defaults < config file < DRYDOCK_* environment variables < command-line options
```

Most settings have a `DRYDOCK_*` variable, which is what the Compose file's
`.env` uses. Registry credentials, notifications, and per-container overrides
can only be set in a config file, mounted at `/etc/drydock/config.yaml` as in
[Setting up a notification](#setting-up-a-notification). Unknown settings are
rejected, so check a file with `drydock validate`.

**[docs/configuration.md](docs/configuration.md)** has the full reference: every
setting in the config file, every variable, every label, and how the registry
check works.

### Private registries

Drydock checks registries from inside its container, so it does not see the
host's `docker login`. Give it credentials in the config file, with the tokens
in `.env` and passed through Compose like the webhook URL in
[Setting up a notification](#setting-up-a-notification):

```yaml
registry:
  auths:
    docker.io:
      username: your-user
      password: ${DOCKERHUB_TOKEN}   # a Docker Hub access token; read-only is enough
    ghcr.io:
      username: your-user
      password: ${GHCR_TOKEN}        # a token with read:packages
```

Docker Hub also limits anonymous requests per address, and an account raises
that limit a lot. More options, such as reusing Docker's own `config.json`, are
in [docs/configuration.md](docs/configuration.md#private-registries).

## HTTP API and metrics

With the dashboard enabled, Drydock also serves a JSON API (`/v1/...`) for
scripts, health endpoints (`/healthz`, `/readyz`), and Prometheus metrics
(`/metrics`). Changes through the API need `DRYDOCK_API_TOKEN`; without it they
are disabled. Endpoints, access rules, and metrics are in
**[docs/api.md](docs/api.md)**.

## Security

Access to the Docker socket is equivalent to root on the host, and Drydock
needs it. To limit the risk:

- The image runs as a **non-root** user (`nonroot`, uid 65532). The Compose file
  adds a read-only filesystem, drops all capabilities, sets
  `no-new-privileges`, and keeps the dashboard on `127.0.0.1`.
- Registry TLS certificates are **checked**. `insecure_skip_verify` turns that
  off for all registries, and is meant only for a private registry with a
  self-signed certificate.
- Credential helper programs are never run; secrets stay in files you control.
- Health checks only reach the container's own address, so a label cannot make
  Drydock request other addresses.
- Set `DRYDOCK_API_TOKEN` only if something needs to make changes through the
  API; without it, those endpoints are disabled.

For a stricter setup, point `DOCKER_HOST` at a socket proxy that allows only
what Drydock uses, such as
[`tecnativa/docker-socket-proxy`](https://github.com/Tecnativa/docker-socket-proxy)
with `CONTAINERS=1`, `IMAGES=1`, `NETWORKS=1`, `POST=1`.

The same hardening with `docker run`, plus the time to finish an update when
Drydock is stopped:

```bash
docker run ... \
  --user 65532:65532 --group-add "$(stat -c '%g' /var/run/docker.sock)" \
  --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  --stop-timeout 120 \
  ghcr.io/sasho132/drydock:latest
```

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `permission denied ... docker.sock` | `DOCKER_GID` in `.env` is not the socket's group: `stat -c '%g' /var/run/docker.sock` |
| Dashboard says "read-only" | `DRYDOCK_UI_PASSWORD` is empty |
| Dashboard unreachable from another machine | It listens on `127.0.0.1`. Use an SSH tunnel, or set `DRYDOCK_BIND=0.0.0.0` and open the firewall |
| `address already in use` | Another program uses the port; change `DRYDOCK_PORT` in `.env` |
| `manifest unknown` on `docker compose pull` | The tag in `DRYDOCK_IMAGE` does not exist; check the [package page](https://github.com/sasho132/drydock/pkgs/container/drydock) |
| `unauthorized` pulling from `ghcr.io` | The package is private, as a fork's new package is. Make it public, or `docker login ghcr.io` on the server |
| `refused anonymous access` | Without credentials, a registry refuses private and missing repositories, and Docker Hub also refuses an address that made too many anonymous requests. Check the image name; otherwise add [credentials](#private-registries) |
| `limiting requests from this address (429 Too Many Requests)` | The registry's rate limit; Docker Hub's is much higher with an account in `registry.auths` |
| `drydock` is `unhealthy` | `docker inspect -f '{{json .State.Health}}' drydock` shows why. Usually Docker cannot be reached, or `DRYDOCK_API_ADDR` does not match the port in use |
| Healthcheck says `connection refused` | Drydock is still starting, or `DRYDOCK_API_ADDR` names a port nothing listens on; see `docker compose logs drydock` |
| No notification arrives | `docker compose run --rm drydock validate`, then `docker compose logs drydock \| grep -i notification` |
| Rootless Docker | Mount `${XDG_RUNTIME_DIR}/docker.sock` instead of `/var/run/docker.sock`, and set `DOCKER_GID` to its group |
| The `drydock` row shows `rejected credentials` | A build from before self-detection tried to update itself; update Drydock |
| `go mod download` times out in `docker build` | Builds bypass a VPN or Tailscale exit node; build with `make docker DOCKER_NETWORK=host` |

## Development

You need Go 1.25 or newer, Docker, GNU Make, and Git. On Linux, add yourself to
the `docker` group and log in again, so you can use Docker without `sudo`:

```bash
sudo usermod -aG docker "$USER"
```

### Building and running

```bash
git clone https://github.com/sasho132/drydock.git
cd drydock
make hooks        # once: run checks and tests before every push (needs a C compiler)
make check        # format check, go vet, unit tests
make build        # ./drydock
```

Running Drydock on your computer works on your real Docker containers, so point
it at a throwaway one while developing:

```bash
docker run -d --name drydock-dev alpine:3.20 sleep 3600

# report only, changes nothing
go run . check --only drydock-dev --json

# dashboard on 127.0.0.1:8080 (admin / dev) with a throwaway state file
DRYDOCK_STATE_FILE=./drydock-state.json \
DRYDOCK_UI_PASSWORD=dev \
go run . run --api --api-addr 127.0.0.1:8080 --only drydock-dev

# a real update
go run . update --only drydock-dev

# clean up
docker rm -f drydock-dev
rm -f drydock-state.json drydock-state.json.lock
```

`make dev` (or `make dev ONLY=drydock-dev`) starts the same dashboard with debug
logs and only reports updates, without applying any. The dashboard's files are
built into the program, so restart it after changing anything in
`internal/ui/`. `--log-level debug` shows each decision, and
`--api-addr 127.0.0.1:18080` moves the dashboard if port 8080 is taken.

### Tests

```bash
make test         # unit tests
make test-race    # with the race detector
make smoke        # end to end against your real Docker
```

`make smoke` starts a throwaway registry and containers on port 5055, then
checks a real update, an automatic and a manual rollback, held images,
anonymous volumes, recovery after Drydock is killed mid-update, and a semver tag
move, and removes everything. Run it after changing anything in the update
path.

To test the Compose setup with your own build, copy `.env.example` to `.env`,
leave `DRYDOCK_IMAGE` empty, and run `docker compose up -d --build`.

### Publishing a release

Log in to the GitHub Container Registry once, with a token that can write
packages:

```bash
gh auth refresh -s write:packages
gh auth token | docker login ghcr.io -u <your-user> --password-stdin
```

Then tag the commit, push the tag, and run `make release`. It builds the image
for `linux/amd64` and `linux/arm64` with the version, commit, and date built
in, and pushes `ghcr.io/sasho132/drydock:<tag>` and `:latest`. If the commit has
several tags, it uses the highest. It refuses to run while your branch is
behind GitHub, so pull before you tag.

```bash
git tag v1.2.3 && git push origin v1.2.3
make release
```

Options: `IMAGE=ghcr.io/<you>/drydock` publishes elsewhere,
`PLATFORMS=linux/arm64` builds fewer platforms, `LATEST=false` leaves `latest`
alone, and `PUSH=false` only builds. If `docker buildx` says multi-platform
builds are not supported, run `docker buildx create --use` once.

The image's labels link the package to the repository. A new package on GitHub
is private: make it public in its package settings, or `docker login ghcr.io`
on every server that pulls it.

### Project layout

```
cmd/                 commands and wiring
internal/config/     configuration from file, environment, and options
internal/policy/     labels, which containers to manage, dependency order
internal/docker/     Docker API: inspect, pull, recreate, rollback, verify
internal/registry/   registry checks: login, multi-platform images, retries
internal/engine/     update cycles, history, notifications, recovery
internal/scheduler/  when to check each container
internal/semver/     version tags and semver policies
internal/window/     maintenance windows
internal/state/      history, snapshots, pending updates, holds, the lock
internal/api/        HTTP API, health, Prometheus metrics
internal/notify/     webhook, Slack, Discord, ntfy, and email
internal/metrics/    Prometheus counters
internal/ui/         the dashboard
```

[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) explains the reasoning behind
the update and rollback steps.

## Limitations and roadmap

Known limits:

- Image signatures (cosign) are not checked.
- A semver tag move is not written back to your Compose file.
- `--rm` containers cannot be recovered after Drydock is killed mid-update.
- The lock between processes needs Linux, macOS, or BSD, and covers only
  processes that share a state file.

Not available yet:

- Several hosts or Docker Swarm
- Image changelogs in notifications
- A ready-made Grafana dashboard
- OpenTelemetry tracing
- Windows containers
- Custom notification templates
- Changing settings from the dashboard (configuration stays in files by design)

## License

MIT. See [`LICENSE`](LICENSE) and [`NOTICE`](NOTICE).
