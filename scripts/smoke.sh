#!/usr/bin/env bash
# Integration smoke test: builds nothing, runs the given image with the
# production hardening flags and checks it behaves.
set -euo pipefail
IMAGE="${1:-vigie:ci}"
NAME="vigie-smoke-$$"
PORT="${SMOKE_PORT:-18080}"

cleanup() {
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker volume rm -f "$NAME" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker run -d --name "$NAME" \
  --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  --pids-limit 128 --memory 256m \
  -v "$NAME:/data" -e VIGIE_DENY_IPS=192.0.2.1 \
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

# --- Authenticated API -------------------------------------------------------
API="http://127.0.0.1:${PORT}/v1/check"
status() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
JSON='Content-Type: application/json'

[ "$(status -X POST -H "$JSON" -d '{"url":"https://example.com/"}' "$API")" = "401" ] \
  || fail "check without a token was not refused"
[ "$(status -X POST -H "$JSON" -H 'Authorization: Bearer vg_00000000_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA' -d '{"url":"https://example.com/"}' "$API")" = "401" ] \
  || fail "check with an unknown token was not refused"
[ "$(status "$API")" = "405" ] || fail "GET /v1/check should not exist"

# The token is created inside the container and never printed by this script.
TOKEN=$(docker exec "$NAME" /vigie token add smoke 2>/dev/null) || fail "token creation failed"
AUTH="Authorization: Bearer ${TOKEN}"

for target in 'http://127.0.0.1:8080/healthz' 'http://localhost/' 'http://169.254.169.254/' 'file:///etc/passwd' 'http://[::1]/'; do
  code=$(status -X POST -H "$JSON" -H "$AUTH" -d "{\"url\":\"${target}\"}" "$API")
  [ "$code" = "400" ] || fail "internal target ${target} returned ${code}"
done
[ "$(status -X POST -H 'Content-Type: text/plain' -H "$AUTH" -d '{"url":"https://example.com/"}' "$API")" = "415" ] \
  || fail "non-JSON content type accepted"

# A real analysis end to end. Without network access the verdict is "unknown"
# but the answer is still a well-formed 200.
resp=$(curl -s -m 40 -X POST -H "$JSON" -H "$AUTH" -d '{"url":"https://example.com/","lang":"en"}' "$API") || fail "check request failed"
echo "$resp" | grep -q '"verdict":"' || fail "no verdict in: $resp"
echo "$resp" | grep -q '"domain":"example.com"' || fail "wrong domain in: $resp"

docker exec "$NAME" /vigie token list | grep -q 'active' || fail "token not listed"
id=$(docker exec "$NAME" /vigie token list | cut -d' ' -f1 | head -1)
docker exec "$NAME" /vigie token revoke "$id" >/dev/null || fail "revoke failed"
[ "$(status -X POST -H "$JSON" -H "$AUTH" -d '{"url":"https://example.com/"}' "$API")" = "401" ] \
  || fail "revoked token still accepted"

# Nothing sensitive in the logs: neither the token nor the analysed address.
logs=$(docker logs "$NAME" 2>&1)
if echo "$logs" | grep -qF "$TOKEN"; then fail "token found in logs"; fi
if echo "$logs" | grep -q 'example.com'; then fail "analysed domain found in logs"; fi

echo "smoke: OK"
