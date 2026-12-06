#!/bin/sh
# Gives SearXNG a random secret on each start unless SEARXNG_SECRET is set.
# The secret signs SearXNG's own short-lived tokens; nothing CougarChat uses
# needs it to survive a restart, so there's no reason to make people set one.
if [ -z "${SEARXNG_SECRET:-}" ]; then
  SEARXNG_SECRET="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')"
  export SEARXNG_SECRET
fi
exec /usr/local/searxng/entrypoint.sh "$@"
