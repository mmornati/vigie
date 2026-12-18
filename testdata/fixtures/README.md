# Fixtures

One directory per saved shop. `vigie eval` replays them offline; `go test ./internal/eval/` does the
same in CI.

**Every shop here is invented.** Names, company numbers, addresses, phone numbers and e-mail addresses
describe nobody, and the domains are labels: nothing is ever fetched from them. French phone numbers
come from the ranges reserved for fiction. Do not add a real shop's pages; see
[CONTRIBUTING.md](../../CONTRIBUTING.md).

| File | Purpose |
|---|---|
| `fixture.json` | the address a person would share, the date of the check, what the shop must get, and which saved file answers which request |
| `*.html`, `*.json` | the answers: pages, product feed, registration record, company register |
| `README.md` | the pattern the fixture stands for |

`fixture.json` fields:

| Field | Meaning |
|---|---|
| `url` | what is shared with Vigie |
| `now` | the date the check runs at; domain ages depend on it |
| `expect` | the verdict: `green`, `orange`, `red`, `unknown` or `established` |
| `signals` | optional. Signal id to `state` or `state/reason`, for the signals that matter |
| `known_gap` | optional. Why the fixture does not pass yet. Remove it when it does |
| `mx` | the domains that receive mail |
| `routes` | request address to saved file, with an optional status and headers. Anything else answers 404 |
