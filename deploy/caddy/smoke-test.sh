#!/usr/bin/env bash
# Checks a Caddy image: the deSEC plugin is present, the real Caddyfile is
# valid, and the container becomes healthy and proxies to an upstream.
# Uses a throwaway copy of the Caddyfile with a self-signed certificate, so no
# request ever goes to Let's Encrypt or deSEC.
#   smoke-test.sh <image>
set -euo pipefail
img="$1"
dir="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
net="caddy-smoke-$$"
trap 'docker rm -f "$net-caddy" "$net-up" >/dev/null 2>&1 || true; docker network rm "$net" >/dev/null 2>&1 || true; rm -rf "$tmp"' EXIT

docker run --rm "$img" list-modules | grep -qx dns.providers.desec || { echo "deSEC plugin missing"; exit 1; }

env=(-e COUGARCHAT_HOST=chat.example.test -e DESEC_TOKEN=x -e ACME_CHALLENGE_DOMAIN=_acme-challenge.x.dedyn.io)
docker run --rm "${env[@]}" "$img" validate --config /etc/caddy/Caddyfile --adapter caddyfile

python3 - "$dir/Caddyfile" "$tmp/Caddyfile" <<'PY'
import re, sys
s = open(sys.argv[1]).read()
t = re.sub(r"\ttls \{.*?\n\t\}\n", "\ttls internal\n", s, flags=re.S)
assert t != s, "tls block not found"
open(sys.argv[2], "w").write(t)
PY
chmod 644 "$tmp/Caddyfile"

docker network create "$net" >/dev/null
# Stand-in for the app: answers on cougarchat:8080 like the real one.
docker run -d --name "$net-up" --network "$net" --network-alias cougarchat busybox:stable \
  sh -c 'mkdir -p /w/api && echo upstream-ok > /w/api/health && httpd -f -p 8080 -h /w' >/dev/null
docker run -d --name "$net-caddy" --network "$net" "${env[@]}" -v "$tmp/Caddyfile:/etc/caddy/Caddyfile:ro" "$img" >/dev/null
for _ in $(seq 1 20); do
  status="$(docker inspect -f '{{.State.Health.Status}}' "$net-caddy")"
  [ "$status" = healthy ] && break
  sleep 3
done
[ "$status" = healthy ] || { docker logs "$net-caddy"; echo "Caddy did not become healthy"; exit 1; }
out="$(docker run --rm --network "$net" curlimages/curl:latest -sk --resolve chat.example.test:8443:"$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$net-caddy")" https://chat.example.test:8443/api/health)"
[ "$out" = upstream-ok ] || { docker logs "$net-caddy"; echo "proxy check failed: $out"; exit 1; }
echo "Caddy OK: plugin present, config valid, healthy, proxies over HTTPS"
