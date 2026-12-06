#!/usr/bin/env bash
# Updater for a CougarChat server, normally run nightly by a systemd timer.
#
# It pulls the :stable images CI has tested and scanned, and recreates the
# containers that changed. The app image also carries compose.yml, this script
# and .env.example: when a new image brings a changed compose.yml, it replaces
# the local one, so the server never needs the source code. Every changed
# service must pass its healthcheck. If one fails, everything that changed
# (images and compose.yml) goes back to how it was, and the rejected image is
# remembered so later runs skip it until CI publishes a newer one.
#
# No container gets the Docker socket.
#
#   ./update.sh                       update now
#   ./update.sh --rollback            go back to the previous version (and stay
#                                     there until CI publishes a newer one)
#   sudo ./update.sh --install-timer  run this script nightly via systemd
set -euo pipefail

cd "$(dirname "$(readlink -f "$0")")"
DIR="$PWD"
STATE_DIR="${STATE_DIR:-$DIR/.update-state}"
HEALTH_TIMEOUT="${HEALTH_TIMEOUT:-120}"
SERVICES=(cougarchat searxng caddy) # caddy only runs with COMPOSE_PROFILES=https

log() { echo "$(date '+%Y-%m-%dT%H:%M:%S%z') cougarchat-update: $*"; }
compose() { docker compose "$@"; }

if [ "${1:-}" = "--install-timer" ]; then
  [ "$(id -u)" = 0 ] || { echo "run it with sudo: sudo $0 --install-timer" >&2; exit 1; }
  command -v systemctl >/dev/null || { echo "systemd not found; schedule $DIR/update.sh another way (cron, launchd)" >&2; exit 1; }
  cat >/etc/systemd/system/cougarchat-update.service <<EOF
[Unit]
Description=Update CougarChat containers (pull, health-check, roll back on failure)
Wants=network-online.target
After=network-online.target docker.service
Requires=docker.service

[Service]
Type=oneshot
WorkingDirectory=$DIR
ExecStart=$DIR/update.sh
EOF
  cat >/etc/systemd/system/cougarchat-update.timer <<'EOF'
[Unit]
Description=Nightly CougarChat update

[Timer]
OnCalendar=*-*-* 04:30
RandomizedDelaySec=30min
Persistent=true

[Install]
WantedBy=timers.target
EOF
  systemctl daemon-reload
  systemctl enable --now cougarchat-update.timer
  systemctl list-timers cougarchat-update.timer --no-pager
  echo "Installed. Logs: journalctl -u cougarchat-update"
  exit 0
fi

mkdir -p "$STATE_DIR"
# cougarchat-rollback:<svc>          the version before the last successful update
# cougarchat-rollback:<svc>-running  what was running when this run started
rollback_tag() { echo "cougarchat-rollback:$1"; }
running_tag() { echo "cougarchat-rollback:$1-running"; }
COMPOSE_PREV="$STATE_DIR/compose.running.yml"   # compose.yml when this run started
COMPOSE_ROLLBACK="$STATE_DIR/compose.rollback.yml" # goes with the rollback tags
NEW_FILES="$STATE_DIR/new-deploy"

container() { compose ps -q "$1" 2>/dev/null || true; }
image_id() { local c; c="$(container "$1")"; [ -n "$c" ] && docker inspect -f '{{.Image}}' "$c" 2>/dev/null || true; }
image_ref() { local c; c="$(container "$1")"; [ -n "$c" ] && docker inspect -f '{{.Config.Image}}' "$c" 2>/dev/null || true; } # e.g. ghcr.io/you/cougarchat:stable
short() { echo "${1#sha256:}" | cut -c1-12; }
get() { local v="$1_$2"; echo "${!v:-}"; } # get before cougarchat
is_in() { local x="$1" y; shift; for y in "$@"; do [ "$x" = "$y" ] && return 0; done; return 1; }
# Lists are space-separated strings: empty arrays break `set -u` on macOS's bash 3.2.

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

