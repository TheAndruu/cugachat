# CougarChat

A private, self-hosted AI chat for a family or small group. It has the simplicity of Chatbox, but you own everything:

- **No telemetry, no third parties.** The app makes outbound requests only to your inference provider, your own SearXNG, and web pages a user asks it to read. There are no CDNs or analytics, and no external fonts.
- **Your keys, your models.** You bring your own DeepInfra key. The admin picks which models everyone sees.
- **Zero data retention by default.** Only models DeepInfra hosts itself under ZDR can be enabled. This is enforced on the server, and models that lose ZDR are switched off automatically during the daily sync.
- **Your data.** Accounts, chats and attachments live in one SQLite file on your hardware. Each user can export their chats as JSON at any time.

Features include separate accounts set up by the admin, chats synced across devices, full-text search, folders, pinning, and a 30-day trash. Messages can be edited and replies regenerated, with a version switcher for each. Optional web search and link reading go through your own SearXNG. You can attach images (for vision models), PDFs and text files. There are per-user usage and cost stats, light/dark mode, and the app installs to a phone home screen.

## How it fits together

```
 phones/laptops on home Wi-Fi ──HTTPS──▶ caddy :443 ──▶ cougarchat :8080 ──▶ api.deepinfra.com
   https://chat.example.com                               │  SQLite + uploads in /data
                                                          └──▶ searxng :8080 ──▶ search engines
```

- **cougarchat** is one Go binary with the web app embedded. It runs on a distroless, non-root, read-only image of about 30 MB, built for both amd64 and arm64.
- **searxng** is the official SearXNG image with this repo's `deploy/searxng/settings.yml` baked in, built by CI as `cougarchat-searxng`. It runs as its own container, reachable only by the app. It isn't merged into the app image because:
  - it's Python, which would rule out a distroless app image;
  - it ships rolling releases;
  - its engines break whenever search sites change, so it needs prompt updates on its own schedule.
- **caddy** serves your chosen name (e.g. `https://chat.example.com`) on your home network with a real Let's Encrypt certificate. It's a Caddy build with the deSEC DNS plugin, built by CI as `cougarchat-caddy`. The certificate is issued and renewed through DNS, so **nothing is reachable from the internet**. Don't forward any ports on your router.

Replies are generated in the background on the server. If a phone locks halfway through an answer, the reply keeps going and is saved, and the phone picks it up when it reconnects.

## Try it locally first

```sh
make up      # builds both images from this checkout and runs app + SearXNG as in production
             # → http://localhost:8090 (prints the setup token)
make logs    # follow logs
make down    # stop (data is kept in the cougarchat-local_* Docker volumes)
```

`make up` runs the same compose file as production, with `deploy/compose.local.yml` layered on top. The overlay builds the images locally instead of pulling them, publishes the app on localhost, and leaves Caddy out (plain HTTP). Web search works with no setup: turn it on in **Admin → Web search**.

## Deploy

The examples below use `chat.example.com` for the name people open, `example.com` for a domain you own, and `192.168.1.50` for the server's LAN address. Substitute your own.

