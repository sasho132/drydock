# Settings reference

Every setting in one place. For what to set in a given situation, the
[guides](../README.md#what-do-you-want-to-do) are easier to start from.

- [Where settings come from](#where-settings-come-from)
- [General settings](#general-settings)
- [Dashboard and API](#dashboard-and-api)
- [Registries](#registries)
- [Notifications](#notifications)
- [Container labels](#container-labels)
- [Per-container settings](#per-container-settings)
- [Writing values](#writing-values)

## Where settings come from

From lowest to highest priority:

1. Built-in defaults.
2. The config file: `/etc/drydock/config.yaml` inside the container, or the
   file named by `DRYDOCK_CONFIG` or `--config`. Mounting it is shown in
   [Notifications → How it is set up](notifications.md#how-it-is-set-up).
3. Environment variables, such as those in `.env` with the Compose setup.
4. Command-line options, such as `drydock check --only web`.

For a single container, its labels override all of these, and its entry under
`containers:` in the config file overrides its labels.

Unknown settings in the config file are refused, so a typo can't go unnoticed.
Check a file with `drydock validate`. A complete, commented example is in
[`config.example.yaml`](config.example.yaml).

## General settings

| Config file | Environment variable | Default | Meaning |
|---|---|---|---|
| `interval` | `DRYDOCK_INTERVAL` | `6h` | How often to check every container |
| `schedule` | `DRYDOCK_SCHEDULE` | – | Check at fixed times instead, as a cron expression (`"0 4 * * *"`) or `"@every 6h"` |
| `window` | `DRYDOCK_WINDOW` | any time | Install updates only in these [times](controlling-updates.md#update-only-at-certain-times) |
| `min_age` | `DRYDOCK_MIN_AGE` | `0` | [Wait](controlling-updates.md#wait-before-installing-new-releases) this long after a new image is first seen |
| `monitor_only` | `DRYDOCK_MONITOR_ONLY` | `false` | Report updates, never install them |
| `label_enable` | `DRYDOCK_LABEL_ENABLE` | `false` | Only manage containers labelled `drydock.enable: "true"` |
| `include_stopped` | `DRYDOCK_INCLUDE_STOPPED` | `false` | Also update stopped containers |
| `scope` | `DRYDOCK_SCOPE` | – | Only manage containers with this [`drydock.scope`](controlling-updates.md#run-more-than-one-drydock) |
| `rollback` | `DRYDOCK_ROLLBACK` | `true` | Put the old container back when an update fails |
| `cleanup` | `DRYDOCK_CLEANUP` | `false` | Remove old images after a successful update |
| `keep_images` | `DRYDOCK_KEEP_IMAGES` | `2` | With `cleanup`: previous versions to keep for rollbacks |
| `remove_volumes` | `DRYDOCK_REMOVE_VOLUMES` | `false` | Remove the old container's anonymous volumes after an update |
| `concurrency` | `DRYDOCK_CONCURRENCY` | `2` | Containers updated at the same time |
| `stop_timeout` | `DRYDOCK_STOP_TIMEOUT` | `30s` | Time a container gets to stop gracefully |
| `health_timeout` | `DRYDOCK_HEALTH_TIMEOUT` | `2m` | Time a new container gets to become healthy |
| `settle` | `DRYDOCK_SETTLE` | `3s` | Without a healthcheck: how long a new container must keep running |
| `dry_run` | `DRYDOCK_DRY_RUN` | `false` | Find updates, change nothing |
| `label_prefix` | `DRYDOCK_LABEL_PREFIX` | `drydock` | Prefix of the labels Drydock reads |
| `state_file` | `DRYDOCK_STATE_FILE` | `/var/lib/drydock/state.json` in the image | Where history and holds are kept |
| `docker_host` | `DRYDOCK_DOCKER_HOST`, `DOCKER_HOST` | the local socket | Which Docker daemon to manage |
| `log_level` | `DRYDOCK_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error` |
| `log_format` | `DRYDOCK_LOG_FORMAT` | `text` | `text` or `json` |

The time zone for `window` and logs comes from `TZ`, such as
`TZ=Europe/Berlin`.

## Dashboard and API

| Config file | Environment variable | Default | Meaning |
|---|---|---|---|
| `api.enabled` | `DRYDOCK_API_ENABLED` | `false` (`true` in the Compose file) | Serve the dashboard and the API |
| `api.addr` | `DRYDOCK_API_ADDR` | `:8080` | Address inside the container |
| `api.token` | `DRYDOCK_API_TOKEN` | – | Token for changes through the [API](api.md); without it they are off |
| `api.ui.enabled` | `DRYDOCK_UI_ENABLED` | `true` | Serve the dashboard |
| `api.ui.username` | `DRYDOCK_UI_USERNAME` | `admin` | Dashboard user |
| `api.ui.password` | `DRYDOCK_UI_PASSWORD` | – | Dashboard password; without it the dashboard is read-only |
| `api.ui.last_change_for` | `DRYDOCK_UI_LAST_CHANGE_FOR` | – (forever) | Hide a container's **Last change** once it is this old, such as `7d`; the history keeps it |

In the Compose setup, `DRYDOCK_BIND` (default `127.0.0.1`) and `DRYDOCK_PORT`
(default `8080`) in `.env` choose where the dashboard can be reached from
outside the container.

## Registries

Only in the config file, except where a variable is given.

```yaml
registry:
  retries: 3                     # retries of failed requests
  timeout: 30s                   # per request
  insecure_skip_verify: false    # DRYDOCK_REGISTRY_INSECURE_SKIP_VERIFY
  plain_http: false              # only for local test registries
  auths:
    docker.io:
      username: your-user
      password: ${DOCKERHUB_TOKEN}
```

Under `auths`, the key is the registry's address. For Docker Hub, `docker.io`,
`registry-1.docker.io`, `index.docker.io`, and `https://index.docker.io/v1/`
all work. Each entry takes `username` and `password`, or `token` for an
identity token. [Registries](registries.md) has examples.

## Notifications

Only in the config file. Each entry in `notifications:` takes:

| Setting | For | Meaning |
|---|---|---|
| `type` | all | `discord`, `slack`, `ntfy`, `email`, `webhook`, or `json` (same as `webhook`) |
| `url` | all | Where to send; for email `smtps://host:465` or `smtp://host:587` |
| `events` | all | Which checks send a message: `update`, `failure`, `rollback`, `success`; all when left out |
| `headers` | web services | Extra HTTP headers, such as `Authorization` |
| `from`, `to` | email | Sender and a list of recipients |
| `username`, `password` | email | Mail account; never sent without encryption |

[Notifications](notifications.md) has a full example for each service.

## Container labels

| Label | Default | Meaning |
|---|---|---|
| `drydock.enable` | `true` | `false`: Drydock leaves the container alone. With `label_enable`, `true` is required |
| `drydock.monitor-only` | `monitor_only` | Report updates, never install them |
| `drydock.approve` | `false` | Updates wait for your approval |
| `drydock.min-age` | `min_age` | Wait this long after a new image is first seen |
| `drydock.window` | `window` | Times when updates may be installed |
| `drydock.semver` | – | `patch`, `minor`, or `major`: [follow new version tags](controlling-updates.md#follow-new-versions) |
| `drydock.schedule` | `interval` | How often to check this container: a time (`1h`) or cron expression |
| `drydock.no-pull` | `false` | Never contact the registry; follow the tag as it is on the server |
| `drydock.depends-on` | – | Comma-separated containers that must be updated first |
| `drydock.priority` | `0` | Higher numbers update first |
| `drydock.rollback` | `rollback` | Put the old container back when the update fails |
| `drydock.cleanup` | `cleanup` | Remove old images after an update |
| `drydock.health-port` | – | Port that must answer before the update counts as healthy |
| `drydock.health-url` | – | Web page on that port that must load |
| `drydock.health-timeout` | `health_timeout` | Time to become healthy |
| `drydock.settle` | `settle` | Without a healthcheck: how long the container must keep running |
| `drydock.stop-timeout` | `stop_timeout` | Time to stop gracefully |
| `drydock.scope` | – | Which Drydock instance manages this container |

A default naming a setting means the label falls back to that general setting.
Label values are text, so quote them in Compose files: `drydock.approve: "true"`.

## Per-container settings

Under `containers:` in the config file, a container's exact name sets its
behaviour without changing the container. These win over its labels; settings
left out keep the label or the general value.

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
| `window` | `drydock.window`; `""` lifts a general window for this container |
| `min_age` | `drydock.min-age`; `0` turns a general minimum age off |
| `semver` | `drydock.semver`; `""` turns it off |
| `rollback` | `drydock.rollback` |
| `priority` | `drydock.priority` |
| `stop_timeout` | `drydock.stop-timeout` |
| `health_timeout` | `drydock.health-timeout` |

`cleanup`, `depends-on`, `health-port`, `health-url`, `settle`, and `scope` can
only be set with labels.

## Writing values

- **Times:** `30s`, `5m`, `6h`, or `7d`. In labels, a plain number means
  seconds.
- **Cron expressions:** five fields, minute hour day month weekday, such as
  `"0 4 * * *"` for 04:00 every day; a sixth field in front adds seconds.
  `"@every 2h"` also works.
- **Windows:** see [Update only at certain times](controlling-updates.md#update-only-at-certain-times).
- **Secrets:** `${NAME}` in the config file is replaced by the environment
  variable `NAME` when Drydock starts. With Compose, the variable must be
  listed under `environment`, or Drydock never sees it.
