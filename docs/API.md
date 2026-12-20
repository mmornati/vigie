# API

One endpoint does the work. It is meant for the family's own clients: the server's web page, the browser
extension, the phone shortcut, a script. Pages of other sites cannot call it: no CORS header is ever sent.

## `POST /v1/check`

```http
POST /v1/check
Authorization: Bearer vg_xxxxxxxx_…
Content-Type: application/json

{"url": "https://shop.example/", "lang": "fr"}
```

- `url` — the shop's address. Clients should send the site's origin only, not the full page address: the
  path is not needed and stays private that way.
- `lang` — `fr` or `en`. Optional; `Accept-Language` is used otherwise.
- `refresh` — `true` reads the site again instead of answering from the cache, and replaces the cached
  result. Optional. An answer is cached for a day (30 minutes when the site could not be analysed), so a client
  should send it only when a person asks for a new analysis. It counts in the hourly limit like any check.
- `product` — `{"name": "…", "brand": "…"}`, what the page the person has open says about the article it
  shows: its title and the brand it declares. Optional, both fields optional, 300 bytes each at most (a
  longer one is ignored). It can add one finding (S15, `brand_article_unverified_seller`) to this answer.
  The server keeps the names of brands of its own list only, for the time of the request: nothing of it is
  stored, cached or logged. Servers before 0.3 answer `400` to a request that carries it.

```json
{
  "domain": "shop.example",
  "verdict": "red",
  "verdict_label": "Risque élevé",
  "score": 10,
  "coverage": 85,
  "reachable": true,
  "links": [
    {"kind": "reviews", "label": "Avis sur Trustpilot", "url": "https://fr.trustpilot.com/search?query=shop.example"},
    {"kind": "reports", "label": "Signalements sur Signal-Arnaques", "url": "https://www.signal-arnaques.com/?q=shop.example"}
  ],
  "cached": false,
  "checked_at": "2026-12-09T08:00:00Z",
  "signals": [
    {"id": "S1", "state": "hit", "penalty": 20, "code": "domain_age_lt_6m",
     "params": {"months": 4}, "message": "Le nom de domaine a été créé il y a 4 mois."}
  ],
  "text": "Risque élevé — shop.example\nScore 10/100 · 85 % des vérifications ont pu être faites\n• Le nom de domaine a été créé il y a 4 mois."
}
```

`verdict` is `green`, `orange`, `red`, `unknown` or `established`. `coverage` is the percentage of checks that
could actually be run: a result with low coverage is never `green`. Every signal is `hit`, `clear` or `unknown`.
Messages are built by the server from fixed sentences; no text from the analysed site is passed through.

When the optional model layer is on, the response also has `"model": {"decide": "ok", "extract": "not_needed",
"truncated": false}` (each role is `ok`, `failed`, `budget_exhausted` or `not_needed`). A signal raised only by
a model's unquoted answer carries `"probable": true` in `params`, and its message says so. A model can add a
`hit`; it can never remove one. `"text"` is the whole answer as a few plain lines (verdict and site, score and coverage, then one line per
`hit`), for clients that can only display a string, such as a phone shortcut. `"summary"` is a short plain-text notice in the requested language, present only
when `VIGIE_LLM_SUMMARY=on` and something was found. In background mode `"model": {"pending": true}` means the
models are still working: check the same site again later to get their additions.

| Status | `error` | Meaning |
|---|---|---|
| 400 | `invalid_request` | Body is not the expected JSON |
| 400 | `url_refused` | Not a public web address |
| 401 | `unauthorized` | Missing, unknown or revoked token |
| 413 | `request_too_large` | Body over 4 KB |
| 415 | `unsupported_media_type` | `Content-Type` is not `application/json` |
| 429 | `rate_limited` | See `Retry-After` |
| 500 | `internal_error` | The server failed; nothing more is said |
| 503 | `busy` | Too many analyses running; see `Retry-After` |

Limits: 30 checks per hour per token; 10 failed authentications per minute per client address, after which
that address's wrong tokens are refused for the rest of the minute (a valid token from the same address still
works: addresses are shared); 4 analyses at a time; one analysis per site at a time.

`links` lead to what other people say about the site, on fixed third-party services. The server does not
read those pages and they play no part in the score: a client shows them for the person to open.

When the site could not be read, `reachable` is `false` and the answer has `"unread"`, one of `refused` (the
site does not serve automated readers or the server's address), `missing`, `server_error`, `timeout`,
`no_connection` or `not_a_page`, and `"notice"`, the same reason as a sentence in the requested language.
The sentence is also the third line of `text`.

`cached` and `checked_at` say whether the answer came from the cache and when the site was read: a client
can show the age of what it displays.

A report with `"remote": true` was read by a remote executor, or completed by one, because this server could
not read all of the site.

## The web page

`GET /` serves a page where a person pastes a shop's address; its files are under `/app/`. It is a client
like the others: it calls `POST /v1/check` with the person's token. `VIGIE_WEB=off` removes it. Only a fixed
list of files is served. The page has a web app manifest, so it can be installed; it has no service worker.

## Executor routes

`POST /v1/executor/poll` and `POST /v1/executor/result` are for remote executors (`vigie executor`), not for
clients. They take an executor token (`vx_…`), which the check endpoint refuses, and refuse a person's
token. A poll is answered with `{"id": "…", "url": "…"}`, with `"excerpts": true` when the server has
models to ask, or, after 25 seconds without work, with `204`. A
result is `{"id": "…", "report": {…}}`, or `{"id": "…"}` when the check failed. An executor
whose owner allows it adds `"pages"`, the start of the text of each page, when asked; `404 unknown_job` when the
job was not given to that executor. See [Deployment](DEPLOY.md#optional-a-remote-executor).

## `GET /healthz`

Returns `{"status":"ok"}`. No authentication, no information.

## Tokens

Tokens are created from the server's command line only. Each person gets their own, so one can be revoked
without disturbing the others.

```bash
docker exec vigie /vigie token add "Maman"
```

```bash
docker exec vigie /vigie token list
```

```bash
docker exec vigie /vigie token revoke 0a1b2c3d
```

The token is displayed once. The database keeps its SHA-256 only.

## Usage figures

The server counts the answers it gives, per day and per verdict. It does not record for which site, nor for
whom.

```bash
docker exec vigie /vigie stats
```

```text
Last 30 days: 42 answers, 11 of them from the cache.
  high risk            6
  caution              9
  no worrying signal   21
  established site     4
  could not analyse    2
  read by a remote executor: 3
  not read, refused by the site  2
Shops remembered as found at high risk: 5.
```

The last lines appear when they apply: sites an executor read, and why others could not be read.

`-days N` changes the period (up to 400 days, after which counts are dropped).
