#!/usr/bin/env bash
# Smoke-tests the containerized full demo (docker-compose.yml): builds and
# starts both services, waits for readiness, routes one event end to end, and
# checks that the service shuts down cleanly. Run from the repository root.
set -euo pipefail

admin_port="${ADMIN_PORT:-18080}"
admin="http://127.0.0.1:${admin_port}"
event_id="compose-smoke-$(date +%s)"

cleanup() {
  docker compose down -v --remove-orphans >/dev/null 2>&1 || true
}
trap cleanup EXIT

fail() {
  echo "compose smoke test failed: $*" >&2
  docker compose ps >&2 || true
  docker compose logs --no-color --tail 100 >&2 || true
  exit 1
}

docker compose up -d --build

ready=""
for _ in $(seq 1 60); do
  if curl -sf "${admin}/health/readiness" >/dev/null; then
    ready=1
    break
  fi
  sleep 1
done
[ -n "$ready" ] || fail "service did not become ready on ${admin}"

curl -sf -X POST http://127.0.0.1:8093/api/send \
  -H 'Content-Type: application/json' \
  -d "{\"id\":\"${event_id}\",\"type\":\"AAA\",\"content\":\"compose smoke\",\"user_id\":\"smoke\"}" >/dev/null \
  || fail "could not send the event through fake-server"

routed=""
for _ in $(seq 1 20); do
  if docker compose logs --no-color go-service-platform | grep -q "YAML matched event type=AAA id=${event_id}"; then
    routed=1
    break
  fi
  sleep 0.5
done
[ -n "$routed" ] || fail "event ${event_id} was not routed to the log executor"

if docker compose logs --no-color go-service-platform | grep -qE '"level":"(warn|error)"'; then
  fail "service logged warnings or errors"
fi

docker compose stop go-service-platform >/dev/null
container="$(docker compose ps -a -q go-service-platform)"
exit_code="$(docker inspect --format '{{.State.ExitCode}}' "$container")"
[ "$exit_code" = "0" ] || fail "service exited with code ${exit_code} on SIGTERM"
docker compose logs --no-color go-service-platform | grep -q "All services stopped successfully" \
  || fail "service did not report a clean shutdown"

echo "compose smoke test passed: ready, routed ${event_id}, clean shutdown"
