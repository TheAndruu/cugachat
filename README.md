# CougarChat

A private, self-hosted AI chat for a family or small group. It has the simplicity of Chatbox, but you own everything:

- **No telemetry, no third parties.** The app makes outbound requests only to your inference provider, your own SearXNG, and web pages a user asks it to read. There are no CDNs or analytics, and no external fonts.
- **Your keys, your models.** You bring your own DeepInfra key. The admin picks which models everyone sees.
- **Zero data retention by default.** Only models DeepInfra hosts itself under ZDR can be enabled. This is enforced on the server, and models that lose ZDR are switched off automatically during the daily sync.
- **Your data.** Accounts, chats and attachments live in one SQLite file on your hardware. Each user can export their chats as JSON at any time.

Features include separate accounts set up by the admin, chats synced across devices, full-text search, folders, pinning, and a 30-day trash. Messages can be edited and replies regenerated, with a version switcher for each. Optional web search and link reading go through your own SearXNG. You can attach images (for vision models), PDFs and text files. There are per-user usage and cost stats, light/dark mode, and the app installs to a phone home screen.

## How it fits together

```
 phones/laptops on your Wi-Fi ──HTTPS──▶ caddy :443 ─┐   (optional; without it,
   https://chat.example.com                          │    http://<server-ip>:8080)
                                                     ▼
                             cougarchat :8080 ──▶ api.deepinfra.com
                                  │  SQLite, uploads in /data
                                  └──▶ searxng :8080 ──▶ search engines
```

- **cougarchat** is one Go binary with the web app embedded. It runs on a distroless, non-root, read-only image of about 30 MB, built for both amd64 and arm64.
- **searxng** is the official SearXNG image with this repo's `deploy/searxng/settings.yml` baked in, published as `cougarchat-searxng`. It runs as its own container, reachable only by the app. It isn't merged into the app image because:
  - it's Python, which would rule out a distroless app image;
  - it ships rolling releases;
  - its engines break whenever search sites change, so it needs prompt updates on its own schedule.
- **caddy** (optional) serves your chosen name, e.g. `https://chat.example.com`, with a real Let's Encrypt certificate. It's a Caddy build with DNS plugins for DuckDNS, Cloudflare and deSEC, published as `cougarchat-caddy`. The certificate is issued and renewed through DNS, so **nothing is reachable from the internet**. Don't forward any ports on your router.

Replies are generated in the background on the server. If a phone locks halfway through an answer, the reply keeps going and is saved, and the phone picks it up when it reconnects.

## Install

You need an always-on machine with Docker and the Compose plugin (`docker compose`). Any amd64 or arm64 Linux box works, including small boards; no GPU is used. On a single-board computer, prefer SSD/NVMe storage over an SD card. A Mac with Docker Desktop is fine for trying it out. You don't need the source code or a GitHub account.

```sh
mkdir -p ~/cougarchat && cd ~/cougarchat
# The three deploy files ship inside the app image; copy them out:
docker create --name cougarchat-files ghcr.io/theandruu/cougarchat:stable
docker cp cougarchat-files:/deploy/. . && docker rm cougarchat-files
cp .env.example .env        # optional: set TZ and the port
docker compose up -d
docker compose logs cougarchat | grep setup_token
```

