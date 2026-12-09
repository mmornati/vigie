# Vigie browser extension

One click on the toolbar button asks your Vigie server about the shop in the current tab and shows the answer.

## What it does and does not do

- It acts **only when you click** the button. It never runs inside pages and has no access to their content.
- It sends your server **the site's address only** (`https://shop.example/`), never the page you are on.
- It can contact **one server**: the one you enter in the settings. Permission is requested for that address
  alone; the extension has no general access to websites.
- The token is stored on this device (not synchronised) and is sent only to that server, over HTTPS, never
  across a redirect.
- Everything displayed is written as plain text.

## Install (unpacked)

**Chrome, Edge, Brave** — open `chrome://extensions`, enable *Developer mode*, choose *Load unpacked* and
select this `extension/` folder.

**Firefox** (128 or later) — open `about:debugging#/runtime/this-firefox`, choose *Load Temporary Add-on* and
select `extension/manifest.json`. A temporary add-on is removed when Firefox closes; a permanent install needs
a signed package.

Then open the extension's settings, enter the server address and the personal token you were given, and
accept the permission request for that server.

## Safari (not built yet)

Safari needs the extension wrapped in an app with Xcode. This has not been done or tested for
Vigie; the steps Apple documents are:

```
xcrun safari-web-extension-converter extension/ --project-location build/safari --app-name Vigie
```

then build the generated project in Xcode and enable the extension in Safari's settings. On an
iPhone, an app signed with a free Apple ID stops working after 7 days, so the Shortcut of
[docs/MOBILE.md](../docs/MOBILE.md) remains the recommended way on iOS.

## Tests

```bash
node --test extension/tests/lib.test.mjs
```
