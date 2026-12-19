# Developing CugaChat

Technical notes for working on the code. To run CugaChat, see the [README](README.md).

## Run from source

```sh
make up       # builds the app and SearXNG images from this checkout and runs them
              # as in production (plain HTTP) → http://localhost:8090, prints the setup token
make logs     # follow logs
make down     # stop (data is kept in the cugachat-local_* Docker volumes)

make test     # svelte-check, vitest, go vet, go test -race
make run      # just the Go binary, http://localhost:8090, data in ./data (no web search)
make dev      # in a second terminal: Vite with hot reload on :5173 (API proxied to :8090)
make docker   # multi-arch image build
```

`make up` runs `deploy/compose.yml` with `deploy/compose.local.yml` layered on top. The overlay builds the images locally instead of pulling them, and the Makefile limits the app to localhost.

## Layout

- `cmd/cugachat`: the entry point.
- `internal/`:
  - `store`: SQLite, migrations, backups
  - `auth`: passwords, sessions
  - `chat`: generation, summaries, titles
  - `provider/deepinfra`: the inference provider
  - `tools/{search,fetch}`: web search and link reading
  - `attach`: uploads
  - `stt`: the client for an OpenAI-compatible speech-to-text server
  - `tts`: the client for an OpenAI-compatible text-to-speech server
  - `httpapi`: the JSON API
- `web/`: the Svelte 5 and Tailwind frontend, embedded into the binary.
- `deploy/`:
  - `compose.yml`, `update.sh` and `.env.example`, which ship inside the app image;
  - the SearXNG image (`deploy/searxng`) and the Caddy image (`deploy/caddy`).

## Configuration

The app reads these environment variables:

| Variable | Meaning |
|---|---|
| `CUGACHAT_SECRET_KEY` | The master key, given directly. |
| `CUGACHAT_SECRET_KEY_FILE` | A file holding the master key. A random key is created there if the file doesn't exist. The image uses `/keys/cugachat_secret`. |
| `CUGACHAT_DATA_DIR` | Default `/data`. |
| `CUGACHAT_ADDR` | Default `:8080`. |
| `CUGACHAT_COOKIE_SECURE` | `auto` (the default), `true` or `false`. |
| `CUGACHAT_LOG_LEVEL` | Log level. |
| `TZ` | Timezone. |

The master key encrypts provider API keys at rest. It's kept out of the data volume, so database backups never contain it.

The deployment's own settings, such as the HTTPS profile, DNS provider and ports, are documented in `deploy/.env.example`.

## How images are built and released

- **`ci.yml`** runs on every PR. It checks:
  - the frontend and the Go code;
  - the Caddy build;
  - the deploy files (`compose.yml` in both modes, and that `update.sh` parses);
  - the images: a multi-arch build, plus smoke tests for SearXNG and Caddy.

  Its last job merges Dependabot's patch, minor and digest updates once every check passes; major updates wait for a human. This replaces GitHub's auto-merge, which private repos on GitHub Free don't have.
- **Dependabot** (`.github/dependabot.yml`) opens PRs for:
  - Go modules and npm packages;
  - Caddy and its DNS plugins;
  - Docker base images, which are pinned by digest;
  - SearXNG, checked daily;
  - GitHub Actions.

  Node stays on even-numbered LTS releases. When moving to a new one, also change `node-version` in `ci.yml`.
- **`release.yml`** runs on every push to `master`, and nightly at 08:00 UTC. The nightly run exists because merges made by a workflow don't trigger other workflows; it releases `master` if that commit isn't `:stable` yet. Each release:
  1. builds the three images for amd64 and arm64;
  2. smoke-tests SearXNG and Caddy;
  3. scans all three with Trivy, failing on fixable HIGH or CRITICAL issues;
  4. moves `:stable`;
  5. publishes a GitHub Release with a changelog (the commit subjects since the last release, from `.github/release-notes.sh`) and the deploy files.

  Versions are automatic: the UTC date plus the commit, like `2026.12.18-99a08d1`. The app, the image tags and the GitHub Release all use the same one. The `stable` git tag marks the last released commit, where the next changelog starts. Pushing a tag like `v1.2.3` releases that commit under the tag's name instead (other `v…` tags fail the run before anything is built), and moves `:stable` to it, so don't tag an old commit.
- **`scan.yml`** re-scans the `:stable` images every Monday.

### How installing works

`cugachat install [folder]` (default `/out`, run via `docker run … -v "$PWD:/out" … install`) copies `compose.yml`, `update.sh` and `.env.example` from `/deploy` in the image into the mounted folder (code in `internal/installer`).
- On a terminal (`-it`), it asks for timezone, port and optional HTTPS settings and writes `.env`. Without a terminal, or with `--no-questions`, it writes defaults.
- An existing `.env` is never changed. Running it again just refreshes the other files.

