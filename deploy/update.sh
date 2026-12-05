#!/usr/bin/env bash
# Nightly updater for the CougarChat host (run by cougarchat-update.timer).
#
# Image-only: pulls the :stable images CI has tested and scanned, recreates the
# containers that changed, and waits for their healthchecks. A service that
# comes up unhealthy is rolled back to the image it ran before, and that image
# is remembered so later runs don't retry it until CI publishes a newer one.
#
# No git checkout is needed, and no container gets the Docker socket.
#
#   ./update.sh              update now
#   ./update.sh --rollback   return all services to their previous images
#                            (and skip the current ones in later runs)
set -euo pipefail

cd "$(dirname "$(readlink -f "$0")")"
STATE_DIR="${STATE_DIR:-$PWD/.update-state}"
HEALTH_TIMEOUT="${HEALTH_TIMEOUT:-120}"
SERVICES=(cougarchat searxng caddy) # every service is a CI-gated image with a healthcheck
mkdir -p "$STATE_DIR"

log() { echo "$(date '+%Y-%m-%dT%H:%M:%S%z') cougarchat-update: $*"; }
compose() { docker compose "$@"; }
# cougarchat-rollback:<svc>          the version before the last successful update
# cougarchat-rollback:<svc>-running  what was running when this run started
rollback_tag() { echo "cougarchat-rollback:$1"; }
running_tag() { echo "cougarchat-rollback:$1-running"; }
before() { local v="before_$1"; echo "${!v}"; } # image the service ran before this update

container() { compose ps -q "$1" 2>/dev/null || true; }
image_id() { local c; c="$(container "$1")"; [ -n "$c" ] && docker inspect -f '{{.Image}}' "$c" 2>/dev/null || true; }
image_ref() { local c; c="$(container "$1")"; [ -n "$c" ] && docker inspect -f '{{.Config.Image}}' "$c" 2>/dev/null || true; } # e.g. ghcr.io/you/cougarchat:stable
short() { echo "${1#sha256:}" | cut -c1-12; }

wait_healthy() {
  local svc="$1" c status deadline=$((SECONDS + HEALTH_TIMEOUT))
  while [ $SECONDS -lt $deadline ]; do
    c="$(container "$svc")"
    status="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$c" 2>/dev/null || echo missing)"
    case "$status" in
      healthy | none) return 0 ;; # "none": image has no healthcheck
      unhealthy) return 1 ;;
    esac
    sleep 5
  done
  return 1
}

restore() { # restore <service> <tag>: point the service's image ref at a kept image
  local svc="$1"
  docker tag "$2" "$(image_ref "$svc")"
  compose up -d --no-deps --force-recreate "$svc"
}

if [ "${1:-}" = "--rollback" ]; then
  for svc in "${SERVICES[@]}"; do
    if docker image inspect "$(rollback_tag "$svc")" >/dev/null 2>&1; then
      log "manual rollback of $svc to $(rollback_tag "$svc"); nightly runs skip the current image until CI publishes a newer one"
      image_id "$svc" > "$STATE_DIR/bad-$svc"
      restore "$svc" "$(rollback_tag "$svc")"
    fi
  done
  exit 0
fi

# Keep the running images under their own tags before pulling. Once the pull
# moves :stable, the old image would otherwise be untagged and could be pruned,
# leaving nothing to roll back to.
for svc in "${SERVICES[@]}"; do
  id="$(image_id "$svc")"
  printf -v "before_$svc" '%s' "$id"
  printf -v "ref_$svc" '%s' "$(image_ref "$svc")"
  if [ -n "$id" ]; then docker tag "$id" "$(running_tag "$svc")"; fi
done

log "pulling images"
compose pull --quiet --ignore-pull-failures

# Don't retry an image that already failed its healthcheck here.
for svc in "${SERVICES[@]}"; do
  ref="$(eval echo "\$ref_$svc")"
  [ -n "$ref" ] || continue
  new="$(docker image inspect -f '{{.Id}}' "$ref" 2>/dev/null || true)"
  if [ -n "$new" ] && [ -n "$(before "$svc")" ] && [ "$new" = "$(cat "$STATE_DIR/bad-$svc" 2>/dev/null || true)" ]; then
    log "$svc image $(short "$new") was rejected before (failed healthcheck or manual rollback); staying on $(short "$(before "$svc")")"
    docker tag "$(running_tag "$svc")" "$ref"
  fi
done

compose up -d --remove-orphans

failed=0
for svc in "${SERVICES[@]}"; do
  now="$(image_id "$svc")"
  prev="$(before "$svc")"
  if [ -z "$prev" ] || [ "$prev" = "$now" ]; then
    continue
  fi
  log "$svc updated $(short "$prev") -> $(short "$now"); waiting for healthcheck"
  if wait_healthy "$svc"; then
    rm -f "$STATE_DIR/bad-$svc"
    docker tag "$prev" "$(rollback_tag "$svc")" # ./update.sh --rollback returns here
    log "$svc healthy (previous version kept for ./update.sh --rollback)"
  else
    log "$svc FAILED ITS HEALTHCHECK; rolling back to $(short "$prev")"
    echo "$now" > "$STATE_DIR/bad-$svc"
    restore "$svc" "$(running_tag "$svc")"
    if wait_healthy "$svc"; then log "$svc rollback healthy"; else log "$svc still unhealthy after rollback; check: docker compose logs $svc"; fi
    failed=1
  fi
done

docker image prune -f >/dev/null
log "done"
exit $failed
