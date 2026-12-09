# Phones

There is no app to install: the phone's share menu calls the same API as the browser extension.
Each person uses **their own token** (see [API.md](API.md)). Anyone holding the phone unlocked can read the
token from the shortcut, so revoke it if the phone is lost: `vigie token revoke <id>`.

In the examples the server is `https://vigie.example.org`.

## iPhone and iPad — Shortcuts

Create a shortcut named **Vigie** in the Shortcuts app:

1. Shortcut details (ⓘ) → enable **Show in Share Sheet**, and limit the accepted types to **URLs** and
   **Safari web pages**.
2. **Get URLs from Input** — input: *Shortcut Input*.
3. **Get Component of URL** — component: *Host*.
4. **Text** — `https://` followed by the *Component of URL* variable, then `/`.
   Only the site's address is sent, not the page.
5. **Get Contents of URL**
   - URL: `https://vigie.example.org/v1/check`
   - Method: **POST**
   - Headers: `Authorization` = `Bearer ` followed by the token
   - Request Body: **JSON**, with `url` = the *Text* from step 4 and `lang` = `fr`
6. **Get Dictionary Value** — *Value* for `verdict_label` in *Contents of URL*.
7. **Get Dictionary Value** — *Value* for `signals` in *Contents of URL*, then
   **Repeat with Each**: **Get Dictionary Value** `state`; **If** it *is* `hit`: **Get Dictionary Value**
   `message` and **Add to Variable** `Raisons`.
8. **Show Result** — the verdict label, a line break, then `Raisons`.

Use it from Safari: **Share → Vigie**.

If the answer is an error, the dictionary has a single `error` key (`unauthorized`, `rate_limited`, …) and no
`verdict_label`: the result is then empty, which means the check did not happen — not that the shop is fine.

## Android — HTTP Shortcuts

With the open-source app [HTTP Shortcuts](https://http-shortcuts.rmy.ch/):

1. Create a **Regular shortcut** named *Vigie*.
2. **Basic request settings** — Method **POST**, URL `https://vigie.example.org/v1/check`.
3. **Request headers** — add `Authorization` = `Bearer <token>`.
4. **Request body** — type **Custom text**, content type `application/json`:

   ```json
   {"url": "https://{{host}}/", "lang": "fr"}
   ```

   where `host` is a variable filled by this snippet in **Scripting → Run before execution**:

   ```js
   const shared = getVariable('shared');
   const m = /^https?:\/\/([^\/?#:]+)/i.exec(shared);
   if (!m) { abort(); }
   setVariable('host', m[1]);
   ```

   and `shared` is a **Static variable** with *Allow receiving value from share dialog* enabled.
5. **Response handling** — display type **Dialog**, and in **Scripting → Run on success**:

   ```js
   const r = JSON.parse(response.body);
   const reasons = r.signals.filter(s => s.state === 'hit').map(s => '• ' + s.message).join('\n');
   showDialog(reasons || '—', r.verdict_label + ' — ' + r.domain);
   ```

6. In **Trigger & execution settings**, enable **Show as app shortcut / share target**.

Use it from the browser: **Share → HTTP Shortcuts → Vigie**.

## Good practice

- Always use `https://`. The token is a password.
- One token per person and per device makes a lost phone a one-line fix.
- These recipes were written from the two apps' documented actions and have not been run on a device as part
  of this repository's tests; the API they call is covered by the server's tests.
