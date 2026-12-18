import { ageOf, errorKey, originOf, parseReport, pickLang, t, validToken } from "./lib.js";

const api = globalThis.browser ?? globalThis.chrome;
const lang = pickLang(navigator.language);
const $ = (id) => document.getElementById(id);

// Everything is written with textContent: nothing received from the network
// is ever interpreted as HTML.
function status(key) {
  $("status").textContent = key ? t(lang, key) : "";
}

function fill(state, items) {
  const list = $("l-" + state);
  list.replaceChildren();
  for (const s of items) {
    const li = document.createElement("li");
    li.textContent = s.message;
    list.append(li);
  }
  return items.length > 0;
}

function render(report) {
  status("");
  $("verdict").className = "verdict " + report.verdict;
  $("label").textContent = report.label || report.verdict;
  $("domain").textContent = report.domain;
  $("figures").textContent = `${t(lang, "score")} ${report.score}/100 · ${report.coverage} % ${t(lang, "coverage")}`;
  // Plain text only: textContent never interprets markup.
  $("summary").textContent = report.summary;
  $("summary").hidden = !report.summary;
  const by = (state) => report.signals.filter((s) => s.state === state);
  $("h-hit").textContent = t(lang, "findings");
  $("h-hit").hidden = !fill("hit", by("hit"));
  $("h-unknown").textContent = t(lang, "unknowns");
  $("h-unknown").hidden = !fill("unknown", by("unknown"));
  $("h-clear").textContent = t(lang, "clears");
  $("d-clear").hidden = !fill("clear", by("clear"));
  $("disclaimer").textContent = t(lang, "disclaimer");
  // An answer can come from the server's cache: say how old it is, and let
  // the person ask for the site to be read again.
  const age = ageOf(report.checkedAt, Date.now());
  $("age").textContent = age ? t(lang, age.key, age.n) : "";
  const again = $("recheck");
  again.textContent = t(lang, "recheck");
  again.hidden = !report.cached;
  again.disabled = false;
  $("result").hidden = false;
}

function askForSetup() {
  status("setup");
  const button = $("options");
  button.textContent = t(lang, "openOptions");
  button.hidden = false;
  button.addEventListener("click", () => api.runtime.openOptionsPage());
}

async function main(refresh = false) {
  const { server, token } = await api.storage.local.get(["server", "token"]);
  if (!server || !validToken(token)) return askForSetup();

  const [tab] = await api.tabs.query({ active: true, currentWindow: true });
  const origin = originOf(tab?.url);
  if (!origin) return status("notAShop");

  status("checking");
  $("result").hidden = true;
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), 50000);
  let response;
  try {
    response = await fetch(server + "/v1/check", {
      method: "POST",
      headers: { "Content-Type": "application/json", Authorization: "Bearer " + token },
      body: JSON.stringify(refresh ? { url: origin, lang, refresh: true } : { url: origin, lang }),
      // The token must never follow a redirect to another address, and no
      // cookie or referrer accompanies the request.
      redirect: "error",
      credentials: "omit",
      cache: "no-store",
      referrerPolicy: "no-referrer",
      signal: abort.signal,
    });
  } catch {
    return status("errNetwork");
  } finally {
    clearTimeout(timer);
  }
  if (!response.ok) return status(errorKey(response.status));
  let report = null;
  try {
    report = parseReport(await response.json());
  } catch {
    // fall through
  }
  if (!report) return status("errServer");
  render(report);
}

$("recheck").addEventListener("click", () => {
  $("recheck").disabled = true;
  main(true).catch(() => status("errServer"));
});

main().catch(() => status("errServer"));