### How `update.sh` works

Each run:
1. pulls the `:stable` images;
2. copies `/deploy` out of the new app image. If `compose.yml` changed and validates against `.env`, it replaces the local copy;
3. recreates the containers that changed and waits for their healthchecks.

If a healthcheck fails, everything that changed (images and `compose.yml`) is restored, and the rejected image is remembered so later runs skip it.

It replaces itself only with a script that passes `bash -n`.

## Running your own build (forks)

Set `CUGACHAT_IMAGE`, `SEARXNG_IMAGE` and `CADDY_IMAGE` in `.env` to `ghcr.io/<you>/...`.

One-time setup in the fork:
1. **Settings → Code security:** turn on Dependabot security updates.
2. **Settings → Actions → General:** set workflow permissions to read and write.
3. After the first release, make the three packages public. Each package's settings → **Change visibility**.

## Security details

- **Passwords and sessions:**
  - passwords are hashed with argon2id;
  - sessions use HttpOnly, SameSite cookies that last 90 days and extend with use;
  - failed logins are rate-limited.
- **Cross-site protection:**
  - state-changing API calls must carry a custom header, so cross-site requests are refused;
  - a strict CSP is set, with no inline scripts and no external images. This also blocks tracking pixels in model output.
- **Link reading is protected against SSRF.** Every connection is checked against the IP actually dialed. It can't reach private ranges, other containers or CGNAT/VPN ranges (`100.64.0.0/10`), even through redirects or DNS rebinding.
- **Photos** are downscaled and re-encoded in the browser before upload, which strips EXIF data.
- **No container is given the Docker socket.** The updater runs on the host.
- **Hardened containers:** the app and Caddy run as non-root, read-only, distroless containers with all capabilities dropped.

## Speech to text

Admins can turn on a microphone button in the composer under **Admin → Speech**. It works with any OpenAI-compatible server, such as a local whisper server or a provider with zero data retention. The admin sets:

- the base URL (the part before `/audio/transcriptions`, usually ending in `/v1`);
- an optional API key, encrypted at rest like provider keys;
- the model (**Load models** lists them from `GET {base}/models`);
- an optional language and the longest allowed recording.

**Test** transcribes a short built-in clip (`internal/stt/sample.wav`) using the settings on screen, before they are saved.

- **Audio goes through CugaChat.** The browser posts the recording to `POST /api/stt/transcribe`, and the server forwards it with the key. Browsers never see the key or the speech server, and the CSP stays `connect-src 'self'`.
- **A saved key stays with its server.** It's tied to the scheme, host and port it was saved for. To point the base URL at another server, an admin must enter the key again or remove it, so changing the URL can't be used to get at the key. Text to speech works the same way.
- **Nothing is stored or logged.** Audio and transcripts are not kept; only sizes and timings are logged.
- **HTTPS is required.** Browsers allow the microphone only over HTTPS or on localhost. On a plain-HTTP LAN address the button stays hidden. `Permissions-Policy` allows `microphone=(self)`.

## Text to speech

The speaker button under replies is set up on the same page, with its own base URL, optional encrypted key, model, voice and speed. The server needs:

- `POST {base}/audio/speech`, which takes JSON (`model`, `input`, `voice`, `response_format: "mp3"`, and `speed` unless it's 1) and answers with the audio itself;
- `GET {base}/models` for **Load models** (optional);
- `GET {base}/audio/voices` for **Load voices** (optional; not part of OpenAI's API, but Kokoro-FastAPI has it).

How a reply is read:

- `web/src/lib/speech.ts` turns the Markdown into plain text and splits it at sentences into pieces of up to about 350 characters. The first is shorter, so it starts sooner.
- `web/src/lib/speaker.svelte.ts` fetches each piece from `POST /api/tts/speak` while the one before it plays. Only one reply plays at a time. Stopping cancels the request in progress, all the way to the speech server.
- The pieces play from `blob:` URLs, which is why the CSP has `media-src 'self' blob:`.
- iOS only allows sound that starts during a tap, so the player starts a moment of silence at once and reuses the same audio element for every piece.
- As with speech to text, only sizes and timings are logged.

## Adding an inference provider

DeepInfra is the only provider today, but the code is set up for more (e.g. OpenRouter).

1. **Write the provider.** It's a package under `internal/provider/` that implements `provider.Provider`:
   - `Info`: its name and key help;
   - `ChatStream`: streaming chat, usually via the shared `provider.OpenAICompat` client;
   - `ListModels`: its model list. It must only mark a model ZDR when the provider guarantees it.
2. **Register it** in `provider.NewRegistry(...)` in `cmd/cugachat/main.go`.

The admin screen then shows a key card for it, **Sync models** includes it, and its enabled models join the list everyone picks from.
