# Architecture

Vigie is one program. The same binary is the server, the optional remote executor and the command line.

## The parts

```text
 Web page, extension,                      your server (public, HTTPS)
 iOS Shortcut, Android,   POST /v1/check   ┌────────────────────────────────┐
 command line          ──────────────────▶ │ central server                 │ ──▶ the shop's public pages
                        personal token vg_ │ API, web page, tokens, cache,  │ ──▶ registries, public registers
                                           │ scoring, verdict, model keys   │ ──▶ a model (optional)
                                           └────────────────────────────────┘
                                                       ▲
                            the executor calls out:    │  POST /v1/executor/poll, /result
                            nothing is opened at home  │  executor token vx_
                                           ┌────────────────────────────────┐
                                           │ remote executor (optional)     │ ──▶ the shop's public pages
                                           │ no port, no data, no model key │     (seen from another network)
                                           └────────────────────────────────┘
```

| | Central server | Remote executor |
|---|---|---|
| Command | `vigie serve` | `vigie executor` |
| Runs on | a machine people can reach over HTTPS | any other network, a home server for instance |
| Listens | on its HTTP port, behind a proxy | on nothing |
| Holds | token hashes, cache, memory of risky shops, model keys | its own token |
| Decides the verdict | yes, always | never |
| Needed | yes | no: without one, nothing changes |

## The life of a check

1. A client sends **the address of the site** and a personal token. The extension adds the title and
   the declared brand of the product on screen; the other clients send the address only.
2. The server authenticates the token before it looks at anything else, then answers from its cache when it
   read this site recently.
3. Otherwise it reads the shop's public pages through the guarded fetcher, and asks the registries.
4. If the shop did not let the server read it (some refuse the addresses of hosting providers), and an
   executor asked for work in the last 50 seconds, the server gives it the address. The executor reads the
   site from its own network and returns a report: states, reason codes and numbers, never page content.
5. The server checks that report field by field, then computes the score and the verdict itself.
6. The client shows the verdict, the score, the coverage and the reasons.

A report read by an executor says `"remote": true`. The model layer and the [known networks](NETWORKS.md)
apply only to sites the central server read itself.

## The clients

All of them call the same endpoint with the same kind of token.

| Client | Sends | Keeps the token in |
|---|---|---|
| [Web page](USAGE.md#web-page), also installable as an app | the site's address | the browser's local storage, on that device |
| [Browser extension](USAGE.md#browser-extension) | the site's address, and the title and brand of the product on screen | the extension's local storage |
| [Phone shortcuts](MOBILE.md) | the address of the site whose page is shared | the shortcut |
| [API](API.md) | what you write | where you put it |

## See also

- [Safeguards](SAFEGUARDS.md): what protects the server and the network an executor runs in.
- [Deployment](DEPLOY.md): how to run both parts.
- [Design and plan](PLAN.md): the reasons behind each choice.