You'll need:
- An always-on machine with Docker and the Compose plugin (`docker compose`). Any amd64 or arm64 Linux box works, including small boards; no GPU is used. On a single-board computer, prefer SSD/NVMe storage over an SD card.
- This repo on GitHub (fork or copy it). CI publishes `ghcr.io/<you>/cougarchat`, `-searxng` and `-caddy`.
- A domain you own, with a DNS provider that lets you add A, CNAME and NS records.
- A free [deSEC](https://desec.io) account, used only for the certificate (see below).

### 1. A fixed address for the server

In your router's settings, reserve a LAN IP for the server (often called *DHCP reservation* or *address reservation*), so its address never changes.

### 2. HTTPS without exposing anything

Let's Encrypt only issues a certificate once you prove you control the name. With the DNS challenge it checks for a temporary TXT record at `_acme-challenge.chat.example.com`, so nothing on your network has to be reachable from the internet. Caddy writes that record through deSEC's API. Your domain can stay with its current DNS provider: only the challenge name is pointed at deSEC.

**At deSEC:**
1. Create an account. Under **Domains**, add a subdomain of your domain that will be used only for challenges, e.g. `acme.example.com`. deSEC then shows the nameservers to delegate it to (`ns1.desec.io` and `ns2.desec.org`).
2. Under **Token management**, create a token. If offered, restrict it to that domain. This goes in `.env` as `DESEC_TOKEN`.

**At your DNS provider:**

| Type | Host | Value |
|---|---|---|
| A | `chat` | `192.168.1.50` (the server's reserved IP) |
| NS | `acme` | `ns1.desec.io.` |
| NS | `acme` | `ns2.desec.org.` |
| CNAME | `_acme-challenge.chat` | `_acme-challenge.acme.example.com.` |

Leave your other records alone. DNSSEC for the delegated subdomain is optional and not needed for this.

Caddy then gets and renews the certificate by itself: it writes the TXT record at deSEC, and Let's Encrypt follows the CNAME to check it.

Other options:
- **A free `dedyn.io` name** at deSEC instead of a delegated subdomain. Point the CNAME at `_acme-challenge.<name>.dedyn.io.` and skip the NS records. (deSEC had paused new `dedyn.io` sign-ups at the time of writing.)
- **A DNS provider with its own API** (Cloudflare, Route 53 and others): swap the deSEC plugin in `deploy/caddy/` for that provider's Caddy DNS plugin and adjust the `tls` block in the `Caddyfile`.

### 3. Install

The server doesn't need a git checkout, only these files from `deploy/`. Copy them from your computer (`server` is your server's SSH name):

```sh
ssh server 'sudo mkdir -p /opt/cougarchat && sudo chown $USER /opt/cougarchat'
scp deploy/compose.yml deploy/.env.example deploy/update.sh deploy/systemd/cougarchat-update.* server:/opt/cougarchat/
```

Then on the server:

```sh
cd /opt/cougarchat
cp .env.example .env    # replace OWNER in the three image names; set TZ, COUGARCHAT_HOST,
                        # ACME_CHALLENGE_DOMAIN and DESEC_TOKEN
sed -i "s/^SEARXNG_SECRET=.*/SEARXNG_SECRET=$(openssl rand -hex 32)/" .env
chmod 600 .env
mkdir -p secrets && openssl rand -base64 32 > secrets/cougarchat_secret
sudo chown 65532:65532 secrets/cougarchat_secret && sudo chmod 400 secrets/cougarchat_secret

docker compose up -d
docker compose logs cougarchat | grep setup_token
docker compose logs -f caddy | grep -i certificate   # "certificate obtained successfully"
```

The first certificate takes about 15–20 minutes. Caddy deliberately waits that long after writing the TXT record, because deSEC's second nameserver can lag by several minutes and Let's Encrypt checks from several places. Renewals happen in the background, so the wait only matters once.

Open `https://chat.example.com` on a device on your Wi-Fi, paste the setup token and create the admin account. Then, under **Admin**:

1. **Models:** paste your DeepInfra API key (models sync automatically; **Sync models** refreshes them and their prices), and enable a few ZDR models. Pick a small, cheap model for chat titles.
2. **Web search:** turn it on. The SearXNG URL is already `http://searxng:8080`; press **Test** to check it. **Show stats** lists each search engine with its reliability, speed and any errors (blocked, timeouts).
3. **Users:** add each person. Each one gets a temporary password and chooses their own at first sign-in.

On phones, open the URL, then use **Share → Add to Home Screen** (iOS) or **Install app** (Android). It only works on your home network. On cellular the name points at a private address that goes nowhere, by design.

`secrets/cougarchat_secret` encrypts the DeepInfra key in the database. It's deliberately kept outside the data volume, so a copy of the database or its backups doesn't expose the key. Keep the file safe: without it, the admin just has to re-enter the API key.

If your GHCR packages are private, run `docker login ghcr.io` on the server with a token that has only `read:packages`. Making the three packages public (each package's settings on GitHub → **Change visibility**) avoids that, and public packages don't count against GitHub's storage limits. They contain no secrets: keys, tokens and chats live only on your server.

### Troubleshooting

- **The name doesn't load at home:** run `nslookup chat.example.com`. If it doesn't return the server's LAN IP, your router or DNS filter is blocking public names that point to private IPs ("DNS rebinding protection"). Allow your domain there.
- **No certificate after half an hour:** check `docker compose logs caddy`. An `NXDOMAIN` for the TXT record usually means the CNAME or NS records are missing or haven't propagated yet; `dig NS acme.example.com` and `dig CNAME _acme-challenge.chat.example.com` should show them.
- **Running on a Mac with Docker Desktop:** turn on **Settings → Advanced → Allow privileged port mapping**. Without it, ports 80 and 443 only answer on `localhost`, and other devices get "connection closed". The systemd timer below is Linux-only; on a Mac, run `./update.sh` yourself or schedule it with launchd.

## Staying up to date (unattended)

Updates happen in two places. The server never builds anything and never needs the source code.

**On GitHub:**
- **Dependabot** (`.github/dependabot.yml`, built into GitHub) opens PRs for Go modules, npm packages, Caddy and its deSEC plugin, the Docker base images (pinned by digest), SearXNG (checked daily) and GitHub Actions. `ci.yml` tests every PR, and its last job merges patch, minor and digest updates only after every check has passed; majors wait for you. This works on a private repo with GitHub Free, which has no auto-merge or enforced branch protection.
- **`release.yml`** runs on every push to `master`, and nightly at 08:00 UTC. The nightly run is needed because GitHub doesn't start workflows for merges made by a workflow; it releases `master` only if that commit isn't `:stable` yet. Each release:
  - builds all three images for amd64 and arm64;
  - smoke-tests SearXNG (it must start and answer the JSON API) and Caddy (plugin present, config valid, proxies over HTTPS);
  - scans all three images with Trivy, failing on fixable HIGH or CRITICAL issues;
  - only then moves `:stable`.
- **`scan.yml`** re-scans the `:stable` images every Monday, because new CVEs turn up in old software. A failure shows up as a failed run, and GitHub emails you.

**On the server**, a nightly timer runs `update.sh`, which:
1. pulls the three `:stable` images. Every image the server runs has been tested and scanned by your CI;
2. recreates the containers that changed;
3. waits for their healthchecks;
4. **rolls back** any service that comes up unhealthy, and remembers the bad image so it won't retry it until CI publishes a newer one.

```sh
sudo cp /opt/cougarchat/cougarchat-update.* /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now cougarchat-update.timer
journalctl -u cougarchat-update             # what happened last night
/opt/cougarchat/update.sh --rollback        # go back to the previous version (and stay there)
```

No container is given the Docker socket. The updater runs on the host. If `compose.yml` itself ever changes in this repo, copy the new file over; that's the only manual step.

### One-time GitHub setup
1. **Settings → Code security:** turn on **Dependabot security updates**.
2. **Settings → Actions → General:** give workflows read and write permission, so release can push to GHCR and CI can merge Dependabot PRs.
3. After the first release, optionally make the three packages public (see **Install**) so servers can pull without logging in.

No auto-merge setting or branch protection is needed, so this works on a private repo with GitHub Free (Actions minutes for private repos are limited on the free plan; a public repo has no limit). Untested code still can't reach the server: `release.yml` runs every test, smoke test and scan on `master` before moving `:stable`, and servers only pull `:stable`.

## Backups, restore and moving servers

- A consistent SQLite snapshot is written nightly around 3 am (server time, `TZ`) to `/data/backups`, keeping one per day for the last 14 days. Admins can also press **Admin → System → Back up now**. Copy the backups off the device, for example with restic, rsync or a NAS.
- Uploads live in `/data/uploads`.
- To restore a snapshot:
  ```sh
  docker compose stop cougarchat
  docker run --rm -v cougarchat_cougarchat-data:/data -v "$PWD":/in alpine \
    sh -c 'cp /in/cougarchat-YYYYMMDD-HHMMSS.db /data/cougarchat.db && rm -f /data/cougarchat.db-wal /data/cougarchat.db-shm && chown 65532:65532 /data/cougarchat.db'
  docker compose start cougarchat
  ```
- To move to a new server, copy `/opt/cougarchat` (including `.env` and `secrets/`) and the `cougarchat-data` volume (`caddy-data` too, to skip re-issuing the certificate). Reserve the new machine's IP and update the `chat` A record if it changed, then run `docker compose up -d`.
- If someone forgets their password, an admin resets it in **Admin → Users**. If the admin is locked out: `docker compose exec cougarchat /cougarchat reset-password <username>`.

## Privacy and security notes

- Passwords are hashed with argon2id. Sessions use HttpOnly, SameSite cookies that last 90 days and extend with use. Failed logins are rate-limited.
- State-changing API calls must carry a custom header, so cross-site requests are refused. A strict CSP is set: no inline scripts and no external images, which also blocks tracking pixels in model output.
- Link reading is protected against SSRF. Every connection is checked against the IP actually dialed, so it can't reach your router, other containers, CGNAT/VPN ranges (`100.64.0.0/10`) or any private range, even through redirects or DNS rebinding.
- Photos are downscaled and re-encoded in the browser before upload, which strips EXIF data including GPS location.
- Users only ever see their own chats and files. Admins manage accounts but have no UI for reading other people's chats. Anyone with root on the host can still read the database, as with any self-hosted app.

## Development

```sh
make test     # svelte-check, vitest, go vet, go test -race
make up       # full stack in Docker (app + SearXNG), http://localhost:8090
make run      # just the Go binary, http://localhost:8090, data in ./data (no web search)
make dev      # in a second terminal: Vite with hot reload on :5173 (API proxied to :8090)
make docker   # multi-arch image build
```

Layout: `cmd/cougarchat` (entry point), `internal/` (`store`, `auth`, `chat`, `provider/deepinfra`, `tools/{search,fetch}`, `attach`, `httpapi`), `web/` (Svelte 5 + Tailwind), `deploy/` (compose files, SearXNG and Caddy images, updater, systemd timer).

Configuration is through environment variables: `COUGARCHAT_SECRET_KEY` or `COUGARCHAT_SECRET_KEY_FILE` (required), `COUGARCHAT_DATA_DIR` (default `/data`), `COUGARCHAT_ADDR` (default `:8080`), `COUGARCHAT_COOKIE_SECURE` (`auto`, `true` or `false`), `COUGARCHAT_LOG_LEVEL`, and `TZ`.

### Adding an inference provider

DeepInfra is the only provider today, but the code is set up for more (e.g. OpenRouter). A provider is a package under `internal/provider/` that implements `provider.Provider`: its name and key help (`Info`), streaming chat (`ChatStream`, usually via the shared `provider.OpenAICompat` client) and its model list (`ListModels`, which must only mark a model ZDR when the provider guarantees it). List it in `provider.NewRegistry(...)` in `cmd/cougarchat/main.go`. The admin screen then shows a key card for it, **Sync models** includes it, and its enabled models join the same list everyone picks from.
