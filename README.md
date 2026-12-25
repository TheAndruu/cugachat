# CugaChat

A private AI chat for your household, running on your own computer and reachable only on your home network.

It's like ChatGPT or Chatbox, but:

- **Nothing is exposed to the internet.** No ports are opened on your router, so there's nothing for outsiders to find or attack. Only devices on your Wi-Fi can reach it.
- **You own your data.** Accounts, chats and files are stored on your machine, not in someone else's cloud. There's no telemetry, analytics or tracking.
- **You choose the AI models.** Use your own [DeepInfra](https://deepinfra.com) API key and pay only for what you use, run models at home with [Ollama](https://ollama.com) or llama.cpp, or add any other OpenAI-compatible provider. You can have several at once (see [AI providers](#ai-providers)). With DeepInfra, only models that promise *zero data retention* can be turned on unless you decide otherwise: your prompts aren't stored, and they aren't used to train future AI models.

## Features

- **Accounts for everyone.** The admin creates an account for each person. Everyone has their own private chats, which stay in sync across their phone, tablet and computer.
- **Many AI providers:** supports DeepInfra, OpenRouter, Ollama, LM Studio, llama.cpp, vLLM and other OpenAI-compatible servers (see [AI providers](#ai-providers)).
- **Simple chat:** pick a model (with its price and abilities shown), and set how much it should "think" for models that can reason.
- **Web search and reading links.** It can search the web and read pages you link to, through its own private search engine ([SearXNG](https://github.com/searxng/searxng)), so your searches don't go to an ad company.
- **Live Wire, a news feed of your own.** Pick news sites, blogs and feeds, and a model sums up what's new through the day, combining coverage of the same story (see [Live Wire](#live-wire)).
- **Attach photos, PDFs and text files.** Paste or drag them into the message box.
- **Speech to text:** talk instead of type. A microphone button turns speech into text you can edit before sending. It works with any OpenAI-compatible speech-to-text server, including one running on your own computer, so your voice never has to leave the house (see [Speech to text](#speech-to-text)).
- **Text to speech:** listen to replies. A speaker button under each reply reads it aloud, through any OpenAI-compatible text-to-speech server (see [Text to speech](#text-to-speech)).
- **Print or save a reply.** A printer button under each reply opens it as a clean page, to print, save as a PDF or download as Markdown.
- **Organize:** folders, pinned chats, search across all your chats, and a trash that keeps deleted chats for 30 days.
- **Edit and retry:** edit a message or regenerate a reply, and flip between versions.
- **Long chats just work:** when a chat gets too long for a model, older messages are summarized automatically.
- **Costs at a glance:** usage and cost per person and per model.
- **Works like an app on phones** (with HTTPS), with light and dark mode.
- **Keeps itself up to date.** It's meant to run around the clock, so it can update itself every night (one command turns this on; see [Updates](#updates)), picking up security fixes for itself and everything it's built on. Each update is tested and scanned for known vulnerabilities before it's released, and if anything goes wrong after updating, it goes back to the previous version on its own.
- **Nightly backups.**

## Why CugaChat?

Giving everyone in our house their own AI chat subscription would cost around $100 a month. Those services also tend to come with a big tech company keeping our chat history, possibly profiling it for advertising. And anything personal typed into a chat, like a phone number, an address, or a password or API key pasted by accident, could end up in the training data of some future AI model.

I wanted a chat where:

- **my chats follow me** across my phone, tablet and computer;
- **no company collects or profiles** my chat history;
- **nothing I type is used for training**, so my address or phone number won't turn up in the next AI model;
- **everyone in the family has their own account**, without a paid subscription each;
- **I pick the models**, so the family members who don't know the difference (like my wife) don't have to;
- **I bring my own API key** and pay only for what we actually use;
- **web search is built in** for up-to-date answers, without another paid service;
- **it keeps itself up to date** with security fixes, since it's always running and I don't want to babysit it;
- **I can mix providers**, like [Ollama](https://ollama.com) for fully local AI with no outside company involved at all, or [OpenRouter](https://openrouter.ai).

The answer was to host it myself: one server on the home network that keeps everyone's history in one place, without putting it on the internet. A private search engine (SearXNG) is built in for web search. Adding [Tailscale](docs/tailscale.md) covers using it away from home.

Why HTTPS? Browsers only allow some features, like installing a site as an app on a phone or using the microphone, on secure (HTTPS) sites. I also didn't want to install Tailscale on every device at home, since some never leave the house. HTTPS through Caddy gives the best of both: devices at home just work, and Tailscale is there for the ones that travel.

## How it fits together

```
 phones/laptops on your Wi-Fi ──HTTPS──▶ caddy :443 ─┐   (optional; without it,
   https://chat.example.com                          │    http://<server-ip>:8090)
                                                     ▼
                             cugachat :8080 ──▶ api.deepinfra.com and/or your own AI servers
                                  │  SQLite, uploads in /data
                                  └──▶ searxng :8080 ──▶ search engines
```

- **cugachat** is the chat app.
- **searxng** is the private search engine it uses for web search.
- **caddy** (optional) adds HTTPS.

All three run as Docker containers on one always-on machine. The only things that leave your network are requests to online AI providers, web searches, pages you ask it to read, the news sources people follow in Live Wire, and voice recordings or the replies you listen to if you use online speech services.

## What you need

- **An always-on computer** with [Docker](https://docs.docker.com/engine/install/) installed: a mini PC, home server, Raspberry Pi 4/5 or similar. No graphics card needed. (A Mac or Windows PC with Docker Desktop is fine for trying it out.)
- **An AI provider:** a DeepInfra account and API key, or any OpenAI-compatible server, such as Ollama on a computer that can run AI models.
- **For HTTPS:** a free DuckDNS name, or a domain you own (see below).

## Install

In a terminal on that computer:

```sh
mkdir -p ~/cugachat && cd ~/cugachat
docker run --rm -it --pull always --user "$(id -u):$(id -g)" -v "$PWD:/out" ghcr.io/theandruu/cugachat:stable install
```

(On Windows, leave out `--user "$(id -u):$(id -g)"`.)

**For scripts and AI agents:** run the same command without `-it` (or add `--no-questions` after `install`). It then asks nothing: it saves the files with default settings (plain HTTP on port 8090). To set up HTTPS, edit `.env` as described in [Setting up HTTPS](#setting-up-https).

This asks a few questions (timezone, and whether to set up HTTPS now) and saves three files in the folder: `compose.yml`, `update.sh` and your settings in `.env`. Then start CugaChat:

```sh
docker compose up -d
docker compose logs cugachat | grep setup_token
```

The last line prints a one-time **setup token**.

Then:

1. Open the address the installer showed you (`http://<the computer's IP address>:8090`, or your `https://` name) and paste the setup token to create the admin account.
2. **Admin → Models:** add a provider (paste your DeepInfra key, or see [AI providers](#ai-providers) for others) and turn on a few models.
3. **Admin → Web search:** turn it on.
4. **Admin → Speech** (optional): set up speech to text and text to speech; see [Speech to text](#speech-to-text) and [Text to speech](#text-to-speech).
5. **Admin → Users:** add an account for each person. Each gets a temporary password and picks their own when they first sign in.
6. In your router's settings, give the computer a fixed IP address ("DHCP reservation" or "address reservation"), so the address doesn't change.

Your settings live in `.env`, which you can edit any time (then run `docker compose up -d`). Don't edit `compose.yml`: updates replace it.

## HTTP or HTTPS?

**HTTP** (what you have after installing) is the quickest way to try it out. But traffic on your Wi-Fi isn't encrypted, and phones can't install it as an app.

**HTTPS** is recommended for everyday use:
- Traffic between your devices and the server is encrypted.
- On iPhone and Android you can add it to your home screen, and it opens like a regular app.
- The microphone button for [speech to text](#speech-to-text) works.
- You get a friendly address like `https://chat.example.com` instead of an IP address and port.
- It stays local. The certificate is issued without opening anything to the internet, so the server is still only reachable on your Wi-Fi.

There's another way to get HTTPS: keep plain HTTP and use [Tailscale](docs/tailscale.md), which gives the server its own HTTPS address. That can be simpler, as long as you're fine installing Tailscale on every device, including the ones that never leave home.

### Setting up HTTPS

You need a name for the server, and a DNS service that lets CugaChat prove it owns that name to [Let's Encrypt](https://letsencrypt.org) (the free certificate provider). Pick one of the three options below.

If you chose HTTPS during install, your `.env` is already set: just do the DNS step for your option. To add HTTPS later, add the lines below to `.env`. All options start with:

```sh
COMPOSE_PROFILES=https       # turn on HTTPS
CUGACHAT_BIND=127.0.0.1    # close the plain HTTP address
```

After editing `.env`, run `docker compose up -d`, wait for the certificate (times below), and open `https://<your name>`.

#### Option 1: DuckDNS (free, no domain needed)

1. Sign in at [duckdns.org](https://www.duckdns.org) and add a name, e.g. `ourchat`. In **current ip**, type the server's local IP address (e.g. `192.168.1.50`) and press **update ip**. Don't install DuckDNS's updater: it would replace the local address with your public one.
2. Add to `.env`:
   ```sh
   CUGACHAT_HOST=ourchat.duckdns.org
   DNS_PROVIDER=duckdns
   DUCKDNS_TOKEN=<token from your DuckDNS page>
   ```

The first certificate takes a few minutes.

#### Option 2: Your own domain, on Cloudflare

1. In Cloudflare's DNS settings, add an **A** record: name `chat`, value the server's local IP. Turn the proxy **off** (grey cloud).
2. Create an API token: **My Profile → API Tokens → Create Token → Edit zone DNS**, limited to your domain.
3. Add to `.env`:
   ```sh
   CUGACHAT_HOST=chat.example.com
   DNS_PROVIDER=cloudflare
   CLOUDFLARE_API_TOKEN=<your token>
   ```

The first certificate takes about a minute.

#### Option 3: Your own domain, anywhere else (via deSEC)

For domains whose DNS provider CugaChat can't update directly. Your domain stays where it is, and a free [deSEC](https://desec.io) account handles only the certificate check.

1. At deSEC, add a domain such as `acme.example.com`, and create a token for it.
2. At your DNS provider, add these records:

   | Type | Name | Value |
   |---|---|---|
   | A | `chat` | the server's local IP |
   | NS | `acme` | `ns1.desec.io.` |
   | NS | `acme` | `ns2.desec.org.` |
   | CNAME | `_acme-challenge.chat` | `_acme-challenge.acme.example.com.` |

3. Add to `.env`:
   ```sh
   CUGACHAT_HOST=chat.example.com
   DNS_PROVIDER=desec
   DESEC_TOKEN=<your token>
   ACME_CHALLENGE_DOMAIN=_acme-challenge.acme.example.com
   ```

The first certificate takes about 15–20 minutes.

#### Good to know

- Certificates renew automatically.
- On cellular data the name won't load. That's by design: it points to a local address.
- Let's Encrypt publishes every certificate it issues in a public log. The *name* becomes visible there, but not your server or anything on it.

#### If it doesn't work

- **The page doesn't load at home:** some routers block names that point to local addresses ("DNS rebinding protection"). Allow your domain in the router's settings.
- **No certificate after 30 minutes:** run `docker compose logs caddy` and check your DNS records.
- **On a Mac:** in Docker Desktop, turn on **Settings → Advanced → Allow privileged port mapping**.

## AI providers

The admin sets up providers under **Admin → Models → Add provider**. Everyone on the server can then pick from all the models that are turned on, whichever provider they come from.

Choose what you have, and CugaChat fills in as much as that provider tells it:

| Provider | Filled in for you |
|---|---|
| **DeepInfra** | Everything, including zero data retention |
| **OpenRouter** | Everything, including prices |
| **Ollama** | Web search tools, vision, reasoning, and the context window (see below) |
| **LM Studio** | Web search tools, vision, some reasoning, and the context window (see below) |
| **llama.cpp** | Context window, web search tools, vision and reasoning |
| **vLLM** | Context window |
| **Other OpenAI-compatible server** | Only the models' names |

DeepInfra only needs an API key. For the others, fill in:

- **Name:** shown next to its models. You can add several of the same kind.
- **Base URL:** the server's address, e.g. `http://192.168.1.50:11434` for Ollama. For "other" servers, it's the part before `/chat/completions`, usually ending in `/v1`.
- **API key:** if the server needs one. It's stored encrypted.

Press **Test** to check the connection, then **Save**. Its models appear in the same card, ready to turn on. If the server doesn't list its models, use **Add a model by name** under them.

Open a model to see or change its details:

- **Context window:** how much text the server runs the model with. This is often much less than the model's maximum, and if it's set too high here, the server may silently forget the start of long chats. Ollama and LM Studio only say what they use while a model is loaded, so CugaChat checks after each reply. Until it's known, 32,000 tokens (or the model's maximum, if that's less) is assumed.
- **Web search tools, vision and reasoning**, if the model has them.
- **Price**, so **Admin → Usage** can work out costs. OpenRouter reports the real cost of each reply, so that's used instead.

What you set yourself is never overwritten. **Use that** goes back to what the server says.

Good to know:

- **DeepInfra's "zero data retention only" switch doesn't apply to servers you add.** Adding one means you trust it with your household's chats.
- **OpenRouter** passes chats on to whichever company runs the model. For zero data retention, turn on ZDR for every model group in your [OpenRouter privacy settings](https://openrouter.ai/settings/privacy) and set Safety Retention to "ZDR only". Models without a ZDR option are still listed in CugaChat, but won't work in chats.
- **`localhost` won't work.** Inside Docker, that's CugaChat itself. Use the computer's network address, even if it's the same computer.
- **If the AI server also runs in Docker Compose on the same computer,** it can join CugaChat's network. Start CugaChat first, then add this to the end of the AI server's own compose file (not CugaChat's, which updates replace) and run `docker compose up -d` there:

  ```yaml
  networks:
    default:
      name: cugachat_default
      external: true
  ```

  Then use its service name in the base URL, e.g. `http://ollama:11434`. It doesn't need to publish any ports.
- **Ollama** only accepts connections from its own computer by default. Set `OLLAMA_HOST=0.0.0.0` to let CugaChat in, and `OLLAMA_CONTEXT_LENGTH` to choose the context window. It has no password, so this lets anyone on your network use it.
- **llama.cpp:** start `llama-server` with `--host 0.0.0.0`, the context window (`-c 16384`), and `--jinja` for web search tools. `--api-key` adds a password.
- If a server is turned off, its models stay in the list, and chats that use them say it can't be reached.

## Live Wire

Live Wire is a news feed for each person, in the menu on the left. Everyone picks their own sources, and a model reads them every few hours and writes a short summary of what's new, with a picture and links to the full articles. When several sources cover the same story, they become one entry.

It's off until an admin sets it up under **Admin → Live Wire**:

- **Model** and **thinking level:** pick one of the models you've turned on. A small, cheap one is a good start.
- **Refresh every:** 2 hours unless you change it.
- **Quiet hours:** nothing is refreshed from midnight to 6 AM unless you change it. This uses the server's time zone (`TZ` in `.env`).
- **New items per source:** the most each refresh takes from one source, 20 at first.
- **Suggested sources:** a list everyone can pick from.
- **Run now** starts a refresh right away.

Then each person opens **Live Wire → Settings** to add sources and list topics to leave out, such as *crime* or *celebrity gossip*.

Good to know:

- **Sources with an RSS or Atom feed work best.** Enter a site's normal address and CugaChat looks for its feeds.
- **Pages without a feed work too.** You're told when no feed was found. CugaChat then reads the page itself at each refresh, compares it with the last time, and lets the model pick out what's new. That also works for pages with no articles to link to, such as a list of closures or a changelog. To find a feed a site doesn't mention, search the web for its name and "RSS", and enter the feed's address.
- **Pages that only work in a browser can't be used**, because there's no text to read. You're told when you try to add one.
- **Paywalled sites can't be used**, nor can sites that block automated readers. You're told when you try to add one. If only some of a site's articles are locked, those are skipped.
- **Sources are private.** Nobody else sees what you add, admins included: their page only shows totals.
- **Stories are kept for a week.** To keep one, press **Ask about this**, which starts a chat about it.
- **Summaries can contain mistakes**, like anything a model writes. The links lead to the original articles.
- **It uses your AI provider.** The cost is listed separately under **Admin → Usage**.

## Speech to text

Turn on the microphone button under **Admin → Speech**. CugaChat doesn't do the transcribing itself: it sends the recording to a speech-to-text server you choose. Any server with an OpenAI-compatible transcription API works:

- **A local server**, such as a Whisper server like [Speaches](https://github.com/speaches-ai/speaches) running on the same computer or elsewhere on your network. Your voice never leaves the house.
- **An online provider**, such as DeepInfra. Pick one that promises zero data retention.

Fill in:

- **Base URL:** the address before `/audio/transcriptions`, usually ending in `/v1` (e.g. `http://192.168.1.50:8000/v1`).
- **API key:** if the server needs one. It's stored encrypted, like your providers' keys.
- **Model:** press **Load models** to pick from the server's list.
- **Language** (optional) and the **longest recording** allowed.

Press **Test** to transcribe a short built-in clip with those settings before saving.

Good to know:

- **It needs HTTPS.** Browsers only allow the microphone on secure sites, so the button is hidden on a plain `http://` address. See [HTTP or HTTPS?](#http-or-https)
- **The text is never sent automatically.** It lands in the message box for you to check and edit first.
- **Recordings go through CugaChat**, not straight from the browser to the speech server, so devices never see the API key. Audio and transcripts aren't stored or logged.

## Text to speech

Turn on the speaker button under **Admin → Speech**. It appears under each reply, next to the copy and regenerate buttons: press it to hear the reply, and press it again to stop. As with speech to text, you choose the server. Any with an OpenAI-compatible speech API works:

- **A local server**, such as [Kokoro-FastAPI](https://github.com/remsky/Kokoro-FastAPI), running on the same computer or elsewhere on your network.
- **An online provider.** Pick one that promises zero data retention, since it receives the text of the replies you listen to.

Fill in:

- **Base URL:** the address before `/audio/speech`, usually ending in `/v1` (e.g. `http://192.168.1.50:8880/v1`).
- **API key:** if the server needs one. It's separate from the speech-to-text key, and also stored encrypted.
- **Model** and **voice:** press **Load models** and **Load voices** to pick from the server's lists. Not every server lists its voices; if yours doesn't, type the name.
- **Speed:** 1 is normal.

Press **Test** to hear a short sentence with those settings before saving.

Good to know:

- **It works without HTTPS**, unlike the microphone.
- **Code blocks and complicated formulas are skipped.** Links are read by their text, and a bare web address by its site name only (`example.com`).
- **Text and audio go through CugaChat** and aren't stored or logged.

## Using it away from home

CugaChat is deliberately not on the internet. To use it on the go from your own devices, without opening your network, see [Remote access with Tailscale](docs/tailscale.md).

## Updates

On Linux, turn on automatic nightly updates once:

```sh
sudo ./update.sh --install-timer
```

Each night it downloads the latest tested version, restarts what changed, and checks that everything is healthy. If something isn't, it goes back to the previous version by itself.

The nightly update runs as root, so on Linux run it by hand with `sudo` too:

```sh
sudo ./update.sh              # update now instead of waiting for the night
sudo ./update.sh --rollback   # go back to the previous version
```

On a Mac or Windows, run `./update.sh` yourself from time to time (no `sudo`). To go back, run `./update.sh --rollback`.

## Backups

- The database is backed up every night, and the last 14 days are kept. An admin can also press **Admin → System → Back up now**.
- Live Wire's pictures aren't backed up. They're only kept for a week anyway.
- Backups stay on the same machine, so copy the `cugachat_cugachat-data` Docker volume somewhere else now and then, e.g. a NAS or USB drive.
- Each person can export their own chats from **Settings**.
- Keep a copy of the encryption key that protects your API keys, too: `docker compose cp cugachat:/keys/cugachat_secret .`. Without it, you'd just need to re-enter them.
- If someone forgets their password, an admin can reset it in **Admin → Users**.

<details>
<summary>Restoring a backup, moving to a new computer, and a locked-out admin</summary>

**Restore a backup:**
```sh
docker compose stop cugachat
docker run --rm -v cugachat_cugachat-data:/data -v "$PWD":/in alpine \
  sh -c 'cp /in/cugachat-YYYYMMDD-HHMMSS.db /data/cugachat.db && rm -f /data/cugachat.db-wal /data/cugachat.db-shm && chown 65532:65532 /data/cugachat.db'
docker compose start cugachat
```

**Move to a new computer:**
1. Copy the install folder.
2. Copy the `cugachat-data`, `cugachat-keys` and `caddy-data` Docker volumes.
3. Give the new computer a fixed IP, and update your DNS record if the IP changed.
4. Run `docker compose up -d`.

**Admin locked out:** `docker compose exec cugachat /cugachat reset-password <username>`
</details>

## Privacy and security

- Nothing listens on the internet, and no ports are opened on your router.
- People only see their own chats. Admins manage accounts but can't read other people's chats in the app.
- Passwords are stored securely hashed, and repeated failed logins are slowed down.
- Location data is stripped from photos before they're uploaded.
- Voice recordings and their transcripts aren't stored or logged.
- When the AI reads a link, it can't be tricked into reaching devices on your home network.
- The app never loads anything from other sites, so AI replies can't contain tracking images.

## License

[Apache License 2.0](LICENSE). You're free to use, change and share the code. The license doesn't cover the name, so please don't call a modified version CugaChat (see [NOTICE](NOTICE)).

---

Developers: building from source, the project layout and how releases work are in [DEVELOPMENT.md](DEVELOPMENT.md). Before opening a pull request, read [CONTRIBUTING.md](CONTRIBUTING.md). To report a security problem privately, see [SECURITY.md](SECURITY.md).
