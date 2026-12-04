# Development

How to build Drydock, test changes, and publish a release.

## Setting up

You need Go 1.25 or newer, Docker, GNU Make, and Git. On Linux, add yourself
to the `docker` group and log in again, so Docker works without `sudo`:

```bash
sudo usermod -aG docker "$USER"
```

Then:

```bash
git clone https://github.com/sasho132/drydock.git
cd drydock
make hooks        # once: checks and tests run before every push (needs a C compiler)
make check        # format check, go vet, unit tests
make build        # ./drydock
```

## Trying a change

Drydock run from your computer works on your real containers, so give it a
throwaway one:

```bash
docker run -d --name drydock-dev alpine:3.20 sleep 3600

go run . check --only drydock-dev            # report only

# dashboard on http://127.0.0.1:8080 (admin / dev), with its own state file
DRYDOCK_STATE_FILE=./drydock-state.json \
DRYDOCK_UI_PASSWORD=dev \
go run . run --api --api-addr 127.0.0.1:8080 --only drydock-dev

go run . update --only drydock-dev           # a real update

docker rm -f drydock-dev                     # clean up
rm -f drydock-state.json drydock-state.json.lock
```

`make dev` (or `make dev ONLY=drydock-dev`) starts the same dashboard with
debug logs, and only reports updates. The dashboard's files are built into the
program: restart it after changing anything in `internal/ui/`.
`--log-level debug` shows every decision; `--api-addr 127.0.0.1:18080` moves
the dashboard if port 8080 is taken.

To try the Compose setup with your own build, copy `.env.example` to `.env`,
leave `DRYDOCK_IMAGE` empty, and run `docker compose up -d --build`.

`make docker` builds the image locally. If `go mod download` times out during
an image build, because your computer routes traffic through a VPN or a
Tailscale exit node that build containers bypass, build with the host's
network: `make docker DOCKER_NETWORK=host`.

## Tests

```bash
make test         # unit tests
make test-race    # unit tests with the race detector
make smoke        # end to end, against your real Docker
```

`make smoke` starts a throwaway registry and containers on port 5055. It checks
a real update, an automatic and a manual rollback, held images, anonymous
volumes, recovery after Drydock is killed mid-update, and a version tag move,
then removes everything. Run it after changing anything in the update path.

## Publishing a release

Once, log in to the GitHub Container Registry with a token that can write
packages:

```bash
gh auth refresh -s write:packages
gh auth token | docker login ghcr.io -u <your-user> --password-stdin
```

For each release, **pull first**, then tag the newest commit and run
`make release`:

```bash
git checkout main && git pull
git tag v1.2.3 && git push origin v1.2.3
make release
```

`make release` builds the image for `linux/amd64` and `linux/arm64` with the
version, commit, and date built in, and pushes `ghcr.io/sasho132/drydock:<tag>`
and `:latest`. It refuses to run when your branch is behind GitHub, when the
commit has no tag or the tag isn't pushed, or when there are uncommitted
changes. If the commit has several tags, it uses the highest.

| Option | Does |
|---|---|
| `PUSH=false` | Build only, push nothing |
| `LATEST=false` | Leave `latest` alone |
| `IMAGE=ghcr.io/<you>/drydock` | Publish somewhere else |
| `PLATFORMS=linux/arm64` | Build fewer platforms |

If `docker buildx` says multi-platform builds aren't supported, run
`docker buildx create --use` once. A new package on GitHub is private: make it
public in its package settings, or `docker login ghcr.io` on every server that
pulls it.

## Project layout

```
cmd/                 commands and wiring
internal/config/     settings from file, environment, and options
internal/policy/     labels, which containers to manage, update order
internal/docker/     Docker API: inspect, pull, recreate, rollback, verify
internal/registry/   registry checks: login, multi-platform images, retries
internal/engine/     update cycles, history, notifications, recovery
internal/scheduler/  when to check each container
internal/semver/     version tags
internal/window/     update windows
internal/state/      history, snapshots, pending updates, holds, the lock
internal/api/        HTTP API, health, metrics
internal/notify/     Discord, Slack, ntfy, email, webhook
internal/metrics/    Prometheus counters
internal/ui/         the dashboard
```

[ARCHITECTURE.md](ARCHITECTURE.md) explains the reasoning behind the update and
rollback steps.
