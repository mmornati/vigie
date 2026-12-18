# Vigie

**Check an online shop before you pay.** Vigie (French for *lookout*) analyses a shop in a few seconds and
tells you why it looks trustworthy or risky. It needs no reviews and no blacklist: it inspects technical and
consistency signals, so it can flag a shop that was created last week.

![The extension popup on an invented shop: High risk, with the reasons](assets/popup.png){ .shot }

## What it is

Vigie is **a small server with an API**, not a website. You run it for your family; each person gets a
personal token and reaches it from where they already are.

| You are on | You use | Guide |
|---|---|---|
| A computer | The browser extension (Chrome, Edge, Brave, Firefox) | [Use it](USAGE.md#browser-extension) |
| An iPhone or iPad | A Shortcut in the share sheet | [Phones](MOBILE.md) |
| An Android phone | The HTTP Shortcuts app | [Phones](MOBILE.md) |
| A terminal or a script | `vigie check`, or `POST /v1/check` | [API](API.md) |

## How a check works

1. You send the **address of the site** and your token. Never the page content.
2. Vigie reads the shop's public pages through a guarded fetcher, and asks the domain registry and the
   company registers.
3. **Thirteen signals** each end as a hit, a clear or an unknown. Plain code turns them into a score and a
   verdict. Unknown lowers coverage; a shop that could not be checked enough is never green.
4. Optionally, a model answers narrow questions about the pages. It may add a reason for suspicion and can
   never remove one.
5. You get a verdict, a score, the coverage and the reasons, in French or English.

Shops are read in French, English, German, Italian, Spanish and Dutch. In another language, what depends on
the wording is reported as unknown, never as fine.

The [animated diagram](https://mmornati.github.io/vigie/flow/) plays these steps one by one, and the
[video](https://mmornati.github.io/vigie/video/vigie/) tells the story in seventy seconds.

## Start here

- [Use it](USAGE.md): the extension, the phone, the command line.
- [Deployment](DEPLOY.md): the checklist before you expose it, Compose, Coolify.
- [API](API.md): the endpoint, the errors, the limits, the tokens.
- [Design and plan](PLAN.md): every signal, its weight and why.

!!! note "An indication, not a guarantee"
    A good score does not prove a shop is honest, and a bad score does not prove it is a scam. Vigie shows
    what it found so that you decide.