(The same files, `compose.yml`, `update.sh` and `env.example`, are also attached to the [latest release](https://github.com/theandruu/cougarchat/releases/latest).)

Open `http://<server-ip>:8080`, paste the setup token and create the admin account. Then, under **Admin**:

1. **Models:** paste your DeepInfra API key (models sync automatically; **Sync models** refreshes them and their prices), and enable a few ZDR models. Pick a small, cheap model for chat titles.
2. **Web search:** turn it on. The SearXNG URL is already `http://searxng:8080`; press **Test** to check it. **Show stats** lists each search engine with its reliability, speed and any errors (blocked, timeouts).
3. **Users:** add each person. Each one gets a temporary password and chooses their own at first sign-in.

In your router's settings, reserve the server's LAN IP (*DHCP reservation* or *address reservation*) so its address never changes.

Plain HTTP works for chatting, but traffic on your Wi-Fi isn't encrypted and phones can't install it as an app. For that, add HTTPS.

The app creates the key that encrypts your DeepInfra key on first start. It lives in its own `cougarchat-keys` volume, separate from the data, so database backups never contain it. Keep a copy somewhere safe (`docker compose cp cougarchat:/keys/cougarchat_secret .`); without it, the admin just has to re-enter the API key.

## HTTPS (optional)

Let's Encrypt only issues a certificate once you prove you control the name. With the DNS challenge, Caddy writes a temporary TXT record at your DNS provider through its API, and Let's Encrypt checks it. Let's Encrypt never connects to your network, so the name can point at a private LAN IP. The examples use `192.168.1.50` for the server's reserved IP.

Pick one of the options below, add its lines to `.env`, then:

```sh
docker compose up -d
docker compose logs -f caddy | grep -i "certificate obtained"
```

Open `https://<your name>` on a device on your Wi-Fi. On phones use **Share → Add to Home Screen** (iOS) or **Install app** (Android). It only works on your home network: on cellular the name points at a private address that goes nowhere, by design.

Every option starts with these lines (`COUGARCHAT_BIND` stops the plain HTTP port from answering anything but the server itself, so everyone comes in through HTTPS):

```sh
COMPOSE_PROFILES=https
COUGARCHAT_BIND=127.0.0.1
```

### DuckDNS: free, no domain needed

1. Sign in at [duckdns.org](https://www.duckdns.org), add a subdomain (e.g. `ourchat`), type the server's LAN IP into its **current ip** field and press **update ip**. Don't install DuckDNS's IP-updater script: it would replace the LAN IP with your public one.
2. Add to `.env`:
   ```sh
   COUGARCHAT_HOST=ourchat.duckdns.org
   DNS_PROVIDER=duckdns
   DUCKDNS_TOKEN=<the token on your DuckDNS page>
   ```

The first certificate usually takes a few minutes. DuckDNS is run by volunteers and has occasional outages; renewals simply retry.

### Your own domain on Cloudflare

1. In the domain's DNS, add an A record `chat` → `192.168.1.50` with the proxy **off** (grey cloud, "DNS only"). Cloudflare's proxy can't reach a LAN address.
2. Create an API token: **My Profile → API Tokens → Create Token → "Edit zone DNS"** template, limited to that domain.
3. Add to `.env`:
   ```sh
   COUGARCHAT_HOST=chat.example.com
   DNS_PROVIDER=cloudflare
   CLOUDFLARE_API_TOKEN=<the token>
   ```

The first certificate usually takes about a minute.

### Your own domain anywhere else, through deSEC

For DNS hosts without an API Caddy supports. Your domain stays where it is; only the challenge name is handed to deSEC (free).

1. At [deSEC](https://desec.io), under **Domains**, add a subdomain used only for challenges, e.g. `acme.example.com`. Under **Token management**, create a token, ideally restricted to that domain.
2. At your DNS provider:

   | Type | Host | Value |
   |---|---|---|
   | A | `chat` | `192.168.1.50` |
   | NS | `acme` | `ns1.desec.io.` |
   | NS | `acme` | `ns2.desec.org.` |
   | CNAME | `_acme-challenge.chat` | `_acme-challenge.acme.example.com.` |

3. Add to `.env`:
   ```sh
   COUGARCHAT_HOST=chat.example.com
   DNS_PROVIDER=desec
   DESEC_TOKEN=<the token>
   ACME_CHALLENGE_DOMAIN=_acme-challenge.acme.example.com
   ```

The first certificate takes about 15–20 minutes: Caddy waits that long after writing the record, because deSEC's second nameserver can lag by several minutes. Renewals happen in the background.

(A free `<name>.dedyn.io` name at deSEC also works, without the NS records, but deSEC had paused new sign-ups for those at the time of writing.)

Note that every certificate Let's Encrypt issues is published in public Certificate Transparency logs, so the name (not its IP or anything behind it) becomes publicly visible.

### Troubleshooting

- **The name doesn't load at home:** run `nslookup <your name>`. If it doesn't return the server's LAN IP, your router or DNS filter is blocking public names that point to private IPs ("DNS rebinding protection"). Allow your domain there.
- **No certificate after half an hour:** check `docker compose logs caddy`. An `NXDOMAIN` for the TXT record usually means a DNS record is missing or hasn't propagated yet (`dig CNAME _acme-challenge.chat.example.com`).
- **Running on a Mac with Docker Desktop:** turn on **Settings → Advanced → Allow privileged port mapping**. Without it, ports 80 and 443 only answer on `localhost`, and other devices get "connection closed".

## Staying up to date (unattended)

On a Linux server, turn on the nightly updater once:

```sh
sudo ./update.sh --install-timer
journalctl -u cougarchat-update      # what happened last night
./update.sh --rollback               # go back to the previous version (and stay there)
```

(On a Mac there's no systemd: run `./update.sh` yourself, or schedule it with launchd.)

Each night `update.sh`:
1. pulls the three `:stable` images. CI only moves `:stable` after every test, smoke test and vulnerability scan passes;
2. takes `compose.yml` from the new app image. If it changed (and validates with your `.env`), it replaces the local copy, keeping the old one for rollback. Your settings live in `.env`, which is never touched;
3. recreates what changed and waits for the healthchecks;
4. **rolls back** everything that changed, `compose.yml` included, if anything comes up unhealthy, and remembers the bad image so it won't retry it until a newer one is published;
5. updates itself and `.env.example` from the same image.

No container is given the Docker socket. The updater runs on the host.

**Upgrading an older install** (one with a `secrets/` folder and a `compose.yml` that always starts Caddy): copy the new `update.sh` out of the image once (`docker create`/`docker cp` as in **Install**, keeping your `.env`), then run `./update.sh`. It adds `COUGARCHAT_KEYS=./secrets` and, if you use HTTPS, `COMPOSE_PROFILES=https` to `.env` so nothing changes for you, then switches to the new `compose.yml`.

### Running your own build

By default you run the images this repo's CI publishes. To build your own (e.g. from a fork), point `COUGARCHAT_IMAGE`, `SEARXNG_IMAGE` and `CADDY_IMAGE` in `.env` at `ghcr.io/<you>/...`. In your fork:

- **Dependabot** (`.github/dependabot.yml`) opens PRs for Go modules, npm packages, Caddy and its DNS plugins, the Docker base images (pinned by digest), SearXNG (checked daily) and GitHub Actions. `ci.yml` tests every PR, and its last job merges patch, minor and digest updates once every check has passed; majors wait for you. This works on a private repo with GitHub Free, which has no auto-merge or enforced branch protection.
- **`release.yml`** runs on every push to `master`, and nightly at 08:00 UTC (GitHub doesn't start workflows for merges made by a workflow, so the nightly run releases those). Each release builds all three images for amd64 and arm64, smoke-tests SearXNG and Caddy, scans all three with Trivy (failing on fixable HIGH or CRITICAL issues), and only then moves `:stable` and updates the `stable` GitHub Release's files.
- **`scan.yml`** re-scans the `:stable` images every Monday, because new CVEs turn up in old software. A failure shows up as a failed run, and GitHub emails you.

One-time setup in the fork:
1. **Settings → Code security:** turn on **Dependabot security updates**.
2. **Settings → Actions → General:** give workflows read and write permission, so release can push images and CI can merge Dependabot PRs.
3. After the first release, make the three packages public (each package's settings → **Change visibility**), so servers can pull without logging in. They contain no secrets: keys, tokens and chats live only on your server.

## Try it from source

```sh
make up      # builds both images from this checkout and runs app + SearXNG as in production
             # → http://localhost:8090 (prints the setup token)
make logs    # follow logs
make down    # stop (data is kept in the cougarchat-local_* Docker volumes)
```

`make up` runs the production `compose.yml` with `deploy/compose.local.yml` layered on top, which builds the images locally instead of pulling them. Caddy stays off (plain HTTP on localhost).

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
- To move to a new server, copy the install folder (`compose.yml`, `.env`, `update.sh`, and `secrets/` if you have one) and the `cougarchat-data` and `cougarchat-keys` volumes (`caddy-data` too, to skip re-issuing the certificate). Reserve the new machine's IP and update your DNS record if it changed, then run `docker compose up -d`.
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

Layout: `cmd/cougarchat` (entry point), `internal/` (`store`, `auth`, `chat`, `provider/deepinfra`, `tools/{search,fetch}`, `attach`, `httpapi`), `web/` (Svelte 5 + Tailwind), `deploy/` (compose files, SearXNG and Caddy images, updater).

Configuration is through environment variables: `COUGARCHAT_SECRET_KEY`, or `COUGARCHAT_SECRET_KEY_FILE` (created with a random key if it doesn't exist; the image uses `/keys/cougarchat_secret`), `COUGARCHAT_DATA_DIR` (default `/data`), `COUGARCHAT_ADDR` (default `:8080`), `COUGARCHAT_COOKIE_SECURE` (`auto`, `true` or `false`), `COUGARCHAT_LOG_LEVEL`, and `TZ`.

### Adding an inference provider

DeepInfra is the only provider today, but the code is set up for more (e.g. OpenRouter). A provider is a package under `internal/provider/` that implements `provider.Provider`: its name and key help (`Info`), streaming chat (`ChatStream`, usually via the shared `provider.OpenAICompat` client) and its model list (`ListModels`, which must only mark a model ZDR when the provider guarantees it). List it in `provider.NewRegistry(...)` in `cmd/cougarchat/main.go`. The admin screen then shows a key card for it, **Sync models** includes it, and its enabled models join the same list everyone picks from.
