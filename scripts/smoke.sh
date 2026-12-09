#!/usr/bin/env bash
# Integration smoke test: builds nothing, runs the given image with the
# production hardening flags and checks it behaves.
set -euo pipefail
IMAGE="${1:-vigie:ci}"
NAME="vigie-smoke-$$"
PORT="${SMOKE_PORT:-18080}"

cleanup() { docker rm -f "$NAME" >/dev/null 2>&1 || true; }
trap cleanup EXIT

docker run -d --name "$NAME" \
  --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  --pids-limit 128 --memory 256m \
  -p "127.0.0.1:${PORT}:8080" "$IMAGE" >/dev/null

fail() { echo "FAIL: $*" >&2; docker logs "$NAME" >&2 || true; exit 1; }

for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:${PORT}/healthz" >/dev/null 2>&1; then break; fi
  sleep 0.5
done

body=$(curl -fsS "http://127.0.0.1:${PORT}/healthz") || fail "healthz unreachable"
[ "$body" = '{"status":"ok"}' ] || fail "unexpected healthz body: $body"

user=$(docker inspect -f '{{.Config.User}}' "$NAME")
[ "$user" = "65532:65532" ] || fail "container user is '$user', expected non-root 65532"

code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:${PORT}/docs")
[ "$code" = "404" ] || fail "/docs returned $code"

cors=$(curl -s -D - -o /dev/null -H 'Origin: https://evil.example' "http://127.0.0.1:${PORT}/healthz" | grep -ci '^access-control-' || true)
[ "$cors" = "0" ] || fail "CORS headers present"

docker exec "$NAME" /vigie healthcheck || fail "in-container healthcheck failed"
if docker exec "$NAME" /bin/sh -c true >/dev/null 2>&1; then fail "image contains a shell"; fi

echo "smoke: OK"
