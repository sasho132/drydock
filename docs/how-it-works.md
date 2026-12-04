# How it works

What Drydock does during an update, and what keeps your services running when
something goes wrong. For the design reasoning behind it, see
[ARCHITECTURE.md](ARCHITECTURE.md).

## An update, step by step

```
┌──────────┐   pull    ┌───────────┐  verify  ┌────────────┐
│  check   │ ────────▶ │ recreate  │ ───────▶ │  healthy?  │
└──────────┘           └───────────┘          └─────┬──────┘
                            ▲                       │ no
                            │      ┌───────────┐    │
                            └──────│ rollback  │ ◀──┘
                                   └───────────┘
```

On every check, Drydock asks each image's registry whether the container's tag
points to a new image ([how](registries.md#how-the-check-works)). For each one
that does, and that is allowed to update now:

1. **Pull** the new image. The old image is kept.
2. **Save a snapshot** of the container: its settings, networks, and exact
   image.
3. **Stop** it gracefully, with its own stop signal and timeout.
4. **Move the old container aside** under another name. It is kept, not
   deleted.
5. **Create** the new container with the same name and settings, but the new
   image. Settings that only repeated the old image's defaults are dropped, so
   the new image's defaults apply; settings you chose are kept.
6. **Start and check it**, using the first of these that applies:
   - the image's own healthcheck must report `healthy`;
   - otherwise the port in `drydock.health-port` must answer (and the page in
     `drydock.health-url` must load);
   - otherwise the container must keep running, without restarts, for the
     settle time (3 seconds).
7. **If it is healthy:** remove the old container and record the update. Old
   images are only removed with `cleanup` on, and the last versions are always
   kept for rollbacks.
8. **If it is not:** remove the new container, give the old one back its name,
   start it, record a rollback, and put the image on hold.

## What keeps your services running

- **Nothing is deleted until the new container is proven healthy.**
- **A failing image is not tried again.** It is held until a different image
  is published or you [retry it](using.md#retry-an-image-that-failed).
- **Rollbacks use the exact old image**, not its tag, so a newly pushed tag
  can't pass for the version you went back to. The original tag is remembered
  in the `io.drydock.image-ref` label, so later updates still follow it.
- **Interrupted updates are undone.** Stopping Drydock or losing the
  connection in the middle of an update puts the old container back. If Drydock
  is killed, it finishes or undoes the update the next time it starts. The
  Compose file gives it 2 minutes to wind down (`stop_grace_period`).
- **Data stays.** Anonymous volumes are attached to the new container, and to
  the old one again on rollback.
- **One update at a time per container.** The schedule, the dashboard, the
  API, and commands share one lock, even across processes: a manual
  `docker exec drydock /drydock update` waits for a running check to finish.
- **Dependencies first.** A container is updated after those it depends on.
  If one of them fails, the containers depending on it wait.
- **History is safe.** It is written to disk in one step, and only Drydock can
  read it, because it holds container settings, including environment
  variables.
- **Drydock never updates itself.** Its container is skipped by its
  `drydock.enable: "false"` label and by recognising its own ID.

Two exceptions: containers started with `--rm` are deleted by Docker, with
their anonymous volumes, as soon as they stop, so Drydock cannot keep or
recover them. And the lock between processes needs Linux, macOS, or BSD.

## Security

Access to the Docker socket is equal to root access on the server, and Drydock
needs it. To keep the risk small:

- The image runs as a **non-root** user. The Compose file adds a read-only
  filesystem, drops all extra privileges, and keeps the dashboard on
  `127.0.0.1`.
- Registry certificates are checked, unless you turn that off with
  `insecure_skip_verify` for a registry with a self-signed certificate.
- Credential helper programs are never run; secrets stay in files you control.
- Health checks only reach the container's own address, so a label can't make
  Drydock request other addresses.
- Changes through the API are off until you set `DRYDOCK_API_TOKEN`.

For stricter setups, point `DOCKER_HOST` at a socket proxy that only allows
what Drydock uses, such as
[`tecnativa/docker-socket-proxy`](https://github.com/Tecnativa/docker-socket-proxy)
with `CONTAINERS=1`, `IMAGES=1`, `NETWORKS=1`, `POST=1`.

The same hardening without Compose:

```bash
docker run ... \
  --user 65532:65532 --group-add "$(stat -c '%g' /var/run/docker.sock)" \
  --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  --stop-timeout 120 \
  ghcr.io/sasho132/drydock:latest
```

## Limitations

- Image signatures (cosign) are not checked.
- A move to a new version tag is not written back to your Compose file.
- Containers started with `--rm` can't be recovered after Drydock is killed
  mid-update.
- One Docker host per Drydock; no Swarm.
- No Windows containers.
- Settings are changed in files, not in the dashboard, by design.
