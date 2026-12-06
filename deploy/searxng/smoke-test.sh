#!/usr/bin/env bash
# Starts a SearXNG image and checks it becomes healthy and serves the JSON API
# CougarChat uses. Results may be empty on CI runners (engines often block
# datacenter IPs), so only the response shape is checked.
#   smoke-test.sh <image>
set -euo pipefail
img="$1"
name="searxng-smoke-$$"
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
# Same restrictions as deploy/compose.yml, so permission problems show up here.
# No SEARXNG_SECRET, as compose.yml leaves it unset: the image must make its own.
docker run -d --name "$name" -p 127.0.0.1:18888:8080 \
  --tmpfs /etc/searxng:mode=1777 --security-opt no-new-privileges:true \
  --cap-drop ALL --cap-add CHOWN --cap-add SETGID --cap-add SETUID "$img" >/dev/null
for _ in $(seq 1 30); do
  status="$(docker inspect -f '{{.State.Health.Status}}' "$name")"
  [ "$status" = healthy ] && break
  sleep 3
done
[ "$status" = healthy ] || { docker logs "$name"; echo "SearXNG did not become healthy"; exit 1; }
curl -fsS 'http://127.0.0.1:18888/search?q=test&format=json' | python3 -c 'import json,sys; d=json.load(sys.stdin); assert "results" in d; print("SearXNG OK:", len(d["results"]), "results")'
