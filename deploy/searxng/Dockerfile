# SearXNG with CugaChat's settings baked in, so the server only needs to pull
# an image (no config files to keep in sync). CI tests, scans and promotes this
# image to :stable alongside the app. Dependabot bumps the digest when SearXNG
# publishes a new release.
FROM docker.io/searxng/searxng:latest@sha256:649ac027b32c7175cd21f7dfb52d2aac208a4366d8fdb5df9861320b8c377581
# Not in /etc/searxng: the base image declares that a VOLUME, and Docker
# reuses the old volume when it recreates the container, so settings baked
# there would stay frozen at the first version ever deployed.
COPY --chown=searxng:searxng settings.yml /usr/local/searxng/cugachat-settings.yml
ENV SEARXNG_SETTINGS_PATH=/usr/local/searxng/cugachat-settings.yml
COPY --chmod=755 entrypoint.sh /usr/local/searxng/cugachat-entrypoint.sh
ENTRYPOINT ["/usr/local/searxng/cugachat-entrypoint.sh"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
