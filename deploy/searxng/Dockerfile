# SearXNG with CougarChat's settings baked in, so the server only needs to pull
# an image (no config files to keep in sync). CI tests, scans and promotes this
# image to :stable alongside the app. Dependabot bumps the digest when SearXNG
# publishes a new release.
FROM docker.io/searxng/searxng:latest@sha256:a20a461d9fc6b6ac3715291d8aa2b180ba0ce479a0663cbe068a5ee95e77f7b9
COPY --chown=searxng:searxng settings.yml /etc/searxng/settings.yml
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
