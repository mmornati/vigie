# Vigie 🔭

> Check an online shop before you pay — a quick, explainable trust verdict for e-commerce sites.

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

An optional LLM layer (off by default) can extract facts from legal pages and write a short
summary. It supports the Anthropic API, any OpenAI-compatible API (including local models)
and decision models such as Typesafe's Jev for the yes/no questions.
The verdict itself is always computed by deterministic code.

## Status

🚧 Early design — see [`docs/PLAN.md`](docs/PLAN.md).

## Disclaimer

Vigie gives an indication, not a guarantee. A good score does not prove a shop is honest,
and a bad score does not prove it is a scam.

## License

MIT
