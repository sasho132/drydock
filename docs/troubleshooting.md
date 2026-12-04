# Troubleshooting

Start with the logs, and a check of the container in question. Both change
nothing:

```bash
docker compose logs --tail 100 drydock
docker compose run --rm drydock check --only <container>
docker exec drydock /drydock version
```

Find your problem below. The commands are run in the `drydock` folder on the
server.

- [Drydock won't start](#drydock-wont-start)
- [The dashboard](#the-dashboard)
- [A container is not updated](#a-container-is-not-updated)
- [Registry errors](#registry-errors)
- [Updates fail and roll back](#updates-fail-and-roll-back)
- [Notifications](#notifications)
- [Updating Drydock itself](#updating-drydock-itself)

## Drydock won't start

**`permission denied ... docker.sock`.** Drydock is not in the group that owns
the Docker socket. Set the right number in `.env` and restart:

```bash
sed -i "s|^DOCKER_GID=.*|DOCKER_GID=$(stat -c '%g' /var/run/docker.sock)|" .env
docker compose up -d
```

With rootless Docker, mount `${XDG_RUNTIME_DIR}/docker.sock` instead of
`/var/run/docker.sock` in the override file, and use that socket's group.

**`configuration error` or `invalid: ...`.** A setting is misspelled or has a
wrong value. The message names it. Check after each change with:

```bash
docker compose run --rm drydock validate
```

**`address already in use`.** Another program uses port 8080. Pick another
port in `.env`, such as `DRYDOCK_PORT=8081`, and run `docker compose up -d`.

**`required variable DRYDOCK_UI_PASSWORD is missing a value`** (quick-start
Compose file). Create `.env` with a password; see the
[quick start](../README.md#quick-start).

## The dashboard

**It doesn't open from another computer.** It listens on `127.0.0.1` only. Use
an SSH tunnel, or set `DRYDOCK_BIND=0.0.0.0`; see
[Opening the dashboard](install.md#opening-the-dashboard).

**It says "read-only".** `DRYDOCK_UI_PASSWORD` is empty in `.env`.

**The page is old after an update** (for example a column that should be gone
is still there). The server still runs the old version, or the browser shows a
cached page. Check `docker exec drydock /drydock version`, then reload the page
with Ctrl+Shift+R.

## A container is not updated

Look at its **Update** status on the dashboard; [Using Drydock](using.md#what-the-statuses-mean)
explains each one. The most common reasons:

| Status | Why | Fix |
|---|---|---|
| Not managed | `drydock.enable: "false"`, or `DRYDOCK_LABEL_ENABLE=true` without opting it in, or its labels have an invalid value | Check its labels with `docker compose run --rm drydock containers` |
| On hold | That image failed before, or you rolled back from it | Wait for a newer image, or **Retry update** |
| Too new / Waiting for its window | A minimum age or update window applies | Wait, or **Update now** |
| Needs approval / Monitor only | Set on purpose | **Approve & update**, or update it yourself |
| None pending, but you know there is a new image | The next check hasn't run yet | Click **Check**, or wait for the next scheduled check |

**Stopped containers** are not updated unless `DRYDOCK_INCLUDE_STOPPED=true`.
**Images pinned to a digest** (`image@sha256:...`) can never change.

## Registry errors

**`Docker Hub refused anonymous access to ...`** or **`registry ... refused
anonymous access`.** Without a login, a registry gives this answer for private
or misspelled images, and Docker Hub also gives it when your server's address
made too many requests. Check the image name; if it is right,
[log in to Docker Hub](registries.md#log-in-to-docker-hub).

**`limiting requests from this address (429 Too Many Requests)`.** The
registry's rate limit. For Docker Hub, [log in](registries.md#log-in-to-docker-hub).

**`registry docker.io denied access to ... (no credentials found; the repository
may not exist or may be private)`.** This is how Drydock before v0.4.8 worded
the refusal above. Update Drydock first; see
[Updating Drydock itself](#updating-drydock-itself).

**`x509: certificate signed by unknown authority`.** The registry uses a
self-signed certificate; see
[Another private registry](registries.md#another-private-registry).

## Updates fail and roll back

The history entry or notification says why, for example:

| Message | Means |
|---|---|
| `container reported unhealthy` | The new image's own healthcheck failed |
| `timed out after 2m0s waiting for ...` | It did not become healthy in time; give it [more time](controlling-updates.md#give-a-slow-container-more-time-to-start) |
| `container exited during startup with code 1` | The new container stopped right away; see its logs |
| `container restarted N time(s) during startup` | It crashed and restarted |
| `image changed during update` | A newer image was pushed during the update; the next check takes it |

The image that failed is put on hold, so it is not tried again. To see why a
new container failed, keep it next time with
[`drydock.rollback: "false"`](controlling-updates.md#keep-a-failed-update-or-remove-old-images),
or start the image by hand.

## Notifications

No message arrives:

```bash
docker compose run --rm drydock validate
docker compose logs drydock | grep -i notification
```

- **Every setting is valid, but nothing in the logs:** the check had no event
  you chose; see [Choosing which messages you get](notifications.md#choosing-which-messages-you-get).
- **`endpoint returned 401` or `404`:** the web address or token is wrong.
- **The secret is empty:** the variable is in `.env` but not listed under
  `environment` in `docker-compose.override.yml`.

## Updating Drydock itself

**`manifest unknown` on `docker compose pull`.** The version in
`DRYDOCK_IMAGE` doesn't exist; see the
[package page](https://github.com/sasho132/drydock/pkgs/container/drydock).

**`unauthorized` pulling from `ghcr.io`.** The image package is private, as a
fork's new package is. Make it public on GitHub, or `docker login ghcr.io` on
the server.

**It still runs the old version.** `DRYDOCK_IMAGE` is empty (Compose then
builds from local files instead of pulling) or names an old version. Set it to
`ghcr.io/sasho132/drydock:latest`, then `docker compose pull` and
`docker compose up -d`.

**`drydock` shows `unhealthy`.** It cannot reach Docker. See why with
`docker inspect -f '{{json .State.Health}}' drydock`.
