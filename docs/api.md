# HTTP API and metrics

Drydock's JSON API, health endpoints, and Prometheus metrics. See the
[README](../README.md) for installing Drydock and the dashboard.

The API is served with the dashboard (`DRYDOCK_API_ENABLED=true`).

## Endpoints

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/healthz` | Drydock is running |
| `GET` | `/readyz` | Drydock can reach Docker (`503` if not) |
| `GET` | `/metrics` | Prometheus metrics |
| `GET` | `/v1/version` | Version and uptime |
| `GET` | `/v1/containers` | Containers and their policy |
| `GET` | `/v1/history?limit=50` | Recent changes |
| `GET` | `/v1/pending` | Updates found but not applied, with the reason |
| `POST` | `/v1/check` | Run a check and wait for the result |
| `POST` | `/v1/update` | `{"containers":["web"],"dry_run":false,"force":false}` |
| `POST` | `/v1/rollback` | `{"container":"web"}` |
| `POST` | `/v1/jobs` | `{"kind":"check\|update\|rollback","container":"web"}` → `202`, runs in the background |
| `GET` | `/v1/jobs` | Recent background jobs |
| `GET` | `/v1/jobs/{id}` | A job's status and result |

## Who may call it

| Endpoints | Access |
|---|---|
| `/healthz`, `/readyz`, `/metrics` | Anyone, so health checks and Prometheus need no secret |
| `POST /v1/*` | `Authorization: Bearer <token>` with `DRYDOCK_API_TOKEN`. Disabled (`403`) while no token is set |
| `GET /v1/*` | The token, or a signed-in dashboard session. Open to anyone only when neither a token nor a dashboard password is set |

A dashboard session can read the API but never change anything through it.
History from the API leaves out container snapshots, because they contain
environment variables.

## Metrics

`drydock_updates_total{result="updated|failed|rolled_back|up_to_date|pending"}`,
`drydock_scans_total{result=...}`, `drydock_rollbacks_total`,
`drydock_notifications_total{result="sent|failed"}`, `drydock_runs_total`,
`drydock_last_run_timestamp_seconds` (missing until the first run),
`drydock_last_run_duration_seconds`, `drydock_containers_managed`,
`drydock_pending_updates`, `drydock_build_info`.