# Copies /deploy out of an image (works on distroless: no shell needed).
extract_files() { # extract_files <image> <dir>
  local cid
  rm -rf "$2" && mkdir -p "$2"
  cid="$(docker create "$1" 2>/dev/null)" || return 1
  docker cp "$cid:/deploy/." "$2" >/dev/null 2>&1 || { docker rm "$cid" >/dev/null; return 1; }
  docker rm "$cid" >/dev/null
}

# Installs from before compose.yml shipped in the image kept the encryption
# key in secrets/ and always ran Caddy. Carry those choices into .env before
# the new compose.yml (which makes both optional) takes over.
migrate_env() {
  grep -q 'secrets/cougarchat_secret' compose.yml 2>/dev/null || return 0
  touch .env
  if [ -f secrets/cougarchat_secret ] && ! grep -q '^COUGARCHAT_KEYS=' .env; then
    log "keeping the encryption key in ./secrets (adding COUGARCHAT_KEYS to .env)"
    printf '\n# Added by update.sh: keep using the existing key file.\nCOUGARCHAT_KEYS=./secrets\n' >> .env
  fi
  if grep -q '^COUGARCHAT_HOST=.' .env && ! grep -q '^COMPOSE_PROFILES=' .env; then
    log "keeping HTTPS through Caddy (adding COMPOSE_PROFILES=https and COUGARCHAT_BIND to .env)"
    printf '\n# Added by update.sh: keep serving HTTPS through Caddy only.\nCOMPOSE_PROFILES=https\nCOUGARCHAT_BIND=127.0.0.1\n' >> .env
  fi
}

if [ "${1:-}" = "--rollback" ]; then
  for svc in "${SERVICES[@]}"; do
    if [ -n "$(container "$svc")" ] && docker image inspect "$(rollback_tag "$svc")" >/dev/null 2>&1; then
      log "rolling $svc back to the previous version; nightly runs skip the current image until CI publishes a newer one"
      image_id "$svc" > "$STATE_DIR/bad-$svc"
      docker tag "$(rollback_tag "$svc")" "$(image_ref "$svc")"
    fi
  done
  if [ -f "$COMPOSE_ROLLBACK" ]; then
    log "restoring the previous compose.yml"
    cp compose.yml "$STATE_DIR/compose.rejected.yml"
    cp "$COMPOSE_ROLLBACK" compose.yml
  fi
  compose up -d --remove-orphans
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
cp compose.yml "$COMPOSE_PREV"

# If anything below fails unexpectedly after compose.yml was swapped, put the
# old one back and bring the stack up with it.
compose_changed=0
finished=0
on_exit() {
  if [ $finished = 0 ] && [ $compose_changed = 1 ]; then
    log "update stopped unexpectedly; restoring the previous compose.yml"
    cp "$COMPOSE_PREV" compose.yml
    compose up -d --remove-orphans || true
  fi
}
trap on_exit EXIT

log "pulling images"
compose pull --quiet --ignore-pull-failures

# Don't retry an image that already failed here.
for svc in "${SERVICES[@]}"; do
  ref="$(get ref "$svc")"
  [ -n "$ref" ] || continue
  new="$(docker image inspect -f '{{.Id}}' "$ref" 2>/dev/null || true)"
  if [ -n "$new" ] && [ -n "$(get before "$svc")" ] && [ "$new" = "$(cat "$STATE_DIR/bad-$svc" 2>/dev/null || true)" ]; then
    log "$svc image $(short "$new") was rejected before (failed healthcheck or manual rollback); staying on $(short "$(get before "$svc")")"
    docker tag "$(running_tag "$svc")" "$ref"
  fi
done

