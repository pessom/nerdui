#!/bin/sh
# SPDX-FileCopyrightText: 2026 The nerdui Authors
# SPDX-License-Identifier: AGPL-3.0-only
#
# End-to-end check of nerdui running as a container (#145, ADR-0084), started from
# deploy/docker/compose.yaml with the host shell on. Run as root on the host, right after the
# start of a fresh nerdui (it does the first-run setup). It creates ct-* containers, a ct-stack
# stack and a ct-built image in $NS and removes them at the end.
#
#   sudo scripts/container-e2e.sh
#
# Settings: NERDUI_URL (https://127.0.0.1:9443), NERDUI_CONTAINER (nerdui),
# NS (default), DATA (/var/lib/nerdui).
set -eu
URL=${NERDUI_URL:-https://127.0.0.1:9443}
C=${NERDUI_CONTAINER:-nerdui}
NS=${NS:-default}
DATA=${DATA:-/var/lib/nerdui}
PORT=18181

fail() { echo "FAIL $*" >&2; exit 1; }
ok() { echo "ok   $*"; }
cleanup() {
  nerdctl -n "$NS" rm -f ct-health >/dev/null 2>&1 || true
  if [ -n "${KEY:-}" ]; then
    api -X POST "$URL/api/v1/environments/local/stacks/ct-stack/down?namespace=$NS" >/dev/null 2>&1 || true
    sleep 3
  fi
  for c in $(nerdctl -n "$NS" ps -a --format '{{.Names}}' | grep '^ct-stack-' || true); do nerdctl -n "$NS" rm -f "$c" >/dev/null 2>&1 || true; done
  nerdctl -n "$NS" network rm ct-stack_default >/dev/null 2>&1 || true
  nerdctl -n "$NS" rmi -f ct-built:1 >/dev/null 2>&1 || true
  rm -rf "$DATA/ct-build" "$DATA/ct-script.out"
}
trap cleanup EXIT
nerdctl inspect "$C" >/dev/null || fail "no container $C"

# First-run setup and an API key.
token=$(nerdctl logs "$C" 2>&1 | grep -oE '"setup_token":"[^"]+"' | tail -1 | cut -d'"' -f4)
[ -n "$token" ] || fail "no setup token in the logs of $C"
jar=$(mktemp)
csrf=$(curl -fsSk -c "$jar" -H 'Content-Type: application/json' \
  -d "{\"token\":\"$token\",\"username\":\"admin\",\"password\":\"$(openssl rand -hex 16)\"}" \
  "$URL/api/v1/setup" | jq -r .csrfToken)
KEY=$(curl -fsSk -b "$jar" -H 'Content-Type: application/json' -H "X-CSRF-Token: $csrf" \
  -d '{"name":"container-e2e","readOnly":false}' "$URL/api/v1/auth/api-keys" | jq -r .key)
rm -f "$jar"
api() { curl -fsSk -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' "$@"; }
job() { # waits for a job; prints its status and error
  for _ in $(seq 1 300); do
    s=$(api "$URL/api/v1/jobs/$1" | jq -r .status)
    [ "$s" = running ] || break
    sleep 1
  done
  api "$URL/api/v1/jobs/$1" | jq -r '.status + " " + (.error // "")'
}
health() { nerdctl -n "$NS" inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{end}}' "$1" 2>/dev/null; }
wait_healthy() {
  for _ in $(seq 1 45); do [ "$(health "$1")" = healthy ] && return 0; sleep 2; done
  fail "$1 is not healthy: $(health "$1")"
}
ok "setup"

# The host, seen from the container: its OS, and versions of its binaries run chrooted.
info=$(api "$URL/api/v1/environments/local/info")
os=$(echo "$info" | jq -r .operatingSystem)
case $os in *distroless* | "") fail "operating system: $os" ;; esac
echo "$info" | jq -e '.components[] | select(.name == "runc") | .version != null' >/dev/null || fail "runc version: $info"
ok "host info: $os"

# A container with a healthcheck: the nerdctl binary in the container creates it, nerdui
# starts it and creates the host's healthcheck timer (systemd over D-Bus, systemd-run).
j=$(api -d '{"image":"docker.io/library/busybox:1.37","name":"ct-health","command":["sh","-c","echo hello from ct; sleep 600"],"start":true,"healthcheck":{"command":"true","interval":"5s"}}' \
  "$URL/api/v1/environments/local/containers?namespace=$NS" | jq -r .job.id)
st=$(job "$j")
case $st in succeeded*) ;; *) fail "create: $st" ;; esac
id=$(nerdctl -n "$NS" inspect -f '{{.ID}}' ct-health)
nerdctl -n "$NS" logs ct-health | grep -q 'hello from ct' || fail "logs through the nerdctl CLI"
systemctl list-timers --all --no-pager | grep -q "$id" || fail "no healthcheck timer on the host"
wait_healthy ct-health
api "$URL/api/v1/environments/local/containers/$id/logs?namespace=$NS&tail=5" | grep -q 'hello from ct' || fail "logs through the API"
ok "container with a healthcheck"

