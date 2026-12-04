# API and metrics

With the dashboard enabled, Drydock also answers scripts and monitoring
tools: a JSON API under `/v1/`, health endpoints, and Prometheus metrics.

- [Examples](#examples)
- [Who may call it](#who-may-call-it)
- [Endpoints](#endpoints)
- [Prometheus](#prometheus)

## Examples

The examples call Drydock on the server itself, at `127.0.0.1:8080`, with a
token in `$TOKEN`. To create one, put a long random value in `.env` and restart
Drydock:

```bash
echo "DRYDOCK_API_TOKEN=$(openssl rand -hex 32)" >> .env
docker compose up -d
export TOKEN=$(grep DRYDOCK_API_TOKEN .env | cut -d= -f2)
```

**Is Drydock running, and can it reach Docker?**

```bash
curl -s http://127.0.0.1:8080/readyz          # "ready", or an error with 503
```

**Which updates are waiting, and why?**

```bash
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8080/v1/pending
```

**Update one container in the background, and follow the job:**

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"kind": "update", "container": "caddy"}' \
  http://127.0.0.1:8080/v1/jobs
# answers with the job, including "id": "4f1c..."
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8080/v1/jobs/4f1c...
```

Add `"force": true` to install an update that waits for approval, a minimum
age, or a window, or to retry a held image.

**Roll a container back:**

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"container": "caddy"}' \
  http://127.0.0.1:8080/v1/rollback
```

## Who may call it

| Endpoints | Access |
|---|---|
| `/healthz`, `/readyz`, `/metrics` | Anyone, so health checks and Prometheus need no secret |
| `POST /v1/...` (changes) | Only with `Authorization: Bearer <DRYDOCK_API_TOKEN>`. Without a token set, they answer `403` |
| `GET /v1/...` (reading) | The token, or a signed-in dashboard session. Anyone, only when neither a token nor a dashboard password is set |

A dashboard session can read but never change anything through the API.
History from the API leaves out container snapshots, because they contain
environment variables.

## Endpoints

| Method | Path | Does |
|---|---|---|
| `GET` | `/healthz` | Answers `ok` while Drydock runs |
| `GET` | `/readyz` | Answers `ready` when Docker can be reached, `503` otherwise |
| `GET` | `/metrics` | Prometheus metrics |
| `GET` | `/v1/version` | Version and uptime |
| `GET` | `/v1/containers` | Containers and the settings Drydock uses for each |
| `GET` | `/v1/history?limit=50` | Recent changes |
| `GET` | `/v1/pending` | Updates found but not installed, with the reason |
| `GET` | `/v1/jobs` | Recent background jobs |
| `GET` | `/v1/jobs/{id}` | One job's status and result |
| `POST` | `/v1/jobs` | Start a job in the background and answer `202` at once: `{"kind": "check" \| "update" \| "rollback", "container": "web", "force": false, "dry_run": false}` |
| `POST` | `/v1/check` | Check and wait for the result; `?container=web` for one container |
| `POST` | `/v1/update` | Update and wait for the result: `{"containers": ["web"], "force": false, "dry_run": false}` |
| `POST` | `/v1/rollback` | Roll back and wait for the result: `{"container": "web"}` |

Without a container, `check` and `update` cover every container. Only one job
runs at a time; starting another answers `409`.

## Prometheus

`/metrics` needs no token. With Prometheus on the same Docker network as
Drydock:

```yaml
scrape_configs:
  - job_name: drydock
    static_configs:
      - targets: ["drydock:8080"]
```

| Metric | Counts |
|---|---|
| `drydock_updates_total{result}` | Updates by result: `updated`, `failed`, `rolled_back`, `up_to_date`, `pending` |
| `drydock_scans_total{result}` | Containers checked, by result |
| `drydock_rollbacks_total` | Rollbacks, automatic and manual |
| `drydock_notifications_total{result}` | Notifications `sent` or `failed` |
| `drydock_runs_total` | Completed checks |
| `drydock_last_run_timestamp_seconds` | Time of the last check (missing until the first) |
| `drydock_last_run_duration_seconds` | How long the last check took |
| `drydock_containers_managed` | Containers in the last check |
| `drydock_pending_updates` | Updates waiting |
| `drydock_build_info{version,commit}` | Drydock's version |

An alert for failed updates, for example:

```yaml
- alert: DrydockUpdateFailed
  expr: increase(drydock_updates_total{result="failed"}[1h]) > 0
```
