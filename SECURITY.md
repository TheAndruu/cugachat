# Security policy

## Reporting a vulnerability

Please **don't open a public issue** for a security problem. Report it privately instead:

1. Go to the repository's **Security** tab.
2. Click **Report a vulnerability**.

Include what you found, how to reproduce it, and what an attacker could do with it. I'll reply as soon as I can. Once a fix is released, I'm happy to credit you in the release notes if you'd like.

## Supported versions

Only the latest `:stable` release gets security fixes. Installs with nightly updates turned on (`sudo ./update.sh --install-timer`) pick fixes up automatically; others should run `./update.sh`.

## What's in scope

- The CugaChat app: accounts, sessions, chats, uploads, API keys stored on the server.
- Web search, link reading and Live Wire, including reaching private addresses through them (SSRF).
- The published images (`cugachat`, `cugachat-searxng`, `cugachat-caddy`) and the deploy files: `compose.yml`, `update.sh` and the installer.

Out of scope:

- Problems in SearXNG, Caddy or an AI provider themselves. Please report those to their projects. If CugaChat uses one of them in an unsafe way, that is in scope.
- Setups that expose CugaChat to the internet, for example by forwarding ports on a router or using Tailscale Funnel. CugaChat is designed to run on a home network only.
