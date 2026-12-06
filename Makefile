.PHONY: all web build test check run dev docker clean up down logs

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
DATA    ?= $(CURDIR)/data
ADDR    ?= 127.0.0.1:8090

all: build

web:
	cd web && npm ci --no-audit --no-fund --ignore-scripts && npm run build

# Builds the single binary with the web app embedded.
build: web
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/cugachat ./cmd/cugachat

check:
	cd web && npm run check && npm test
	go vet ./...

test: check
	go test -race ./...

# Runs locally on http://localhost:8090 (override with ADDR=...) with data in ./data.
run: build
	@mkdir -p $(DATA)
	@test -f $(DATA)/.secret || openssl rand -base64 32 > $(DATA)/.secret
	CUGACHAT_DATA_DIR=$(DATA) CUGACHAT_SECRET_KEY_FILE=$(DATA)/.secret CUGACHAT_ADDR=$(ADDR) ./bin/cugachat serve

# Frontend hot reload: run `make run` in one terminal and this in another (http://localhost:5173).
dev:
	cd web && npm run dev

# Full stack in Docker as in production (app + its own SearXNG), minus Caddy.
# Builds both images from this checkout; app at http://localhost:8090
# (LOCAL_PORT=... to change). Data lives in the cugachat-local_* volumes.
# An older checkout's deploy/secrets/cugachat_secret keeps being used, so a
# saved API key still decrypts; otherwise the key lives in a volume.
LOCAL = cd deploy && env CUGACHAT_BIND=127.0.0.1 CUGACHAT_PORT=$${LOCAL_PORT:-8090} \
	$$([ -f secrets/cugachat_secret ] && echo CUGACHAT_KEYS=./secrets) \
	docker compose -f compose.yml -f compose.local.yml --env-file .env.local

up: deploy/.env.local
	$(LOCAL) up -d --build --wait
	@$(LOCAL) logs cugachat | grep -o 'setup_token=[^ ]*' | tail -1 || true
	@echo "CugaChat: http://localhost:$${LOCAL_PORT:-8090}  (make logs / make down)"

down:
	$(LOCAL) down

logs:
	$(LOCAL) logs -f

deploy/.env.local:
	printf 'TZ=%s\n' "$$(readlink /etc/localtime | sed 's|.*zoneinfo/||')" > $@

docker:
	docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=$(VERSION) -t cugachat:$(VERSION) .

clean:
	rm -rf bin web/dist
