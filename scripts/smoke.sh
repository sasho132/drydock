#!/usr/bin/env bash
#
# End-to-end smoke test for drydock against a real Docker daemon.
#
# It starts a private registry, runs a container from a tag, then moves the tag
# to new images and checks that drydock:
#
#   1. reports an up-to-date container,
#   2. updates to a changed image and keeps the container running,
#   3. rolls back when the new image cannot start,
#   4. restores the previous version on a manual rollback,
#   5. leaves failed and rolled-back images alone until forced,
#   6. continues following the original tag after a rollback,
#   7. keeps anonymous volumes through updates and rollbacks,
#   8. recovers a container when drydock is killed while stopping it,
#   9. moves a container to the newest allowed version tag.
#
# Usage: ./scripts/smoke.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BINARY="${BINARY:-$ROOT/drydock}"
PORT="${PORT:-5055}"
REG="127.0.0.1:${PORT}"
REG_NAME="drydock-smoke-registry"
APP_NAME="drydock-smoke-app"
SEMVER_NAME="drydock-smoke-semver"
WORK="$(mktemp -d)"

log()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m  ✓\033[0m %s\n' "$*"; }
die()  { printf '\033[1;31m  ✗ %s\033[0m\n' "$*" >&2; exit 1; }

DAEMON_PID=""
VOLUME=""

cleanup() {
  if [[ -n "$DAEMON_PID" ]]; then kill -9 "$DAEMON_PID" >/dev/null 2>&1 || true; fi
  docker rm -f "$APP_NAME" "$SEMVER_NAME" "$REG_NAME" >/dev/null 2>&1 || true
  docker rmi "$REG/smoke/versioned:1.0.0" "$REG/smoke/versioned:1.0.1" "$REG/smoke/versioned:1.1.0" "$REG/smoke/versioned:1.0.2-alpine" >/dev/null 2>&1 || true
  # Only the volume Docker created for the test container.
  if [[ -n "$VOLUME" ]]; then docker volume rm "$VOLUME" >/dev/null 2>&1 || true; fi
  docker rmi "$REG/smoke/app:latest" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

[[ -x "$BINARY" ]] || die "binary not found at $BINARY (run 'make build' first)"
command -v docker >/dev/null || die "docker is required"
command -v python3 >/dev/null || die "python3 is required"

outcome_status() {
  python3 -c 'import json,sys; d=json.load(sys.stdin); print(" ".join(o["status"] for o in d["outcomes"]))'
}

image_of() { docker inspect -f '{{.Image}}' "$APP_NAME"; }
volume_of() { docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "$APP_NAME"; }
running()  { docker inspect -f '{{.State.Status}}' "$APP_NAME"; }

assert_status() {
  local json="$1" want="$2" got
  got="$(printf '%s' "$json" | outcome_status)"
  [[ "$got" == "$want" ]] || die "expected status '$want', got '$got'"
  ok "status = $want"
}

assert_image() {
  local want="$1" got
  got="$(image_of)"
  [[ "$got" == "$want" ]] || die "expected image $want, got $got"
  ok "running image $want"
}

assert_volume() {
  [[ "$(volume_of)" == "$VOLUME" ]] || die "anonymous volume was not carried over"
  [[ "$(docker exec "$APP_NAME" cat /data/file)" == "precious" ]] || die "volume data is gone"
  ok "anonymous volume kept"
}

log "starting private registry on $REG"
docker rm -f "$REG_NAME" >/dev/null 2>&1 || true
docker run -d --name "$REG_NAME" -p "127.0.0.1:${PORT}:5000" registry:2 >/dev/null
for _ in $(seq 1 30); do
  if curl -fsS "http://${REG}/v2/" >/dev/null 2>&1; then break; fi
  sleep 0.5
done
curl -fsS "http://${REG}/v2/" >/dev/null || die "registry did not start"
ok "registry ready"

log "preparing images"
docker pull -q busybox:1.36 >/dev/null
docker pull -q alpine:3.20 >/dev/null
mkdir -p "$WORK/scratch"
printf 'FROM scratch\n' > "$WORK/scratch/Dockerfile"
docker build -q -t "$REG/smoke/broken:latest" "$WORK/scratch" >/dev/null
ok "images ready"

push_as_app() { # <image>
  docker tag "$1" "$REG/smoke/app:latest"
  docker push -q "$REG/smoke/app:latest" >/dev/null
}

log "pushing the initial image and starting the container"
push_as_app busybox:1.36
docker rmi "$REG/smoke/app:latest" >/dev/null 2>&1 || true
docker pull -q "$REG/smoke/app:latest" >/dev/null
docker run -d --name "$APP_NAME" -v /data "$REG/smoke/app:latest" sleep 3600 >/dev/null
VOLUME="$(volume_of)"
docker exec "$APP_NAME" sh -c 'echo precious > /data/file'
BUSYBOX_ID="$(image_of)"
ok "container running $(printf '%s' "$BUSYBOX_ID" | cut -c1-19)"

cat > "$WORK/config.yaml" <<EOF
interval: 1h
state_file: $WORK/state.json
concurrency: 1
rollback: true
settle: 1s
health_timeout: 20s
stop_timeout: 5s
log_level: warn
registry:
  plain_http: true
  timeout: 10s
  retries: 1
EOF

log "check: image has not moved"
JSON="$("$BINARY" check --config "$WORK/config.yaml" --only "$APP_NAME" --json 2>/dev/null)" || true
assert_status "$JSON" "up_to_date"

log "pushing a new image"
push_as_app alpine:3.20
JSON="$("$BINARY" update --config "$WORK/config.yaml" --only "$APP_NAME" --json 2>/dev/null)" || true
assert_status "$JSON" "updated"
ALPINE_ID="$(image_of)"
[[ "$ALPINE_ID" != "$BUSYBOX_ID" ]] || die "image did not change"
[[ "$(running)" == "running" ]] || die "container is not running after update"
ok "container is running $(printf '%s' "$ALPINE_ID" | cut -c1-19)"

log "pushing an image that cannot start"
docker tag "$REG/smoke/broken:latest" "$REG/smoke/app:latest"
docker push -q "$REG/smoke/app:latest" >/dev/null
JSON="$("$BINARY" update --config "$WORK/config.yaml" --only "$APP_NAME" --json 2>/dev/null)" || true
assert_status "$JSON" "rolled_back"
assert_image "$ALPINE_ID"
[[ "$(running)" == "running" ]] || die "container was not restored"
ok "container restored and running"

log "the image that failed must not be retried"
JSON="$("$BINARY" update --config "$WORK/config.yaml" --only "$APP_NAME" --json 2>/dev/null)" || true
assert_status "$JSON" "pending"
assert_image "$ALPINE_ID"

log "manual rollback to the previous version"
JSON="$("$BINARY" rollback "$APP_NAME" --config "$WORK/config.yaml" --json 2>/dev/null)" || true
printf '%s' "$JSON" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert not d.get("error"), d.get("error")'
assert_image "$BUSYBOX_ID"
[[ "$(running)" == "running" ]] || die "container is not running after rollback"
ok "container is running"

log "the image that was rolled back must not come back by itself"
push_as_app alpine:3.20
JSON="$("$BINARY" update --config "$WORK/config.yaml" --only "$APP_NAME" --json 2>/dev/null)" || true
assert_status "$JSON" "pending"
assert_image "$BUSYBOX_ID"

log "the restored container must still follow its original tag"
JSON="$("$BINARY" update --config "$WORK/config.yaml" --only "$APP_NAME" --force --json 2>/dev/null)" || true
assert_status "$JSON" "updated"
assert_image "$ALPINE_ID"

assert_volume

log "a kill while the container is stopping must not leave it down"
push_as_app busybox:1.36
# sleep ignores SIGTERM as PID 1, so the stop takes the full stop_timeout.
"$BINARY" update --config "$WORK/config.yaml" --only "$APP_NAME" >/dev/null 2>&1 &
DAEMON_PID=$!
for _ in $(seq 1 200); do
  if grep -q '"stopping"' "$WORK/state.json" 2>/dev/null; then break; fi
  sleep 0.1
done
grep -q '"stopping"' "$WORK/state.json" || die "the stop was not recorded"
kill -9 "$DAEMON_PID"
wait "$DAEMON_PID" 2>/dev/null || true
ok "drydock killed"
"$BINARY" run --config "$WORK/config.yaml" --only "$APP_NAME" --initial-run=false >/dev/null 2>&1 &
DAEMON_PID=$!
for _ in $(seq 1 60); do
  if ! grep -q '"stopping"' "$WORK/state.json"; then break; fi
  sleep 0.5
done
grep -q '"stopping"' "$WORK/state.json" && die "recovery did not finish"
kill "$DAEMON_PID"
wait "$DAEMON_PID" || die "daemon did not shut down cleanly"
DAEMON_PID=""
grep -q 'container started again' "$WORK/state.json" || die "the container was not started by recovery"
[[ "$(running)" == "running" ]] || die "container is not running after recovery"
assert_image "$ALPINE_ID"
assert_volume

log "semver: move to the newest patch tag, nothing else"
for tag in 1.0.0 1.0.1 1.1.0 1.0.2-alpine; do
  docker tag busybox:1.36 "$REG/smoke/versioned:$tag"
  docker push -q "$REG/smoke/versioned:$tag" >/dev/null
done
docker run -d --name "$SEMVER_NAME" --label drydock.semver=patch "$REG/smoke/versioned:1.0.0" sleep 3600 >/dev/null
JSON="$("$BINARY" update --config "$WORK/config.yaml" --only "$SEMVER_NAME" --json 2>/dev/null)" || true
printf '%s' "$JSON" | python3 -c 'import json,sys; o=json.load(sys.stdin)["outcomes"][0]; assert (o["status"], o.get("message")) == ("updated", "moved to tag 1.0.1"), o'
got="$(docker inspect -f '{{.Config.Image}}' "$SEMVER_NAME")"
[[ "$got" == "$REG/smoke/versioned:1.0.1" ]] || die "container runs $got, want tag 1.0.1"
[[ "$(docker inspect -f '{{.State.Status}}' "$SEMVER_NAME")" == "running" ]] || die "semver container is not running"
ok "moved to 1.0.1"
JSON="$("$BINARY" update --config "$WORK/config.yaml" --only "$SEMVER_NAME" --json 2>/dev/null)" || true
assert_status "$JSON" "up_to_date"

printf '\n\033[1;32mSMOKE TEST PASSED\033[0m\n'
