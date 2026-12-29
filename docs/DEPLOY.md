# Deployment

Vigie is one container with one volume, and optionally a second container on another network
(see [Architecture](ARCHITECTURE.md)). Put the server behind a reverse proxy that terminates TLS; never expose
port 8080 directly.

## Checklist

1. **TLS in front.** Tokens travel in a header: plain HTTP would expose them. Let the proxy redirect HTTP to
   HTTPS and send `Strict-Transport-Security`.
2. **`VIGIE_DENY_IPS`** = the server's own public IPv4 and IPv6 addresses. Private and loopback ranges are
   always refused, but only you know your public addresses; with them listed, a check can never be pointed
   back at the host's other services.
3. **`VIGIE_TRUSTED_PROXIES`** = the network the proxy connects from (for Docker, the proxy network's subnet).
   Without it every request appears to come from the proxy, and the limit on wrong tokens counts everybody
   together. With Cloudflare in front, see [below](#behind-cloudflare).
4. **Dedicated network.** Do not attach the container to networks shared with other applications.
5. **Keep the hardening** from `docker-compose.yml`: read-only root filesystem, no capabilities,
   `no-new-privileges`, non-root user, memory and process limits. `/data` is the only writable path.
6. **Set `VIGIE_PUBLIC_URL`** to the address people use, then **create one token per person**
   (see [API.md](API.md)): `vigie token add` also prints a personal link that sets the
   [web page](USAGE.md#web-page) up. Hand each over through a channel you trust.
7. **Back up the volume** if you care about not re-issuing tokens. It holds token hashes, cached results and what the server learnt of the shops found at high risk;
   nothing about who checked what.

## Compose

```bash
VIGIE_DENY_IPS="203.0.113.10,2001:db8::10" VIGIE_TRUSTED_PROXIES="172.18.0.0/16" docker compose up -d --build
```

This builds the image from the sources you cloned. Each release also publishes one, for amd64 and arm64:
`ghcr.io/mmornati/vigie:<version>` (and `:latest`). To use it, replace `build: .` and `image: vigie:local`
in `docker-compose.yml` by `image: ghcr.io/mmornati/vigie:<version>`, and drop `--build`. Pin a version:
you then decide when the server changes.

## Updating

Read the notes of the [release](https://github.com/mmornati/vigie/releases), then pull the sources or
change the image version, and run the Compose command again. The database is upgraded in place, and tokens
and cache survive in the volume. Cached
results of the previous version are served until they expire, a day at most; `vigie check -refresh <url>`
or the extension's **Check again** replaces one at once.

`docker compose exec vigie /vigie stats` prints how many answers the server gave, by verdict
(see [API.md](API.md#usage-figures)).

## Coolify / Traefik

Deploy the repository as a *Docker Compose* application. Set the variables above in the application's
environment, assign the domain to the `vigie` service on port 8080, and remove the `ports:` mapping (Traefik
reaches the container over its own network; set `VIGIE_TRUSTED_PROXIES` to that network's subnet).

`vigie` commands are run from the host, not from inside the container, which has no shell:
`docker exec <container> /vigie executors`. In Coolify, use the **Terminal** page on the server.

A redeployment can answer `502` for a few seconds while the containers are swapped. Executors reconnect by
themselves.

## Behind Cloudflare

Two proxies then stand before Vigie, and it sees Cloudflare's address instead of the visitor's. Checks and
tokens work; only the limit on wrong tokens loses its meaning, since the address changes from one request to
the next. To restore it, declare [Cloudflare's ranges](https://www.cloudflare.com/ips/) in both places:

- in Traefik, `forwardedHeaders.trustedIPs` of the entry point, so that it keeps the visitor's address;
- in `VIGIE_TRUSTED_PROXIES`, next to the network Traefik connects from.

Do it only if the server cannot be reached without going through Cloudflare.

## Outbound connections

Besides HTTPS (port 443) to the shops, the registries and the public registers, the server opens **TCP port
43** (WHOIS) to the registries listed in `data/whois.txt`, to read the age of domains such as `.co` or `.io`.
If the port is closed, those domains keep an unknown age and nothing else changes.

A shop may refuse the address of a hosting provider: the result then says "the site refused to answer Vigie".
`vigie stats` counts those refusals; many of them mean the server would read more from another network.

## Optional: a remote executor

**One server is enough.** Without an executor nothing is missing and nothing waits: the server reads the shops
by itself, and says so when one refuses it. Add an executor only if `vigie stats` shows many refusals and you
have a machine on another network.

Some shops refuse the addresses of hosting providers. An executor on another network (a home server, for
instance) reads those sites for the central server. It opens no port: it calls the central server.

1. On the central server, create its token (shown once): `vigie token executor home`.
2. On the other machine, with `docker-compose.executor.yml` from this repository:

   ```bash
   VIGIE_VERSION=0.6.0 VIGIE_CENTRAL_URL=https://vigie.example VIGIE_EXECUTOR_TOKEN=vx_… VIGIE_DENY_IPS="198.51.100.7,2001:db8:1234:5600::/56" docker compose -f docker-compose.executor.yml up -d
   ```

3. On the central server, `vigie executors` shows whether it is there:

   ```bash
   docker exec vigie /vigie executors
   ```

   ```text
   0a1b2c3d  home                  connected  sites read 12, failed 0  version v0.6.0
   ```

   To keep the settings, put the variables in a `.env` file next to the compose file instead, readable by
   you alone (`chmod 600 .env`): the token then stays out of your shell's history.

   An executor is `connected` when it asked for work in the last minute, `silent for …` otherwise. A version
   that differs from the server's is flagged. `vigie stats` counts the sites "read by a remote executor".

You can run several, each with its own token and on its own network. Up to two read a site at the same time
and their findings are [combined](ARCHITECTURE.md#several-readings-of-one-site). Two executors that share a
token count as one.

If the central server uses [models](#optional-model-layer), they say nothing of the sites an executor read,
because it sends no page text. `VIGIE_EXECUTOR_EXCERPTS=on` on the executor changes that: it then sends the
start of the text of the shop's public pages when the server asks. The text goes to the model provider you
configured, as it does for the sites the server reads itself.

What to know before running one at home:

- The executor reads addresses chosen by other people from inside your network. Private and local addresses
  are always refused, after redirects and DNS changes too, and only ports 80 and 443 are used.
- Three things no list of private ranges covers are closed by its configuration:
  - **Your own public address.** From inside, it is the router. `VIGIE_DENY_IPS` must hold your public IPv4
    address and your IPv6 prefix; the executor does not start without it. If your address changes (most home
    lines), update it and restart, or the protection lapses for the new address.
  - **IPv6.** The devices of a home have global IPv6 addresses. The executor reads over IPv4 only unless
    `VIGIE_EXECUTOR_IPV6=on`.
  - **Local names.** The container uses public resolvers (`VIGIE_DNS_1`, `VIGIE_DNS_2`), not the router's, so
    the names of your network are never resolved.
- For a second barrier that does not depend on Vigie, drop on the host what leaves the executor's bridge
  for private ranges, for instance:
  `iptables -I DOCKER-USER -i <bridge> -d 10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10 -j DROP`.
- The shops it reads see your home address, as they would if you visited them.
- It holds no token of the family and no model key. If it is compromised it can return false reports for
  the sites it is asked about; it cannot read the database or run checks. Revoke its token with
  `vigie token revoke <id>`.
- Run the same version on both sides: a report with a different list of signals is discarded. To update the
  executor, change `VIGIE_VERSION`, take the compose file of that version, and run `docker compose up -d`.

## Optional: SMTP probe

`VIGIE_SMTP_PROBE=on` lets Vigie ask a shop's mail server whether the contact mailbox exists. It needs:

- outbound TCP port 25 (many providers and most home connections block it);
- `VIGIE_SMTP_HELO` = the server's host name, matching its reverse DNS;
- `VIGIE_SMTP_MAIL_FROM` = an address on a domain you control.

No message is ever sent. The dialogue is opened only towards the shop's own domain or large public mailbox
providers. Without the probe, Vigie still checks that the address's domain can receive mail.

## Optional: model layer

Off by default; every check works without it. When on, a model answers a few closed questions
about the shop's public pages (returns, shipping origin, closing-down story, country of the
company) and can find the seller's legal name. It can only add reasons for suspicion, never
remove one (plan 4.2). Only page text is sent to the provider: nothing about the person who
asked.

| Variable | Meaning |
|---|---|
| `VIGIE_DECIDE_PROVIDER` | `none`, `systemone`, `anthropic` or `openai` |
| `VIGIE_EXTRACT_PROVIDER` | `none`, `anthropic` or `openai` |
| `VIGIE_<ROLE>_MODEL` | model ID as the host names it; default `claude-haiku-5-5` for `anthropic` |
| `VIGIE_<ROLE>_BASE_URL` | provider address; required except for `anthropic` |
| `VIGIE_<ROLE>_API_KEY` | provider key; may be empty for a local server |
| `VIGIE_DECIDE_THRESHOLD` | minimum probability for a decision-model answer, default `0.85` |
| `VIGIE_LLM_TIMEOUT` | seconds allowed for the model calls of one check, default `20` |
| `VIGIE_LLM_MAX_CALLS_PER_DAY` | daily cap, default `200` |
| `VIGIE_LLM_SUMMARY` | `on` lets the Extract model write a three-sentence notice from the findings; default `off` |
| `VIGIE_LLM_MODE` | `sync` (default) or `background`: answer with the rule-based result at once and let the models update the cached report for the next check |

A provider is a protocol, not a vendor. A decision model such as Jev is reached with
`systemone`, at Typesafe (`https://api.typesafe.ai`, model `jev-1.14.0`) or through OpenRouter
(`https://openrouter.ai/api`, model `typesafe/jev-1.14`). `openai` is any Chat Completions
server, hosted or local (`http://ollama:11434/v1`).

A router over free model tiers (for example [FreeLLMAPI](https://github.com/tashfeenahmed/freellmapi))
is also an `openai` server. Use its `auto` model: one check can exceed a free tier's tokens per minute,
and a pinned model then answers HTTP 429 where `auto` moves to another provider. Some answers take
over 20 seconds, so set `VIGIE_LLM_MODE=background` and `VIGIE_LLM_TIMEOUT=90`. Leave
`VIGIE_LLM_SUMMARY` off unless you have read what the models write: small ones make mistakes in French.
The page text goes to whichever free provider answers, under that provider's terms.

Keys are secrets: set them in Coolify's environment (or an untracked `.env`), never in the
compose file. Plain `http` is accepted only towards a local host. A failed model call is logged
with its HTTP status and leaves the rule-based result unchanged.

To compare models before choosing, run the saved shops through them. Only the fixture pages are
sent to the providers:

```
vigie eval            # rules only, offline
vigie eval -llm       # then again with the configured models
```

It prints the verdicts, the signals the models moved, the time taken and the summaries, and
exits with an error if any shop no longer gets the verdict and the signals its fixture expects.
