<p align="center">
  <img src="docs/assets/logo.svg" width="84" height="84" alt="Vigie logo">
</p>

<h1 align="center">Vigie</h1>

<p align="center">
  <strong>Check an online shop before you pay.</strong>
</p>

<p align="center">
  <a href="https://github.com/mmornati/vigie/actions/workflows/ci.yml"><img src="https://github.com/mmornati/vigie/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/mmornati/vigie/releases/latest"><img src="https://img.shields.io/github/v/release/mmornati/vigie?color=f5b942&label=release" alt="Latest release"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/mmornati/vigie?color=0a1220" alt="Go version">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-0a1220" alt="MIT licence"></a>
</p>

<p align="center">
  <a href="https://mmornati.github.io/vigie/"><b>Website</b></a> ·
  <a href="https://mmornati.github.io/vigie/docs/"><b>Docs</b></a> ·
  <a href="https://mmornati.github.io/vigie/video/vigie/"><b>90-second video</b></a> ·
  <a href="https://mmornati.github.io/vigie/flow/"><b>How a check works</b></a>
</p>

<p align="center">
  <a href="https://mmornati.github.io/vigie/"><img src="docs/assets/readme-hero.png" width="860" alt="Vigie on an invented shop: the browser extension and the phone page both show High risk, the score and the reasons."></a>
</p>

**Vigie** (French for *lookout*) reads an online shop's public pages, asks the domain registry and the
company registers, and tells you why the shop looks trustworthy or risky.

It needs **no reviews and no blacklist**. It checks whether the shop's own story holds together, so it can
flag a shop that was created last week, before anyone has had time to complain about it.

## What you get