# A new compose.yml (and update.sh) from the app image about to run.
have_files=0
app_ref="$(get ref cougarchat)"
if [ -n "$app_ref" ] && extract_files "$app_ref" "$NEW_FILES" && [ -s "$NEW_FILES/compose.yml" ]; then
  have_files=1
  if ! cmp -s "$NEW_FILES/compose.yml" compose.yml; then
    migrate_env
  fi
  if cmp -s "$NEW_FILES/compose.yml" compose.yml; then
    : # unchanged
  elif ! compose -f "$NEW_FILES/compose.yml" --project-directory "$DIR" config -q 2>"$STATE_DIR/compose-error.txt"; then
    log "the new app image's compose.yml doesn't validate with this .env; keeping the current one: $(head -c 300 "$STATE_DIR/compose-error.txt")"
  else
    log "installing the compose.yml from the new app image (previous one kept for rollback)"
    cp "$NEW_FILES/compose.yml" compose.yml
    compose_changed=1
    compose pull --quiet --ignore-pull-failures # in case it names a new image
  fi
fi

compose up -d --remove-orphans

# Check every service whose image changed, or all of them if compose.yml did.
changed=""
failed=""
for svc in "${SERVICES[@]}"; do
  now="$(image_id "$svc")"
  prev="$(get before "$svc")"
  [ -n "$now" ] || continue
  if [ "$prev" != "$now" ]; then
    changed="$changed $svc"
    log "$svc updated $(short "$prev") -> $(short "$now"); waiting for healthcheck"
  elif [ $compose_changed = 0 ]; then
    continue
  fi
  if wait_healthy "$svc"; then
    log "$svc healthy"
  else
    log "$svc FAILED ITS HEALTHCHECK"
    failed="$failed $svc"
  fi
done


rolled_back=""
if [ -n "$failed" ]; then
  if [ $compose_changed = 1 ]; then
    # compose.yml came with the new app image: undo everything together.
    log "rolling back compose.yml and every updated service"
    cp "$COMPOSE_PREV" compose.yml
    for svc in $changed; do
      if is_in "$svc" $failed || [ "$svc" = cougarchat ]; then image_id "$svc" > "$STATE_DIR/bad-$svc"; fi
      [ -n "$(get before "$svc")" ] && docker tag "$(running_tag "$svc")" "$(get ref "$svc")"
    done
    compose up -d --remove-orphans
    rolled_back="$changed"
  else
    for svc in $failed; do
      is_in "$svc" $changed && [ -n "$(get before "$svc")" ] || continue
      log "rolling $svc back to $(short "$(get before "$svc")")"
      image_id "$svc" > "$STATE_DIR/bad-$svc"
      docker tag "$(running_tag "$svc")" "$(get ref "$svc")"
      compose up -d --no-deps --force-recreate "$svc"
      rolled_back="$rolled_back $svc"
    done
  fi
  for svc in $rolled_back; do
    if wait_healthy "$svc"; then log "$svc rollback healthy"; else log "$svc still unhealthy after rollback; check: docker compose logs $svc"; fi
  done
fi

# Remember what we came from, for ./update.sh --rollback.
for svc in $changed; do
  if is_in "$svc" $rolled_back || [ -z "$(get before "$svc")" ]; then continue; fi
  rm -f "$STATE_DIR/bad-$svc"
  docker tag "$(get before "$svc")" "$(rollback_tag "$svc")"
done
if [ -z "$rolled_back" ] && [ -n "$changed" ]; then
  if [ $compose_changed = 1 ]; then cp "$COMPOSE_PREV" "$COMPOSE_ROLLBACK"; else rm -f "$COMPOSE_ROLLBACK"; fi
fi

# Refresh the reference copy of the settings, and this script itself, from
# the app image that's now running. mv swaps in a new file, so the copy of
# this script bash is reading right now isn't touched.
if [ $have_files = 1 ] && ! is_in cougarchat $rolled_back; then
  [ -f "$NEW_FILES/.env.example" ] && cp "$NEW_FILES/.env.example" .env.example
  if [ -s "$NEW_FILES/update.sh" ] && ! cmp -s "$NEW_FILES/update.sh" update.sh \
    && bash -n "$NEW_FILES/update.sh" && grep -q 'cougarchat-update:' "$NEW_FILES/update.sh"; then
    install -m 755 "$NEW_FILES/update.sh" update.sh.new && mv -f update.sh.new update.sh
    log "updated update.sh"
  fi
fi

docker image prune -f >/dev/null
finished=1
log "done"
[ -z "$failed" ]
