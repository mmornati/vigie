# Safeguards

Vigie reads addresses chosen by people and pages written by strangers, and an executor does so from inside
somebody's network. This page lists what prevents abuse, and what does not.

## Who can use the server

- **Every check needs a personal token.** `GET /`, the files of the web page and `GET /healthz` are public;
  they give no access to anything. Every other route asks for a token.
- **The token is verified before the request is read.** It is 32 random bytes; the server stores its SHA-256
  only, compares in constant time, and looks at revocation each time.
- **Two kinds of token that do not mix.** A personal token (`vg_…`) takes no executor work; an executor token
  (`vx_…`) runs no check.
- **Limits**: 30 checks an hour per token, 4 at a time, 4 KB per request. After 10 wrong tokens in a minute
  from one address, the next wrong ones get `429`. A valid token is never refused because of them.
- **No cross-origin access**: no CORS header is ever sent.

## What can be read

The same guard protects the server and the executor.

- **Public addresses only.** Private, loopback, link-local, carrier-grade NAT (Tailscale included), cloud
  metadata, multicast and reserved ranges are refused, in IPv4 and IPv6.
- **Checked when connecting**, on the real address of the socket, so a name that changes its answer between
  two lookups (DNS rebinding) gains nothing. Every redirect is checked again, three at most.
- **Names, not numbers**: addresses written as IP, in decimal, octal or hexadecimal are refused, like local
  names (`.lan`, `.local`, `.home`, `localhost`).
- **`http` and `https` on ports 80 and 443 only**, plus WHOIS (43) towards a fixed list of registries, and
  mail (25) if you enable the probe.
- **Budgets** on time, size and number of requests. No script of a shop is run.

## What an executor adds

An executor sits inside your network, so it has rules of its own.

| Risk | What prevents it |
|---|---|
| Somebody connects to it | It listens on no port: it calls the central server |
| It is used to reach your devices | The guard above. It also reads over IPv4 only, because the devices of a home have public IPv6 addresses |
| It is pointed at your router through your public address | `VIGIE_DENY_IPS`: the executor does not start without it |
| A page learns which local names exist | Public DNS resolvers in the container, and no lookup of names that are not public |
| It sends out what it read | A report holds codes and numbers; error texts never leave it. Page text leaves it only if you set `VIGIE_EXECUTOR_EXCERPTS=on`: the start of the public pages of the shop, read through the same guard, without bank numbers |
| It is made to run something | One order exists, "read this address". It runs no command and writes no file |
| Its token leaks | HTTPS is required, redirects are not followed, the token is never logged. Stolen, it can only take work and return reports |
| It is flooded | 120 sites an hour whatever it is asked, two at a time, limits on memory, processor and processes |
| It lies | The central server accepts only the shape and the codes it knows, and computes the verdict itself. It cannot remove a warning the server read in the pages |

The container runs without privileges, on a read-only system, on a network of its own.

## The web page

Its content security policy allows its own files and nothing else: no inline code, no other origin, no
framing. What comes from a check is shown as text, never as HTML. The personal link carries the token after
`#`, which browsers do not send to servers, and the page removes it from the address bar.

## What is recorded

The cache holds the site, the result and dates. The access log holds the route, the status, the duration and
the token's id, never the site. For each executor, the server notes when it last asked for work, its version
and how many sites it read, never which ones.

## What remains

- **A personal token is a password.** Whoever holds it can use the server within its limits. Revoke it with
  `vigie token revoke <id>`.
- **An executor's token can falsify results** for the sites the central server could not read, until it is
  revoked: the server has no second source for them. On a site the server read in part, it can also claim to
  have found something the server reports as missing. With excerpts on, it can give false text to the models,
  which may add a reason for suspicion and never remove one.
- **A home address that changes** must be updated in `VIGIE_DENY_IPS`, otherwise the new one is not protected.
- **The limit on wrong tokens needs the visitor's real address.** Behind Cloudflare or another proxy chain,
  see [Deployment](DEPLOY.md#behind-cloudflare). It protects the server's load; a token cannot be guessed
  with or without it.
- **An executor shows your address to the shops it reads**, as if you visited them.

For a barrier that does not depend on Vigie, add the
[firewall rule](DEPLOY.md#optional-a-remote-executor) on the executor's machine.

## How it was checked

Before version 0.5.1: a review of the code, requests to a running server with missing, forged, revoked and
wrong-kind tokens, and internal addresses in many notations sent to the server and, through a hostile central
server, to an executor, with a local witness that must never be visited. Nothing passed. The weaknesses the
review found are fixed in 0.5.1. It was not an external audit.

To report a problem, follow the [security policy](https://github.com/mmornati/vigie/blob/main/SECURITY.md).
