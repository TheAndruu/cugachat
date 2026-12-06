# syntax=docker/dockerfile:1
# Multi-arch build (linux/amd64, linux/arm64 for boards like a Pi or Jetson). Build stages run
# on the build machine's native arch and cross-compile; the runtime image is
# distroless (no shell, no package manager) and runs as a non-root user.
# Base images are pinned by digest; Dependabot opens PRs when they change.

FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:454d0b047f8c94058fee4e5c4c05c6ff84eb61989321c334cbb6f343f295a9eb AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund --ignore-scripts
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/embed.go
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/cougarchat ./cmd/cougarchat \
 && mkdir -p /out/data /out/keys

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/cougarchat /cougarchat
COPY --from=build --chown=65532:65532 /out/data /data
# The key that encrypts provider API keys is created here on first start.
# compose.yml gives it its own volume, apart from /data, so backups of the
# database never include it.
COPY --from=build --chown=65532:65532 /out/keys /keys
# The deploy files travel with the image: the install copies them out, and
# update.sh picks up a new compose.yml from each :stable image it pulls.
COPY deploy/compose.yml deploy/update.sh deploy/.env.example /deploy/
COPY LICENSE NOTICE /usr/share/doc/cougarchat/
ENV COUGARCHAT_DATA_DIR=/data \
    COUGARCHAT_ADDR=:8080 \
    COUGARCHAT_SECRET_KEY_FILE=/keys/cougarchat_secret
VOLUME ["/data"]
EXPOSE 8080
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 CMD ["/cougarchat", "healthcheck"]
ENTRYPOINT ["/cougarchat"]
CMD ["serve"]
