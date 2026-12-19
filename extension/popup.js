import { ageOf, checkBody, errorKey, originOf, parseReport, pickLang, productOf, t, validToken } from "./lib.js";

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
  // Why the site could not be read, in the server's own fixed words.
  $("notice").textContent = report.notice;
  $("notice").hidden = !report.notice;
  // Review pages open in a new tab; lib.js kept known https hosts only.
  const links = $("links");
  links.replaceChildren(t(lang, "links"));
  for (const l of report.links) {
    const a = document.createElement("a");
    a.href = l.url;
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    a.textContent = l.label;
    links.append(a);
  }
  links.hidden = report.links.length === 0;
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

// Runs in the page the person has open, when they click the extension. It
// only collects what the page says about the product it shows; lib.js keeps
// the title and the brand and drops the rest before anything is sent.
function readPage() {
  const meta = (p) => document.querySelector(`meta[property="${p}"]`)?.content || "";
  const ld = [];
  for (const s of document.querySelectorAll('script[type="application/ld+json"]')) {
    if (ld.length >= 20) break;
    if (s.textContent.length <= 200000) ld.push(s.textContent);
  }
  return { ld, ogType: meta("og:type"), ogTitle: meta("og:title") };
}

async function productOfTab(tab) {
  try {
    const [res] = await api.scripting.executeScript({ target: { tabId: tab.id }, func: readPage });
    return productOf(res?.result);
  } catch {
    // Pages the browser protects, or a browser without the permission: the
    // shop is checked without the article.
    return null;
  }
}

function send(server, token, body, signal) {
  return fetch(server + "/v1/check", {
    method: "POST",
    headers: { "Content-Type": "application/json", Authorization: "Bearer " + token },
    body: JSON.stringify(body),
    // The token must never follow a redirect to another address, and no
    // cookie or referrer accompanies the request.
    redirect: "error",
    credentials: "omit",
    cache: "no-store",
    referrerPolicy: "no-referrer",
    signal,
  });
}

async function main(refresh = false) {
  const { server, token } = await api.storage.local.get(["server", "token"]);
  if (!server || !validToken(token)) return askForSetup();

  const [tab] = await api.tabs.query({ active: true, currentWindow: true });
  const origin = originOf(tab?.url);
  if (!origin) return status("notAShop");

  status("checking");
  $("result").hidden = true;
  const product = await productOfTab(tab);
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), 50000);
  let response;
  try {
    response = await send(server, token, checkBody(origin, lang, refresh, product), abort.signal);
    // A server older than 0.3 refuses a request that names a product.
    if (response.status === 400 && product) {
      response = await send(server, token, checkBody(origin, lang, refresh, null), abort.signal);
    }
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
