# Vigie 🔭

> Check an online shop before you pay — a quick, explainable trust verdict for e-commerce sites.

**[Website](https://mmornati.github.io/vigie/)** · **[Docs](https://mmornati.github.io/vigie/docs/)** · **[Video](https://mmornati.github.io/vigie/video/vigie/)** · **[How a check works](https://mmornati.github.io/vigie/flow/)**

![The browser extension on an invented shop](docs/assets/popup.png)

**Vigie** (French for *lookout*) analyses an online shop in a few seconds and tells you
why it looks trustworthy or risky: domain age, legal notice vs. registered company,
fake permanent discounts, unreachable contact e-mail, shipping origin, known scam-network patterns…

Unlike reputation-based tools, Vigie does **not** need prior reviews or blacklists:
it inspects technical and consistency signals, so it can flag a scam shop created last week.

## Components

| Folder | What |
|---|---|
| `cmd/`, `internal/` | Go service running the checks and computing the score (single static binary) |
| `extension/` | WebExtension (Chrome / Edge / Firefox, Safari via Xcode converter) showing a badge |
| `shortcuts/` | iOS Shortcut + Android "share to" setup calling the API |
| `docs/` | Plan, architecture, signal catalogue |
| `site/` | Landing page, narrated canvas video and workflow diagram, published with the docs on GitHub Pages |

An optional LLM layer (off by default) can extract facts from legal pages and write a short
summary. It supports the Anthropic API, any OpenAI-compatible API (including local models)
and decision models such as Typesafe's Jev for the yes/no questions, reached directly or
through a gateway such as OpenRouter.
The verdict itself is always computed by deterministic code.

## Status

Work in progress, built milestone by milestone ([plan](docs/PLAN.md)). The analysis engine, the
authenticated API, the browser extension, the phone recipes and the optional model layer (off by default) are in place.

- [API](docs/API.md) — the endpoint, errors, limits, tokens
- [Deployment](docs/DEPLOY.md) — checklist, Compose, Coolify
- [Browser extension](extension/README.md) — Chrome, Edge, Brave, Firefox
- [Phones](docs/MOBILE.md) — iOS Shortcuts, Android HTTP Shortcuts
- [Security policy](SECURITY.md)

## Try it

```bash
go build -o vigie ./cmd/vigie
```

```bash
./vigie check -lang en https://shop.example/
```

The report gives a verdict (`green`, `orange`, `red`, `unknown`, `established`), a score, the share of
checks that could actually be run, and one line per signal. `-json` prints the raw report.

| Variable | Default | Purpose |
|---|---|---|
| `VIGIE_LISTEN_ADDR` | `:8080` | Address of the HTTP server |
| `VIGIE_CHECK_DEADLINE_SECONDS` | `15` | Time limit for one analysis |
| `VIGIE_DENY_IPS` | – | Extra addresses never contacted: **set it to the server's own public IPs** |
| `VIGIE_DB_PATH` | `/data/vigie.db` in the image | SQLite file: token hashes and the result cache (site, result, dates; nothing about who asked). Required to serve |
| `VIGIE_TRUSTED_PROXIES` | – | Networks of the reverse proxy in front, so the real client address is used |
| `VIGIE_NETWORKS_FILE` | – | Your own [known-network list](docs/NETWORKS.md) |
| `VIGIE_SMTP_PROBE` | `off` | `on` asks the shop's mail server whether the contact mailbox exists (no message is sent). Needs outbound port 25, plus `VIGIE_SMTP_HELO` and `VIGIE_SMTP_MAIL_FROM` |

## Disclaimer

Vigie gives an indication, not a guarantee. A good score does not prove a shop is honest,
and a bad score does not prove it is a scam.

## License

MIT