| You are on | You use | |
|---|---|---|
| Any phone, tablet or computer | The server's own web page: open it, paste the shop's address. It installs like an app | [Guide](docs/USAGE.md#web-page) |
| A computer | The browser extension: Chrome, Edge, Brave, Firefox, and Safari on a Mac | [Guide](extension/README.md) |
| An iPhone or iPad | A ready-made Shortcut: one tap to add, then **Share → Vigie** | [Install](docs/MOBILE.md) |
| An Android phone | The HTTP Shortcuts app, from the share menu | [Recipe](docs/MOBILE.md) |
| A terminal or a script | `vigie check`, or `POST /v1/check` | [API](docs/API.md) |

All of them talk to **your own server**. There is no public instance: each person in the family gets a
personal token, and nobody else can use your server.

## What it looks at

Fourteen signals. Each one ends as a hit, a clear or an unknown. Shops are read in French, English, German,
Italian, Spanish and Dutch; in another language, what depends on the wording is reported as unknown.

| | Signal | The question it answers |
|---|---|---|
| S1 | Domain age | When was the domain registered, according to the registry itself, or first seen by public archives? |
| S2 | Fake locality | Does the shop present itself as local while the company is abroad? |
| S3 | Company number | Does the registration number exist in the official register? |
| S4 | Domain holder | Is the domain held by the company named on the site? |
| S5 | Permanent discounts | What share of products is discounted, and by how much? |
| S6 | Phone number | Is there a number to call at all? |
| S7 | Contact e-mail | Can the contact address actually receive mail? |
| S8 | Return conditions | Address on request, partial refunds, returns at your cost? |
| S9 | Shipping origin | Where do parcels really leave from? |
| S10 | Closing story | "We are closing, everything must go", on a brand-new shop? |
| S11 | Known networks | Does it share a company number or an advertising account with a shop already found at high risk, or with your own list? |
| S13 | Legal entity | Is the seller identified, and does a French shop state what the law requires? |
| S14 | Catalogue age | A whole catalogue created recently, on a shop that claims years of history? |
| S15 | Brand goods | Goods of widely counterfeited brands, sold by a seller nobody can identify? |

Plain code turns the signals into a score out of 100 and a verdict: **High risk**, **Caution**,
**No worrying signal**, **Established site** or **Could not analyse**. An unknown is never a silent pass:
it lowers the coverage, and a shop Vigie could not check enough is never shown green.

<p align="center">
  <a href="https://mmornati.github.io/vigie/flow/"><img src="site/flow/check.svg" width="760" alt="A check in six steps: the client sends the site address and a token, a guarded fetcher reads the shop's pages and the registers, an optional executor reads the shops that refuse the server, fourteen signals are scored, an optional model answers narrow questions, and the verdict comes back with its reasons."></a>
</p>

## How it is built

One program, in two roles:

- **The central server** holds everything: the API, the web page, the tokens, the cache, the scoring.
- **A remote executor** is optional. Some shops refuse the addresses of hosting providers; an executor on
  another network, a home server for instance, reads what the server could not. It calls the server, opens no port,
  keeps no data, and never decides the verdict.

[Architecture](docs/ARCHITECTURE.md) shows the parts and the life of a check.
[Safeguards](docs/SAFEGUARDS.md) lists what protects the server and the network an executor runs in, and what
remains your responsibility.

## Principles

- **Explainable.** Every verdict comes with its reasons, written by the server from fixed sentences.
- **Deterministic.** The verdict is computed by code. The optional model layer may add a reason for
  suspicion; it can never remove one.
- **Private.** Only the site's address is sent, never the page you are on; the extension adds
  the title and brand of the product on screen. The server passes on nothing
  but the shop's domain name and company number, to the registries and public archives it asks. It
  stores token hashes, a result cache and digests of what identifies the shops found at high risk:
  nothing about who asked.
- **Guarded.** The fetcher refuses private addresses and your server's own, on the server and on an executor,
  so a check cannot be turned against your network.

## Quick start

**1. Run the server.** On the machine that will host it, with its own public addresses:

```bash
VIGIE_DENY_IPS="203.0.113.10,2001:db8::10" docker compose up -d --build
```

**2. Give each person a token.** It is shown once.

```bash
docker compose exec vigie /vigie token add "Alice"
```

**3. Open the server's address** in a browser and paste the token, or install the
[browser extension](extension/README.md) or the [phone shortcut](docs/MOBILE.md). With `VIGIE_PUBLIC_URL` set,
step 2 also prints a personal link that does it in one tap.

Before you expose the server to the internet, go through the [deployment checklist](docs/DEPLOY.md):
HTTPS, reverse proxy, hardening.

<details>
<summary><b>Try a check from the command line, without a server</b></summary>

```bash
go build -o vigie ./cmd/vigie
```

```bash
./vigie check -lang en https://shop.example/
```

The report gives the verdict, the score, the share of checks that could be run, and one line per signal.
`-json` prints the raw report, `-refresh` ignores a cached result. Prebuilt binaries are attached to each
[release](https://github.com/mmornati/vigie/releases).

</details>

<details>
<summary><b>Configuration</b></summary>

| Variable | Default | Purpose |
|---|---|---|
| `VIGIE_LISTEN_ADDR` | `:8080` | Address of the HTTP server |
| `VIGIE_CHECK_DEADLINE_SECONDS` | `15` | Time limit for one analysis |
| `VIGIE_DENY_IPS` | – | Extra addresses never contacted: **set it to the server's own public IPs** |
| `VIGIE_DB_PATH` | `/data/vigie.db` in the image | SQLite file: token hashes, the result cache (site, result, dates; nothing about who asked) and digests of the shops found at high risk. Required to serve |
| `VIGIE_TRUSTED_PROXIES` | – | Networks of the reverse proxy in front, so the real client address is used |
| `VIGIE_NETWORKS_FILE` | – | Your own [known-network list](docs/NETWORKS.md) |
| `VIGIE_WEB` | `on` | Serve the web page at `/` ([guide](docs/USAGE.md#web-page)). The page is public; a check still needs a token. `off` removes it |
| `VIGIE_PUBLIC_URL` | | The server's public address (`https://vigie.example`). When set, `vigie token add` also prints the personal link that sets a device up for the web page |
| `VIGIE_HISTORY` | `on` | When a registry publishes no registration date, ask the Wayback Machine and the certificate logs (crt.sh) when the domain was first seen. Only the domain name is sent. `off` disables it |
| `VIGIE_LEARN_NETWORKS` | `on` | Remember digests of what identifies the operator of each shop found at high risk, so that their next shop is recognised ([details](docs/NETWORKS.md)). `off` disables it |
| `VIGIE_SMTP_PROBE` | `off` | `on` asks the shop's mail server whether the contact mailbox exists (no message is sent). Needs outbound port 25, plus `VIGIE_SMTP_HELO` and `VIGIE_SMTP_MAIL_FROM` |

The model layer and the remote executor have their own variables: see [Deployment](docs/DEPLOY.md).

</details>

<details>
<summary><b>The optional model layer</b></summary>

Off by default. When enabled, a model extracts facts from legal pages, answers narrow yes/no questions and
can write a short summary. It supports the Anthropic API, any OpenAI-compatible API (including local
models) and decision models such as Typesafe's Jev, reached directly or through a gateway such as
OpenRouter. `vigie eval` measures a model on the repository's fixtures before you trust it.

</details>

## What it is not

- **Not a review site.** It knows nothing about delivery times or product quality.
- **Not a guarantee.** A good score does not prove a shop is honest, and a bad score does not prove it is a
  scam. Vigie shows what it found so that you decide.
- **Not a public service.** It is built to be run by one person for the people they care about.

## Documentation

- [Use it](docs/USAGE.md): the web page, the extension, the phone, the command line
- [Architecture](docs/ARCHITECTURE.md): the parts, and the life of a check
- [Safeguards](docs/SAFEGUARDS.md): what is protected, how, and what is not
- [Deployment](docs/DEPLOY.md): the checklist, Compose, Coolify, Cloudflare, the remote executor
- [API](docs/API.md): the endpoint, errors, limits, tokens, usage figures
- [Known networks](docs/NETWORKS.md): what the server learns by itself, and your own list
- [Design and plan](docs/PLAN.md): every signal, its weight and why; the threat model

## Repository

| Folder | What |
|---|---|
| `cmd/`, `internal/` | The Go service and command line: checks, scoring, API (one static binary) |
| `web/` | The web page the server serves |
| `extension/` | The browser extension |
| `testdata/fixtures/` | Invented shops the verdicts are measured on (`vigie eval`) |
| `scripts/` | Smoke test of the image, data updates, release build |
| `shortcuts/` | Generator of the iOS shortcut |
| `docs/` | Documentation, published with the site |
| `site/` | Landing page, narrated video and workflow diagram |

## Contributing

Bug reports, false positives and pull requests are welcome: read [CONTRIBUTING.md](CONTRIBUTING.md) first.
For a vulnerability, follow the [security policy](SECURITY.md) instead of opening an issue.

## License

[MIT](LICENSE)
