# Choosing what updates, and when

By default Drydock checks every running container every six hours, and
installs every new image it finds. Each section below changes that for one
situation, with an example you can copy.

- [Two ways to set things](#two-ways-to-set-things)
- [Skip a container](#skip-a-container)
- [Only update the containers you choose](#only-update-the-containers-you-choose)
- [Watch a container without updating it](#watch-a-container-without-updating-it)
- [Approve updates yourself](#approve-updates-yourself)
- [Update only at certain times](#update-only-at-certain-times)
- [Wait before installing new releases](#wait-before-installing-new-releases)
- [Follow new versions](#follow-new-versions)
- [Update containers in order](#update-containers-in-order)
- [Check some containers more or less often](#check-some-containers-more-or-less-often)
- [Give a slow container more time to start](#give-a-slow-container-more-time-to-start)
- [Use images built on the server](#use-images-built-on-the-server)
- [Keep a failed update, or remove old images](#keep-a-failed-update-or-remove-old-images)
- [Run more than one Drydock](#run-more-than-one-drydock)

## Two ways to set things

Most settings can be made for one container in either of two ways.

**A label on the container.** Add it where the container is defined, such as
its own Compose file, then recreate the container with `docker compose up -d`
in that folder. Labels can't be added to a running container.

```yaml
services:
  postgres:
    image: postgres:16.4
    labels:
      drydock.monitor-only: "true"
```

**An entry in Drydock's config file**, without touching the container. Put the
container's exact name under `containers:` in `drydock.yaml`:

```yaml
containers:
  postgres:
    monitor_only: true
```

The config file is mounted into Drydock as described in
[Notifications → Step 1](notifications.md#step-1-a-config-file-for-drydock).
Drydock reads it when it starts, so after a change run:

```bash
docker compose run --rm drydock validate   # "configuration valid"
docker compose restart drydock
```

An entry in the config file wins over the container's labels. A few settings
only exist as labels; the [settings reference](configuration.md#per-container-settings)
lists which.

Some settings can also apply to every container at once, through `.env` or the
config file. Each section says so.

## Skip a container

Drydock then never checks or changes it. It shows as **Not managed** in the
dashboard, and its earlier results leave the dashboard's counts, **Last
change**, and **Pending updates**. The **History** page keeps them.

```yaml
labels:
  drydock.enable: "false"
```

Or in `drydock.yaml`:

```yaml
containers:
  beszel-agent:
    enabled: false
```

## Only update the containers you choose

The opposite approach: Drydock leaves every container alone unless you opt it
in. Set this in `.env` and run `docker compose up -d`:

```bash
DRYDOCK_LABEL_ENABLE=true
```

Then label each container that Drydock should manage:

```yaml
labels:
  drydock.enable: "true"
```

## Watch a container without updating it

Drydock finds new images and shows them as **Monitor only** in the dashboard
and in notifications, but never installs them. This suits databases you want
to upgrade by hand.

```yaml
labels:
  drydock.monitor-only: "true"
```

Or in `drydock.yaml`:

```yaml
containers:
  postgres:
    monitor_only: true
```

For every container, set `DRYDOCK_MONITOR_ONLY=true` in `.env`.

## Approve updates yourself

New images wait as **Needs approval** until you click **Approve & update** in
the dashboard, or run `drydock update --only NAME --force`.

```yaml
labels:
  drydock.approve: "true"
```

Or in `drydock.yaml`:

```yaml
containers:
  immich-server:
    approve: true
```

## Update only at certain times

Updates found outside the window wait as **Waiting for its window**, and are
installed as soon as the window opens. Checks still run at any time.

For one container:

```yaml
labels:
  drydock.window: "Mon-Fri 02:00-05:00"
```

For every container, in `.env`:

```bash
DRYDOCK_WINDOW="Mon-Fri 02:00-05:00; Sat,Sun 00:00-08:00"
TZ=Europe/Berlin
```

How to write a window:

| Window | Means |
|---|---|
| `02:00-05:00` | Every day from 2 to 5 in the morning |
| `Mon-Fri 02:00-05:00` | Weekdays only |
| `Sat,Sun 00:00-08:00` | Weekends only |
| `Fri 22:00-02:00` | Friday 22:00 until Saturday 02:00 |
| `Mon-Fri 02:00-05:00; Sat,Sun 00:00-08:00` | Both; separate ranges with `;` |

Times follow the server's time zone, set with `TZ` (Drydock's image uses UTC
otherwise). On the night clocks go back, a window that starts in the repeated
hour can open an hour late. To give one container no window while every other
container has one, set `window: ""` for it in `drydock.yaml`.

**Update now** in the dashboard ignores the window. Rollbacks are never
delayed by it.

## Wait before installing new releases

A new image is only installed once Drydock has known it for a while, counted
from the first check that found it. A release that is withdrawn or fixed in
that time is never installed. Until then it shows as **Too new**.

For one container:

```yaml
labels:
  drydock.min-age: 3d
```

For every container, in `.env`:

```bash
DRYDOCK_MIN_AGE=24h
```

Write the time as `30m`, `24h`, or `7d`. A tag that changes more often than
this is never installed automatically. **Update now** in the dashboard skips
the wait.

## Follow new versions

Normally a container follows its own tag: `postgres:16.4` gets whatever is
published as `16.4`. With `drydock.semver`, Drydock also moves it to newer
version tags:

```yaml
services:
  db:
    image: postgres:16.4.1
    labels:
      drydock.semver: patch
```

| `drydock.semver` | From `16.4.1` it can move to | From `16.4` it can move to |
|---|---|---|
| `patch` | `16.4.2`, never `16.5.0` | nowhere (`16.4` already gets patches) |
| `minor` | `16.5.0`, never `17.0.0` | `16.5`, never `17.0` |
| `major` | `17.0.0` | `17.0` |

- Only tags of the same form count. `1.25.3-alpine` only moves to other
  `-alpine` tags, `1.2.3` never moves to `1.3.0-rc1`, and `16.4` never to
  `16.4.1`.
- The container's tag must be a version. With `latest`, Drydock treats the
  setting as invalid and leaves the container alone.
- **Your Compose file keeps the old tag.** Running `docker compose up -d` for
  that project later puts the old version back, so change the file too.

## Update containers in order

A container is updated after the containers it depends on. Compose's
`depends_on` already counts, so a stack with `web` depending on `db` updates
`db` first. For containers that aren't in one Compose project:

```yaml
labels:
  drydock.depends-on: "db,cache"
```

If an update of `db` fails, `web` waits too, until `db` has a working update.
Containers that don't depend on each other are updated two at a time
(`DRYDOCK_CONCURRENCY`); `drydock.priority: "10"` puts a container earlier in
that order.

## Check some containers more or less often

Every container is checked every six hours. To change that for all containers,
in `.env`:

```bash
DRYDOCK_INTERVAL=12h
# or a fixed time instead, as a cron expression:
DRYDOCK_SCHEDULE="0 4 * * *"
```

For one container:

```yaml
labels:
  drydock.schedule: "@every 1h"      # or "30m", or "0 4 * * *"
```

## Give a slow container more time to start

After an update, the new container has two minutes to become healthy before
Drydock rolls back. Drydock waits for the image's own healthcheck if it has
one; otherwise the container must keep running for 3 seconds.

```yaml
labels:
  drydock.health-timeout: 10m      # more time to become healthy
  drydock.settle: 30s              # without a healthcheck: must run this long
```

For an image without a healthcheck, Drydock can check that a port answers, or
that a web page loads:

```yaml
labels:
  drydock.health-port: "8080"
  drydock.health-url: /health      # optional; the page must answer 2xx or 3xx
```

## Use images built on the server

For images you build yourself, such as with `docker build -t myapp:latest .`,
Drydock can skip the registry and recreate the container whenever the tag
points to a newly built image:

```yaml
labels:
  drydock.no-pull: "true"
```

## Keep a failed update, or remove old images

When a new container fails, Drydock normally puts the old one back. To keep the
new, failed container instead, for example to debug it:

```yaml
labels:
  drydock.rollback: "false"
```

Old images are kept, so you can roll back. To remove them after a successful
update, keeping the two previous versions:

```yaml
labels:
  drydock.cleanup: "true"
```

For every container: `DRYDOCK_CLEANUP=true`, and `DRYDOCK_KEEP_IMAGES` for how
many versions to keep.

## Run more than one Drydock

Two Drydocks on one server, with different settings, can split the containers
between them with a scope. Give one instance `DRYDOCK_SCOPE=nightly`, and label
its containers:

```yaml
labels:
  drydock.scope: nightly
```

An instance only manages containers whose `drydock.scope` matches its own
scope. Containers without the label belong to an instance without a scope.
