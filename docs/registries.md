# Registries and private images

Drydock asks each image's registry (Docker Hub, GitHub, and so on) whether a
new image exists. Public images need no setup. This page covers private
images, and Docker Hub's limits.

- [Log in to Docker Hub](#log-in-to-docker-hub)
- [GitHub Container Registry](#github-container-registry)
- [Another private registry](#another-private-registry)
- [Use Docker's own login](#use-dockers-own-login)
- [How the check works](#how-the-check-works)

Drydock runs in its own container, so it does **not** see the server's
`docker login`. It needs its own credentials, set in `drydock.yaml` as in
[Notifications → How it is set up](notifications.md#how-it-is-set-up).

## Log in to Docker Hub

Do this when Docker Hub images fail with *refused anonymous access* or
*429 Too Many Requests*, or when you use private Docker Hub images. Docker Hub
limits requests from addresses that are not logged in; a free account raises
the limit a lot.

1. On [hub.docker.com](https://hub.docker.com), open **Account settings →
   Personal access tokens → Generate new token**. Choose **Public Repo
   Read-only**, or **Read-only** for private images, and copy the token.
2. Add it to `.env`. The Compose file already passes `DOCKERHUB_TOKEN` to
   Drydock:

   ```bash
   echo 'DOCKERHUB_TOKEN=dckr_pat_...' >> .env
   ```

3. In `drydock.yaml`, keeping anything already there:

   ```yaml
   registry:
     auths:
       docker.io:
         username: your-dockerhub-username
         password: ${DOCKERHUB_TOKEN}
   ```

4. Check, restart, and try an image that failed before:

   ```bash
   docker compose run --rm drydock validate
   docker compose up -d
   docker compose run --rm drydock check --only beszel-agent
   ```

## GitHub Container Registry

For private images on `ghcr.io`, create a GitHub
[personal access token (classic)](https://github.com/settings/tokens) with only
the `read:packages` scope. Put it in `.env` as `GHCR_TOKEN`, add
`GHCR_TOKEN: ${GHCR_TOKEN:-}` under `environment` in
`docker-compose.override.yml`, and add to `drydock.yaml`:

```yaml
registry:
  auths:
    ghcr.io:
      username: your-github-username
      password: ${GHCR_TOKEN}
```

Public `ghcr.io` images need nothing.

## Another private registry

Use the registry's address as the key, with its port if it has one:

```yaml
registry:
  auths:
    registry.example.com:5000:
      username: drydock
      password: ${REGISTRY_PASSWORD}
```

If the registry uses a self-signed certificate, Drydock refuses it by default.
To accept such certificates, set this in `drydock.yaml`. It applies to every
registry, so use it only on a trusted network:

```yaml
registry:
  insecure_skip_verify: true
```

## Use Docker's own login

Instead of `registry.auths`, Drydock can read Docker's `config.json`, if that
file holds the passwords itself. In `docker-compose.override.yml`:

```yaml
services:
  drydock:
    volumes:
      - ${HOME}/.docker/config.json:/config/config.json:ro
    environment:
      DOCKER_CONFIG: /config
```

This does not work when `config.json` uses a `credsStore`, as Docker Desktop
does: Drydock never runs credential helper programs. Use `registry.auths`
then.

## How the check works

For each container, Drydock compares the image's fingerprint (its digest) at
the registry with the one Docker recorded when the image was pulled.

1. It first asks only for the fingerprint. If the container already has it,
   nothing changed and the check is done. Docker Hub does not count these
   requests toward its limit.
2. If it changed, Drydock downloads the image's index and finds the image for
   the container's platform, such as `linux/arm64`. When only another
   platform's image changed, nothing is restarted.
3. When a registry asks it to slow down (`429`), Drydock waits as long as the
   registry says and tries again; it retries other temporary errors too.

The same credentials are used for the check and for pulling the new image.
Images pinned to a digest, such as `nginx@sha256:...`, can never change and
are skipped.
