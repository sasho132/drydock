# Using Drydock

Everyday tasks, in the dashboard and on the command line.

- [The dashboard](#the-dashboard)
- [What the statuses mean](#what-the-statuses-mean)
- [See what will be updated](#see-what-will-be-updated)
- [Update now](#update-now)
- [Rolling back](#rolling-back)
- [Retry an image that failed](#retry-an-image-that-failed)
- [History](#history)
- [All commands](#all-commands)

## The dashboard

Open it as described in [Installing](install.md#opening-the-dashboard) and sign
in as `admin`.

| Page | Shows |
|---|---|
| **Dashboard** | Counters at the top, every container with its state and update status, the updates that are waiting and why, and recent changes |
| **Containers** | A searchable list; click a name for that container's image, labels, networks, the settings Drydock uses for it, and its history |
| **History** | Every update, failure, and rollback, filtered by container or result |
| **Settings** | The configuration in effect, with secrets hidden |

The buttons at the top run for every container: **Check** looks for updates
without installing them, and **Update all** installs every update that is
allowed now. Each container also has its own buttons; see
[Update now](#update-now).

Checks and updates run in the background. A banner shows the progress, and the
page refreshes when they are done.

## What the statuses mean

**State** shows whether the container runs, and its health when it has a
healthcheck: a green dot is fine, red is unhealthy, amber is still starting,
grey is stopped.

**Update** says what Drydock will do next for that container:

| Update | Meaning | What you can do |
|---|---|---|
| None pending | The last check found nothing new | Nothing to do |
| Update available | A new image was found and will be installed at the next update | **Update** to install it now |
| Too new | Waiting for the image to reach its [minimum age](controlling-updates.md#wait-before-installing-new-releases) | Wait, or **Update now** |
| Waiting for its window | Outside the container's [update times](controlling-updates.md#update-only-at-certain-times) | Wait, or **Update now** |
| Needs approval | The container is set to [need your approval](controlling-updates.md#approve-updates-yourself) | **Approve & update** |
| On hold | This image failed before, or you rolled back from it | Wait for a newer image, or **Retry update** |
| Waiting for a dependency | A container this one depends on failed to update | Fix that one first, or **Update** this one alone |
| Monitor only | Drydock only reports updates for this container | Update it yourself |
| Dry run | Drydock runs in dry-run mode and changes nothing | – |
| Not managed | Drydock leaves this container alone | – |

`→ caddy:2.8.5` after a status means the update moves the container to that
[new version tag](controlling-updates.md#follow-new-versions). Small grey text
under it lists the container's special settings, such as its update window.

**Last change** is the most recent result: Updated, Failed, or Rolled back. It
stays until a newer result replaces it. To tidy it up:

- Click **×** next to a result to clear it, or **Clear all** in the column
  header to clear every one. This needs the dashboard password.
- Or hide results after a while, for example a week:

  ```yaml
  api:
    ui:
      last_change_for: 7d
  ```

  Or put `DRYDOCK_UI_LAST_CHANGE_FOR=7d` in `.env`. Restart Drydock to apply
  either one (`docker compose up -d`).

Both only tidy the dashboard: the **History** page and **Rollback** keep
working, and the next update, failure or rollback shows again.

## See what will be updated

In the dashboard, click **Check**. On the server:

```bash
docker compose run --rm drydock check
```

This lists every container with what was found, and changes nothing. For
example:

```
2026-12-04 09:00:12: 3 checked, 0 updated, 0 failed, 0 rolled back, 2 up to date, 1 pending (1.4s)
  caddy                        pending          (update available (to 2.8.5, check only))
  grafana                      up_to_date
  postgres                     up_to_date
```

To check one container only:

```bash
docker compose run --rm drydock check --only caddy
```

## Update now

To install an update without waiting for the next scheduled check, click the
container's button in the dashboard, or run:

```bash
docker compose run --rm drydock update --only caddy
```

`--only` takes the container's exact name, and can be repeated. Without it,
every container is updated.

Some updates wait on purpose (see [the statuses](#what-the-statuses-mean)).
To install one anyway, use **Approve & update**, **Update now**, or **Retry
update** in the dashboard, or add `--force`:

```bash
docker compose run --rm drydock update --only caddy --force
```

## Rolling back

To go back to the image a container ran before its last update, click
**Rollback** in the dashboard, or run:

```bash
docker compose run --rm drydock rollback caddy
```

Drydock puts back that exact image, checks that it is healthy, and puts the
image it rolled back from [on hold](#retry-an-image-that-failed), so the next
check does not install it again. Rollbacks are never delayed by update windows,
and they send a notification.

**Rollback** only appears for containers that Drydock has updated before.

## Retry an image that failed

When an update fails and Drydock rolls back, that image is put **on hold** for
the container: it is not tried again, even when the failure had a passing
cause such as a database that was briefly down. The same happens to an image
you rolled back from yourself.

The hold ends by itself when a newer image is published. To try the held image
again now, click **Retry update**, or run:

```bash
docker compose run --rm drydock update --only caddy --force
```

## History

The **History** page lists every change. On the server:

```bash
docker compose run --rm drydock history --limit 20
```

Checks that found nothing are not recorded; a check that keeps failing the
same way is recorded once a day.

## All commands

On the server, run each one as `docker compose run --rm drydock <command>`:

| Command | Does |
|---|---|
| `check` | Looks for updates and reports them; changes nothing |
| `update` | Installs the updates that are allowed now |
| `rollback NAME` | Goes back to the image NAME ran before its last update |
| `history` | Lists recent changes |
| `containers` | Lists containers and the settings Drydock uses for each |
| `validate` | Checks the configuration and reports errors |
| `version` | Shows Drydock's version |
| `run` | Runs Drydock in the background; this is what the container does |
| `healthcheck` | Used by the container's healthcheck |

Options:

| Option | Does |
|---|---|
| `--only NAME` | With `check` and `update`: only this container (its exact name, or an ID of 12 or more characters); repeatable |
| `--force` | With `update`: also install updates that wait for approval, a minimum age, or a window, and retry held images |
| `--dry-run` | With `update`: show what it would do without doing it |
| `--json` | Print the result as JSON |
| `--exit-code` | With `check`: exit with code 2 when an update is available |
| `--timeout 10m` | Give up after this long |
| `--limit 20` | With `history`: how many entries |

For example, to fail a CI job when an image has an update:

```bash
drydock check --only web --json --exit-code
```
