#!/usr/bin/env bash
# Checks a Caddy image: the DNS plugins are present, the real Caddyfile is
# valid with each DNS provider, and the container becomes healthy and proxies to an upstream.
# Uses a throwaway copy of the Caddyfile with a self-signed certificate, so no
# request ever goes to Let's Encrypt or deSEC.
#   smoke-test.sh <image>
set -euo pipefail
img="$1"
dir="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
net="caddy-smoke-$$"
trap 'docker rm -f "$net-caddy" "$net-up" >/dev/null 2>&1 || true; docker network rm "$net" >/dev/null 2>&1 || true; rm -rf "$tmp"' EXIT

modules="$(docker run --rm "$img" list-modules)"
for p in desec duckdns cloudflare; do
  grep -qx "dns.providers.$p" <<<"$modules" || { echo "$p plugin missing"; exit 1; }
  docker run --rm -e COUGARCHAT_HOST=chat.example.test -e DNS_PROVIDER=$p \
    -e ACME_CHALLENGE_DOMAIN=_acme-challenge.acme.example.test \
    -e DESEC_TOKEN=x -e DUCKDNS_TOKEN=x -e CLOUDFLARE_API_TOKEN=0123456789abcdefghijABCDEFGHIJ0123456789 \
    "$img" validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1 \
    || { docker run --rm -e COUGARCHAT_HOST=chat.example.test -e DNS_PROVIDER=$p -e ACME_CHALLENGE_DOMAIN=_acme-challenge.acme.example.test "$img" validate --config /etc/caddy/Caddyfile --adapter caddyfile; echo "Caddyfile invalid with DNS_PROVIDER=$p"; exit 1; }
done

env=(-e COUGARCHAT_HOST=chat.example.test -e DNS_PROVIDER=desec -e DESEC_TOKEN=x -e ACME_CHALLENGE_DOMAIN=_acme-challenge.acme.example.test)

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
echo "Caddy OK: DNS plugins present, config valid for each provider, healthy, proxies over HTTPS"
