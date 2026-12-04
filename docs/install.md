# Installing

This page sets Drydock up on a server that runs Docker, opens its dashboard,
and keeps Drydock itself up to date. To try Drydock on your own computer
first, the [quick start](../README.md#quick-start) is enough.

- [Install on a server](#install-on-a-server)
- [Opening the dashboard](#opening-the-dashboard)
- [Updating Drydock](#updating-drydock)
- [Backing up and restoring](#backing-up-and-restoring)
- [Building from source](#building-from-source)
- [Running without Docker](#running-without-docker)
- [Removing Drydock](#removing-drydock)

## Install on a server

You need Docker Engine with the Compose plugin. Drydock needs two files from
this repository: the Compose file, which runs it with extra hardening (a
read-only filesystem, no extra privileges, log rotation, and a healthcheck),
and a template for your settings.

**1. Download the two files** into a new folder:

```bash
mkdir drydock && cd drydock
curl -fsSLO https://raw.githubusercontent.com/sasho132/drydock/main/docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/sasho132/drydock/main/.env.example -o .env
```

**2. Fill in `.env`.** These two commands set the published image and the
group that owns the Docker socket, which Drydock needs to reach Docker:

```bash
sed -i "s|^# DRYDOCK_IMAGE=.*|DRYDOCK_IMAGE=ghcr.io/sasho132/drydock:latest|" .env
sed -i "s|^DOCKER_GID=.*|DOCKER_GID=$(stat -c '%g' /var/run/docker.sock)|" .env
```

Then set a dashboard password, and make the file readable only by you:

```bash
sed -i "s|^DRYDOCK_UI_PASSWORD=.*|DRYDOCK_UI_PASSWORD=$(openssl rand -base64 24)|" .env
grep DRYDOCK_UI_PASSWORD .env        # note the password
chmod 600 .env
```

The other settings in `.env` are explained in the file itself. The defaults
are fine to start with.

**3. See what Drydock would update.** This changes nothing:

```bash
docker compose pull
docker compose run --rm drydock check
```

**4. Start it:**

```bash
docker compose up -d
docker compose logs -f drydock        # Ctrl+C to stop watching
```

`docker compose ps` shows Drydock as `healthy` after a few seconds.

**Your own changes** belong in a file named `docker-compose.override.yml` next
to the Compose file, never in `docker-compose.yml` itself: Compose merges the
override in automatically, and updating Drydock replaces
`docker-compose.yml`. The [notifications guide](notifications.md) shows one.

## Opening the dashboard

The dashboard listens on `127.0.0.1:8080`, so only the server itself can reach
it. Pick one way to open it from your computer.

**SSH tunnel** (nothing to set up on the server):

```bash
ssh -L 8080:127.0.0.1:8080 you@your-server
```

Leave that running and open <http://localhost:8080>. Sign in as `admin` with
`DRYDOCK_UI_PASSWORD` from `.env`.

**From your home network:** set this in `.env`, then run
`docker compose up -d`:

```bash
DRYDOCK_BIND=0.0.0.0
```

Open `http://<server-address>:8080`, and allow port 8080 in the server's
firewall if it has one.

**From the internet:** keep `DRYDOCK_BIND=127.0.0.1` and put a reverse proxy
with HTTPS in front. With [Caddy](https://caddyserver.com) on the same server,
this `Caddyfile` is all it takes:

```
drydock.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Behind HTTPS, the dashboard's sign-in cookie is marked secure automatically.

**Without a password** the dashboard is read-only: it shows everything but
cannot update or roll back. To change the username, set
`DRYDOCK_UI_USERNAME` in `.env`.

## Updating Drydock

Drydock never updates its own container, so you update it:

```bash
cd drydock
curl -fsSLO https://raw.githubusercontent.com/sasho132/drydock/main/docker-compose.yml
docker compose pull
docker compose up -d
docker exec drydock /drydock version   # shows the version now running
```

The first command fetches the newest Compose file. Your `.env` and
`docker-compose.override.yml` are not touched. New settings appear in the
[`.env` template](https://github.com/sasho132/drydock/blob/main/.env.example)
from time to time; copy the ones you want into your `.env`.

**To choose when Drydock changes,** use a version instead of `latest` in
`.env`. The [package page](https://github.com/sasho132/drydock/pkgs/container/drydock)
lists all versions:

```bash
DRYDOCK_IMAGE=ghcr.io/sasho132/drydock:v0.4.8
```

To update, change the version and run `docker compose pull` and
`docker compose up -d`. To go back, put the previous version back.

## Backing up and restoring

Drydock's history, held images, and rollback snapshots live in the
`drydock-data` volume, which survives updates. To save a copy:

```bash
docker run --rm -v drydock-data:/data -v "$PWD":/backup busybox \
  tar czf /backup/drydock-state.tgz -C /data .
```

To restore it:

```bash
docker compose down
docker run --rm -v drydock-data:/data -v "$PWD":/backup busybox \
  sh -c 'rm -rf /data/* && tar xzf /backup/drydock-state.tgz -C /data'
docker compose up -d
```

## Building from source

To build the image on the server instead of pulling it:

```bash
git clone https://github.com/sasho132/drydock.git
cd drydock
cp .env.example .env      # leave DRYDOCK_IMAGE empty, set the rest as above
docker compose up -d --build
```

To update: `git pull`, then `docker compose up -d --build` again.

## Running without Docker

With Go 1.25 or newer you can install Drydock as a program and run it as any
user that can use Docker:

```bash
go install github.com/sasho132/drydock@latest
drydock check                    # what would update
drydock run --api --api-addr 127.0.0.1:8080
```

It keeps its state in `~/.local/state/drydock/state.json`. Set the dashboard
password with `DRYDOCK_UI_PASSWORD` in the environment.

## Removing Drydock

```bash
cd drydock
docker compose down            # stops and removes the container
docker volume rm drydock-data  # also deletes its history (optional)
```

Your other containers are not affected.