# A stack: compose in the container, a published port (iptables of the host), a relative bind
# mount (the data directory at the same path) and a compose healthcheck.
compose="services:
  web:
    image: docker.io/library/busybox:1.37
    command: [\"httpd\", \"-f\", \"-p\", \"8080\", \"-h\", \"/www\"]
    ports: [\"127.0.0.1:$PORT:8080\"]
    volumes: [\"./www:/www:ro\"]
    healthcheck:
      test: [\"CMD\", \"true\"]
      interval: 5s
"
api -d "$(jq -n --arg c "$compose" '{name:"ct-stack",compose:$c}')" "$URL/api/v1/environments/local/stacks?namespace=$NS" >/dev/null
dir=$DATA/stacks/ct-stack
mkdir -p "$dir/www" && echo "stack page" >"$dir/www/index.html" && chmod -R go+rX "$dir/www"
st=$(job "$(api -X POST "$URL/api/v1/environments/local/stacks/ct-stack/up?namespace=$NS" | jq -r .job.id)")
case $st in succeeded*) ;; *) fail "stack up: $st" ;; esac
for _ in $(seq 1 30); do curl -fsS "http://127.0.0.1:$PORT/" 2>/dev/null | grep -q 'stack page' && break; sleep 1; done
curl -fsS "http://127.0.0.1:$PORT/" | grep -q 'stack page' || fail "stack port"
wait_healthy ct-stack-web-1
ok "stack: port, relative bind mount, healthcheck"

# An image build: buildctl of the image runs the host's, with its BuildKit.
if systemctl is-active --quiet buildkit; then
  mkdir -p "$DATA/ct-build"
  printf 'FROM docker.io/library/busybox:1.37\nRUN echo built > /built\n' >"$DATA/ct-build/Dockerfile"
  nerdctl exec "$C" /usr/local/bin/nerdctl -n "$NS" build -q -t ct-built:1 "$DATA/ct-build" >/dev/null
  nerdctl -n "$NS" images --format '{{.Repository}}:{{.Tag}}' | grep -q 'ct-built:1' || fail "image build"
  api "$URL/api/v1/environments/local/images/builder?namespace=$NS" | jq -e .available >/dev/null || fail "builder status"
  ok "image build with the host's BuildKit"
else
  echo "skip image build: buildkit is not running"
fi

# A host script: the host's /bin/sh, chrooted into the host root.
out=$DATA/ct-script.out
script="{ head -1 /etc/os-release; command -v systemctl; id -un; } > $out"
st=$(job "$(api -d "$(jq -n --arg s "$script" '{script:$s}')" "$URL/api/v1/environments/local/host/script" | jq -r .job.id)")
case $st in succeeded*) ;; *) fail "host script: $st" ;; esac
grep -q systemctl "$out" && grep -qx root "$out" || fail "host script output: $(cat "$out")"
ok "host script"

# Restarting nerdui leaves containers alone.
started=$(nerdctl -n "$NS" inspect -f '{{.State.StartedAt}}' ct-health)
nerdctl restart "$C" >/dev/null
for _ in $(seq 1 30); do nerdctl exec "$C" /usr/local/bin/nerdui healthcheck >/dev/null 2>&1 && break; sleep 1; done
nerdctl exec "$C" /usr/local/bin/nerdui healthcheck >/dev/null || fail "nerdui after a restart"
[ "$(nerdctl -n "$NS" inspect -f '{{.State.StartedAt}}' ct-health)" = "$started" ] || fail "ct-health restarted with nerdui"
ok "restart of nerdui"
echo "container e2e: all checks passed"
