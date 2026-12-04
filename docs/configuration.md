# Configuration

The full reference for configuring Drydock. The [README](../README.md) covers
installing it and the settings most people need.

- [Config file](#config-file)
- [Environment variables](#environment-variables)
- [Container labels](#container-labels)
- [Per-container settings](#per-container-settings)
- [Private registries](#private-registries)
- [How the registry check works](#how-the-registry-check-works)

Settings come from four places, each overriding the one before:

```
defaults < config file < DRYDOCK_* environment variables < command-line options
```

Containers can override settings with labels, and a per-container entry in the
config file overrides both.

## Config file

Drydock reads `/etc/drydock/config.yaml` in the container (mount it there, as in
[Setting up a notification](../README.md#setting-up-a-notification)), or the file named by
`DRYDOCK_CONFIG` or `--config`. Unknown settings are rejected, so a typo stops
Drydock with an error instead of being ignored. Check a file with
`drydock validate`.

```yaml
interval: 6h              # how often to check
# schedule: "0 4 * * *"   # or a cron expression / "@every 6h"
state_file: /var/lib/drydock/state.json   # the image's default; outside a container
                                        # $XDG_STATE_HOME/drydock/state.json

concurrency: 2            # containers updated at once
stop_timeout: 30s         # graceful stop time
health_timeout: 2m        # time for a new container to become healthy
settle: 3s                # how long a container without a healthcheck must keep running
min_age: 0                # e.g. 24h or 7d: let new images wait before use
window: ""                # e.g. "Mon-Fri 02:00-05:00": update only then
rollback: true            # put the old container back on failure
cleanup: false            # remove old images after success
keep_images: 2            # ... but keep this many previous versions
remove_volumes: false     # remove the old container's anonymous volumes

include_stopped: false    # also update stopped containers
monitor_only: false       # report updates, never apply them
label_enable: false       # true = only containers labelled drydock.enable=true
label_prefix: drydock
log_level: info
log_format: text          # or json

registry:
  retries: 3
  timeout: 30s
  insecure_skip_verify: false   # only for registries with self-signed certificates
  plain_http: false             # only for local test registries
  auths:
    ghcr.io:
      username: bot
      password: ${GHCR_TOKEN}

api:
  enabled: true
  addr: ":8080"
  token: ""               # required for changes through the API; empty disables them
  ui:
    enabled: true
    username: admin
    password: ${DRYDOCK_UI_PASSWORD}   # empty = read-only dashboard

notifications:
  - type: slack
    url: https://hooks.slack.com/services/...
    events: [failure, rollback]

containers:               # per-container overrides
  postgres:
    monitor_only: true    # never update the database automatically
```

`${VAR}` in a value is replaced by that environment variable when the file is
read, so secrets can stay in `.env`. With Compose, list each such variable under
the service's `environment`, or the container never sees it.
[`docs/config.example.yaml`](config.example.yaml) describes every setting.

## Environment variables

These settings can also be set with variables: `DRYDOCK_CONFIG`,
`DRYDOCK_INTERVAL`, `DRYDOCK_SCHEDULE`, `DRYDOCK_SCOPE`, `DRYDOCK_STATE_FILE`,
`DRYDOCK_CONCURRENCY`, `DRYDOCK_KEEP_IMAGES`, `DRYDOCK_CLEANUP`,
`DRYDOCK_REMOVE_VOLUMES`, `DRYDOCK_ROLLBACK`, `DRYDOCK_DRY_RUN`,
`DRYDOCK_LABEL_ENABLE`, `DRYDOCK_LABEL_PREFIX`, `DRYDOCK_MONITOR_ONLY`,
`DRYDOCK_INCLUDE_STOPPED`, `DRYDOCK_STOP_TIMEOUT`, `DRYDOCK_HEALTH_TIMEOUT`,
`DRYDOCK_SETTLE`, `DRYDOCK_MIN_AGE`, `DRYDOCK_WINDOW`, `DRYDOCK_LOG_LEVEL`,
`DRYDOCK_LOG_FORMAT`, `DRYDOCK_API_ENABLED`, `DRYDOCK_API_ADDR`,
`DRYDOCK_API_TOKEN`, `DRYDOCK_UI_ENABLED`, `DRYDOCK_UI_USERNAME`,
`DRYDOCK_UI_PASSWORD`, `DRYDOCK_REGISTRY_INSECURE_SKIP_VERIFY`.
`DOCKER_HOST` or `DRYDOCK_DOCKER_HOST` selects the Docker daemon.

Registry credentials, notifications, and per-container overrides can only be
set in the config file.

## Container labels

| Label | Default | Meaning |
|---|---|---|
| `drydock.enable` | `true` | Managed? With `label_enable`, `true` is required |
| `drydock.monitor-only` | config | Report updates, never apply them |
| `drydock.approve` | `false` | Hold updates until approved ([how](../README.md#retrying-and-skipping-the-wait)) |
| `drydock.min-age` | config | Wait this long after a new image is first seen; seconds, a duration, or days (`7d`) |
| `drydock.window` | config | [Maintenance window](../README.md#maintenance-windows) |
| `drydock.semver` | – | `patch`, `minor`, or `major`: [move to newer version tags](../README.md#version-tags-semver) |
| `drydock.schedule` | config | Check schedule for this container: a duration or cron expression |
| `drydock.no-pull` | `false` | Never contact the registry; recreate only when the tag points to a different image on the host |
| `drydock.depends-on` | – | Comma-separated containers that must update first |
| `drydock.priority` | `0` | Higher updates first among containers that can update together |
| `drydock.rollback` | config | Put the old container back automatically on failure |
| `drydock.cleanup` | config | Remove old images after a successful update |
| `drydock.health-port` | – | Port that must answer before the update counts as healthy |
| `drydock.health-url` | – | HTTP path checked on `health-port` |
| `drydock.health-timeout` | config | How long the new container has to become healthy |
| `drydock.settle` | config | How long a container without a healthcheck must keep running |
| `drydock.stop-timeout` | config | Graceful stop time |
| `drydock.scope` | `""` | Managed only by a Drydock instance with the same `scope` |

Durations are written as seconds (`30`) or Go durations (`30s`, `2m`, `6h`).

## Per-container settings

Under `containers:` in the config file, a container's exact name sets its
policy without changing the container. A setting here wins over the
container's labels; settings left out keep the label or the global value.

```yaml
containers:
  beszel-agent:
    enabled: false
  postgres:
    monitor_only: true
    window: "Sun 03:00-04:00"
    min_age: 7d
```

| Setting | Same as the label |
|---|---|
| `enabled` | `drydock.enable` |
| `monitor_only` | `drydock.monitor-only` |
| `approve` | `drydock.approve` |
| `no_pull` | `drydock.no-pull` |
| `schedule` | `drydock.schedule` |
| `window` | `drydock.window`; `""` lifts a global window for this container |
| `min_age` | `drydock.min-age`; `0` turns a global minimum age off for this container |
| `semver` | `drydock.semver`; `""` turns it off |
| `rollback` | `drydock.rollback` |
| `priority` | `drydock.priority` |
| `stop_timeout` | `drydock.stop-timeout` |
| `health_timeout` | `drydock.health-timeout` |

`cleanup`, `depends-on`, `health-port`, `health-url`, `settle`, and `scope` can
only be set with labels. Drydock reads the file when it starts: run
`drydock validate`, then restart it.

## Private registries

Drydock checks registries itself, from inside its container, so it does not
see the host's `docker login`. Give it credentials in the config file:

```yaml
registry:
  auths:
    docker.io:
      username: your-user
      # Docker Hub: a personal access token; read-only is enough
      password: ${DOCKERHUB_TOKEN}
    ghcr.io:
      username: your-user
      password: ${GHCR_TOKEN}    # a token with read:packages
```

Put the tokens in `.env` and pass them through Compose, as with the webhook URL
in [Setting up a notification](../README.md#setting-up-a-notification). For Docker Hub, any
of `docker.io`, `registry-1.docker.io`, `index.docker.io`, or
`https://index.docker.io/v1/` works as the key. The same credentials are used to
check for updates and to pull, so private images update normally.

**Docker Hub limits** anonymous requests per address. Checks of unchanged
images do not count toward it, but pulls do; a free account in `registry.auths`
raises the limit a lot.

Instead, Drydock can read Docker's own `config.json`, if it stores credentials
directly:

```yaml
volumes:
  - ${HOME}/.docker/config.json:/config/config.json:ro
environment:
  DOCKER_CONFIG: /config
```

Credential helper programs are never run, so if `config.json` uses
`credsStore` (common with Docker Desktop or `pass`), use `registry.auths`.

## How the registry check works

Drydock compares the digest the registry reports for the container's tag with
the digests Docker recorded when the image was pulled.

- It first asks only for the digest (a `HEAD` request). When that is one the
  container already has, the image is unchanged and the check is done. Docker
  Hub does not count these requests toward its rate limit. Only a changed
  image, or a registry that does not answer `HEAD`, costs a full download of
  the manifest.
- For a multi-platform image, it finds the image for the container's
  operating system, architecture, and variant, and accepts a match on either
  digest. That avoids false "update available" results.
- Credentials come from `registry.auths`, then Docker's `config.json`.
- A `429 Too Many Requests` answer is retried after the time the registry asks
  for; server and network errors are retried with growing pauses.
- Images pinned to a digest (`repo@sha256:...`) can never change and are
  skipped.
