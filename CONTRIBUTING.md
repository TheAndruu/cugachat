# Contributing to CugaChat

Thanks for your interest. CugaChat is a small project with a clear purpose, and pull requests are judged against it first.

## What CugaChat is for

- **Private by design.** Built-in providers must promise zero data retention and no training on prompts. Beyond those, chats only go to servers the admin adds, such as Ollama at home. No telemetry, analytics, CDNs or third-party tracking.
- **LAN-only.** It runs on a home network with nothing exposed to the internet. Remote access is left to tools like Tailscale.
- **Simple.** A clean chat for a household, not a platform with every feature.
- **Runs unattended.** Changes must keep the image-based install, the nightly updater and the CI security checks working.

Pull requests that work against these goals will be closed, however well they're made. For example:
- building in a provider or model that keeps or trains on prompts;
- adding analytics, telemetry or external scripts or fonts;
- features that need the server to be reachable from the internet.

If you're unsure whether an idea fits, open an issue to ask before writing code.

## How to contribute

1. Read [DEVELOPMENT.md](DEVELOPMENT.md) to build and test locally.
2. Keep changes focused. One change per pull request.
3. Run `make test` before opening the pull request. CI must pass.
4. The maintainer reviews every pull request, and nothing is merged without that review.

## License

By contributing, you agree that your contributions are licensed under the [Apache License 2.0](LICENSE), the same as the rest of the project. The name "CugaChat" is not covered by the license (see [NOTICE](NOTICE)).
