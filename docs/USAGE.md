# Use it

Vigie is a server you ask from its own web page, or from the place you already are. Everything below needs two
things from whoever runs the server: **its address** and **your personal token**. A personal link holds both.

## Browser extension

For Chrome, Edge, Brave and Firefox (128 or later).

1. Download `vigie-extension-<version>.zip` from the latest
   [release](https://github.com/mmornati/vigie/releases/latest) and unzip it (or take the `extension/`
   folder of the repository).
2. **Chrome, Edge, Brave**: open `chrome://extensions`, enable *Developer mode*, choose *Load unpacked* and
   select the folder. **Firefox**: open `about:debugging#/runtime/this-firefox`, choose *Load Temporary
   Add-on* and select `manifest.json` (a temporary add-on is removed when Firefox closes).
3. Open the extension's settings, enter the server address and your token, and accept the permission
   request for that server.
4. On any shop, click the Vigie button.

![The popup: verdict, score, coverage and reasons](assets/popup.png){ .shot }

The popup shows the verdict, the score, the share of checks that could be run, then three lists: what was
found, what could not be checked, and what looks fine.

The server keeps an answer for a day. Under the lists, the popup says when the site was read ("Checked 5 h
ago"); when the answer came from that memory, **Check again** asks the server to read the site anew.

The extension acts only when you click. It sends the site's address and, on a product page, the
article's title and brand; never the rest of the page. It can contact one
server only: yours. For Safari on a Mac, a locally signed build is attached to
[release v0.1.0](https://github.com/mmornati/vigie/releases/tag/v0.1.0); on an iPhone use the Shortcut below.

## Web page

The server has a page of its own, at its address (`https://vigie.example/`). Paste the address of a shop, or
a whole message that contains one, and press **Check**.

The first time, the page needs your token. The person who runs the server sends you a **personal link**: open
it once on each device and it is done. The link is as secret as the token: do not forward it. "Remove the
token from this device" at the bottom of the page forgets it.

### Install it as an app

The page can sit on the home screen, with its icon and without the browser's bars.

- **iPhone, iPad**: open the page in Safari, tap **Share**, then **Add to Home Screen**. The installed app does
  not share Safari's storage, so it asks for the token once: **paste your personal link** in it.
- **Android, and Chrome or Edge on a computer**: press **Install** at the bottom of the page when it appears,
  or use the browser's menu, **Install app** or **Add to Home screen**.

The app needs a connection: the server does the work. It does not appear in the phone's share menu; for that,
use the [Shortcut or HTTP Shortcuts](MOBILE.md).

### What it sends

The page sends the site's address only. It cannot see the product you were looking at: for that, use the
browser extension.

## Phone

On iOS, a Shortcut in the share sheet; on Android, the free HTTP Shortcuts app. Both send the address of the
page you share and show the answer. Step-by-step recipes: [Phones](MOBILE.md).

## Command line

On the machine where Vigie is built, no server or token is needed:

```bash
./vigie check -lang en https://shop.example/
```

`-json` prints the raw report; `-refresh` reads the site again when a recent result is cached. Other
commands for whoever runs the server:

| Command | What it does |
|---|---|
| `vigie token add <name>`, `list`, `revoke <id>` | personal tokens ([API](API.md#tokens)) |
| `vigie token executor <name>` | token of a remote executor ([deployment](DEPLOY.md#optional-a-remote-executor)) |
| `vigie executors` | the remote executors of this server and their state: connected, silent, never connected, version, sites read |
| `vigie executor` | run as a remote executor: reads sites for a central server, listens on no port |
| `vigie stats` | how many answers were given, by verdict ([API](API.md#usage-figures)) |
| `vigie fingerprint <url>` | what could tie a shop to others, as an entry for [your list](NETWORKS.md) |
| `vigie record -out <dir> <url>` | saves what a check read, as a fixture to reproduce a wrong verdict |
| `vigie eval` | the verdicts on the repository's invented shops |

Against a running server, from anywhere:

```bash
curl -s https://vigie.example/v1/check -H "Authorization: Bearer $VIGIE_TOKEN" -H "Content-Type: application/json" -d '{"url":"https://shop.example/","lang":"en"}'
```

The full contract is in [API](API.md).

## Reading the answer

| Verdict | Meaning |
|---|---|
| **High risk** (red) | Several strong signals, or a very low score. Do not pay before you have checked by yourself. |
| **Caution** (orange) | Some signals, or a single serious one: a domain a few months old or a company that has ceased trading is never shown green. Read the reasons. |
| **No worrying signal** (green) | Nothing found, and enough could be checked. Not a guarantee. |
| **Could not analyse** | Too little could be checked to say anything, for instance on a site in a language Vigie cannot read yet. Never shown as green. |
| **Established site** | A long-standing, well-known site: the signals for young shops do not apply. |

Each reason is a sentence written by Vigie from its own findings. Text taken from the shop is never shown as
a reason.

## For the person who runs the server

Create one token per person, and revoke one without disturbing the others:

```bash
docker exec vigie /vigie token add "Mum"
```

```bash
docker exec vigie /vigie token revoke 0a1b2c3d
```

When `VIGIE_PUBLIC_URL` is set on the server, `token add` also prints a personal link
(`https://vigie.example/#token=…`). Send it to that person and nobody else: opening it sets their device up
for the [web page](#web-page).

A token is displayed once. See [Deployment](DEPLOY.md) before exposing the server.
