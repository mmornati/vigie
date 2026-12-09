import { normalizeServer, pickLang, t, tokenToSave } from "./lib.js";

const api = globalThis.browser ?? globalThis.chrome;
const lang = pickLang(navigator.language);
const $ = (id) => document.getElementById(id);
const say = (key) => { $("message").textContent = t(lang, key); };

$("l-server").textContent = t(lang, "optServer");
$("l-token").textContent = t(lang, "optToken");
$("save").textContent = t(lang, "optSave");

const saved = await api.storage.local.get(["server", "token"]);
if (saved.server) $("server").value = saved.server;
// The saved token is never put back into the page.
if (saved.token) $("hint").textContent = t(lang, "optTokenKept");

$("form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const server = normalizeServer($("server").value);
  if (server.error) return say(server.error === "https" ? "optNeedHttps" : "optBadServer");
  const typed = $("token").value.trim();
  const token = tokenToSave(typed, saved, server.origin);
  if (!token) return say(!typed && saved.token && saved.server !== server.origin ? "optNewServer" : "optBadToken");

  // Permission is asked for this one server only, never for all sites.
  let granted = false;
  try {
    granted = await api.permissions.request({ origins: [server.pattern] });
  } catch {
    granted = false;
  }
  if (!granted) return say("optDenied");

  // local, not sync: the token stays on this device.
  await api.storage.local.set({ server: server.origin, token });
  saved.server = server.origin;
  saved.token = token;
  $("token").value = "";
  $("hint").textContent = t(lang, "optTokenKept");
  say("optSaved");
});
