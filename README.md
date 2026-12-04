<div align="center">

<img src="docs/logo.svg" width="88" height="88" alt="">

# Drydock

**Refit your containers. Safely.**

Drydock keeps your Docker containers up to date. It pulls new images,
recreates each container with its exact settings, checks that the new one is
healthy, and **puts the old one back when it is not.**

<img src="docs/dashboard.png" alt="Drydock dashboard showing containers, pending updates with their reasons, and recent activity" width="940">

</div>

---

## What it does

- **Checks your containers for new images** every six hours, or on your own
  schedule.
- **Updates them safely.** The old container is kept until the new one is
  healthy. If the new one fails, the old one comes back and the bad image is
  not tried again.
- **Lets you decide** which containers update, when, and how far: approvals,
  night-time windows, waiting a few days before new releases, and following
  version tags such as `16.4.1` → `16.4.2`.
- **Tells you what happened** in a web dashboard and through Discord, Slack,
  ntfy, email, or a webhook.

## Quick start

Save this as `docker-compose.yml` in an empty folder:

```yaml
services:
  drydock:
    image: ghcr.io/sasho132/drydock:latest
    container_name: drydock
    restart: unless-stopped
    stop_grace_period: 2m        # time to finish an update when stopped
    group_add:
      - "0"                      # on Linux: stat -c '%g' /var/run/docker.sock
    labels:
      drydock.enable: "false"    # Drydock never updates itself
    environment:
      DRYDOCK_INTERVAL: 6h
      DRYDOCK_API_ENABLED: "true"
      DRYDOCK_UI_PASSWORD: ${DRYDOCK_UI_PASSWORD:?set DRYDOCK_UI_PASSWORD in .env}
    ports:
      - "127.0.0.1:8080:8080"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - drydock-data:/var/lib/drydock

volumes:
  drydock-data:
```

On Linux, replace `"0"` with the number printed by
`stat -c '%g' /var/run/docker.sock`. Then create a password and start:

```bash
echo "DRYDOCK_UI_PASSWORD=$(openssl rand -base64 24)" > .env
chmod 600 .env
cat .env                                  # your dashboard password

docker compose run --rm drydock check     # what would update (changes nothing)
docker compose up -d
```

Open <http://localhost:8080> and sign in as `admin`. That's all: every six
hours Drydock checks every running container and updates the ones that have a
new image.

## What do you want to do?

| I want to… | Read |
|---|---|
| Install Drydock on a server | [Installing](docs/install.md) |
| Open the dashboard from another computer | [Installing → Opening the dashboard](docs/install.md#opening-the-dashboard) |
| Update Drydock itself | [Installing → Updating Drydock](docs/install.md#updating-drydock) |
| See what will be updated, or update one container now | [Using Drydock](docs/using.md) |
| Undo an update | [Using Drydock → Rolling back](docs/using.md#rolling-back) |
| Understand the statuses on the dashboard | [Using Drydock → Statuses](docs/using.md#what-the-statuses-mean) |
| Stop Drydock from touching a container | [Choosing what updates → Skip a container](docs/controlling-updates.md#skip-a-container) |
| Only get told about updates, not install them | [Choosing what updates → Watch only](docs/controlling-updates.md#watch-a-container-without-updating-it) |
| Approve each update myself | [Choosing what updates → Approve updates](docs/controlling-updates.md#approve-updates-yourself) |
| Update only at night | [Choosing what updates → Update only at certain times](docs/controlling-updates.md#update-only-at-certain-times) |
| Move to new versions, like `16.4.1` → `16.4.2` | [Choosing what updates → Follow new versions](docs/controlling-updates.md#follow-new-versions) |
| Get notified on Discord, Slack, ntfy, or by email | [Notifications](docs/notifications.md) |
| Update private images, or fix Docker Hub limits | [Registries](docs/registries.md) |
| Fix an error | [Troubleshooting](docs/troubleshooting.md) |
| Look up a setting | [Settings reference](docs/configuration.md) |
| Use the API or Prometheus | [API and metrics](docs/api.md) |
| Know exactly how an update works | [How it works](docs/how-it-works.md) |
| Build or change Drydock | [Development](docs/development.md) |

## License

MIT. See [`LICENSE`](LICENSE) and [`NOTICE`](NOTICE).
