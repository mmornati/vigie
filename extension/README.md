# Vigie browser extension

One click on the toolbar button asks your Vigie server about the shop in the current tab and shows the answer.

## What it does and does not do

- It acts **only when you click** the button. At that moment it reads, in the page you have open, what the
  page declares about the product it shows; it runs in no other page and at no other time.
- It sends your server **the site's address** (`https://shop.example/`), never the address of the page you
  are on. On a product page it adds **the article's title and declared brand**, so that the server can say
  whether it is a widely counterfeited brand sold by a shop nobody can identify. Nothing else of the page
  is sent, and the server does not keep it.
- It can contact **one server**: the one you enter in the settings. Permission is requested for that address
  alone; the extension has no general access to websites.
- The token is stored on this device (not synchronised) and is sent only to that server, over HTTPS, never
  across a redirect.
- Everything displayed is written as plain text.
- Under a result, two links open what other people say about the site (Trustpilot, Signal-Arnaques) in a new
  tab. The extension does not read those pages; it only accepts links to these services.
- When a site could not be read, the popup says why (refused, no answer, no connection).
- The server keeps an answer for a day. The popup says when the site was read, and **Check again** asks for
  a new analysis when the answer came from that memory.

## Install (unpacked)

Take this folder, or `vigie-extension-<version>.zip` from a
[release](https://github.com/mmornati/vigie/releases), unzipped.

**Chrome, Edge, Brave** — open `chrome://extensions`, enable *Developer mode*, choose *Load unpacked* and
select the folder.

**Firefox** (128 or later) — open `about:debugging#/runtime/this-firefox`, choose *Load Temporary Add-on* and
select `extension/manifest.json`. A temporary add-on is removed when Firefox closes; a permanent install needs
a signed package.

Then open the extension's settings, enter the server address and the personal token you were given, and
accept the permission request for that server.

## Safari (macOS)

A build for macOS 12 or later is attached to some [releases](https://github.com/mmornati/vigie/releases)
as `Vigie-Safari-<version>-macos.zip` (it is made by hand with Xcode, not by the release workflow; the one
of v0.1.0 has no **Check again** button). It is signed locally only: no Apple developer certificate, not
notarised.

1. Unzip, move `Vigie.app` to Applications, then right-click it and choose *Open*.
2. In Safari, Settings, Advanced: enable *Show features for web developers*. Then Settings, Developer:
   enable *Allow unsigned extensions*. Safari turns this off again each time it quits.
3. Safari, Settings, Extensions: enable Vigie, then enter the server address and your token.

The build has been registered with Safari on one Mac; a full check from Safari has not been run yet.
Safari does not support the `open_in_tab` option, so the settings page may open differently.

To build it yourself (needs Xcode):

```bash
xcrun safari-web-extension-converter extension/ --project-location build/safari --app-name Vigie --macos-only --no-open --bundle-identifier io.github.mmornati.vigie
```

The converter gives the app and its extension identifiers that differ in case; make the app's
`PRODUCT_BUNDLE_IDENTIFIER` all lower case in the generated project before building, or the build fails.
Strip the binaries (`strip -S -x`) and re-sign before sharing the app: a release build otherwise carries
the paths of the machine that built it.

There is no iPhone or iPad build. An app signed with a free Apple ID stops working there after 7 days, so
the Shortcut of [docs/MOBILE.md](../docs/MOBILE.md) remains the way on iOS.

## Tests

```bash
node --test extension/tests/lib.test.mjs
```
