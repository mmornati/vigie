// The web page of a Vigie server: paste a shop's address, read the result.
// Same origin as the API, no third-party code, nothing rendered as HTML.
import { ageOf, checkBody, errorKey, originOf, parseReport, pickLang, t, validToken } from "./lib.js";
import { addressIn, failureNote, installWay, tokenFromHash, tokenIn } from "./page.js";

const lang = pickLang(navigator.language);
const $ = (id) => document.getElementById(id);
const KEY = "vigie.token";

const TEXT = {
  fr: {
    setup: "Cet appareil n'a pas encore de jeton. Ouvrez le lien personnel qu'on vous a envoyé, ou collez ici ce lien ou votre jeton.",
    installIos: "Pour avoir Vigie comme une application : touchez Partager, puis « Sur l'écran d'accueil ». L'application installée demandera une fois votre lien personnel.",
    installPrompt: "Vigie peut s'installer comme une application sur cet appareil.",
    installGo: "Installer",
    token: "Jeton personnel",
    save: "Enregistrer",
    badToken: "Ce jeton n'a pas la bonne forme.",
    url: "Adresse de la boutique",
    paste: "Coller",
    go: "Vérifier",
    noAddress: "Collez l'adresse d'un site, par exemple https://boutique.example",
    forget: "Retirer le jeton de cet appareil",
    forgotten: "Jeton retiré de cet appareil.",
  },
  en: {
    setup: "This device has no token yet. Open the personal link you were sent, or paste that link or your token here.",
    installIos: "To have Vigie as an app: tap Share, then \"Add to Home Screen\". The installed app will ask once for your personal link.",
    installPrompt: "Vigie can be installed as an app on this device.",
    installGo: "Install",
    token: "Personal token",
    save: "Save",
    badToken: "This token does not have the right shape.",
    url: "Shop address",
    paste: "Paste",
    go: "Check",
    noAddress: "Paste a site's address, for example https://shop.example",
    forget: "Remove the token from this device",
    forgotten: "Token removed from this device.",
  },
};
const tt = (key) => (TEXT[lang] || TEXT.en)[key];

function status(text) {
  $("status").textContent = text || "";
}

function store() {
  try {
    return window.localStorage;
  } catch {
    return null; // private mode on some browsers: the token lives for this page only
  }
}
let memoryToken = "";
const getToken = () => memoryToken || store()?.getItem(KEY) || "";
function setToken(token) {
  memoryToken = token;
  try {
    if (token) store()?.setItem(KEY, token);
    else store()?.removeItem(KEY);
  } catch {
    // Kept in memory only.
  }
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
  $("notice").textContent = report.notice;
  $("notice").hidden = !report.notice;
  $("summary").textContent = report.summary;
  $("summary").hidden = !report.summary;
  const by = (state) => report.signals.filter((s) => s.state === state);
  $("h-hit").textContent = t(lang, "findings");
  $("h-hit").hidden = !fill("hit", by("hit"));
  $("h-unknown").textContent = t(lang, "unknowns");
  $("h-unknown").hidden = !fill("unknown", by("unknown"));
  $("h-clear").textContent = t(lang, "clears");
  $("d-clear").hidden = !fill("clear", by("clear"));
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
  $("disclaimer").textContent = t(lang, "disclaimer");
  const age = ageOf(report.checkedAt, Date.now());
  $("age").textContent = age ? t(lang, age.key, age.n) : "";
  const again = $("recheck");
  again.textContent = t(lang, "recheck");
  again.hidden = !report.cached;
  again.disabled = false;
  $("result").hidden = false;
}

function show() {
  const ready = validToken(getToken());
  $("setup").hidden = ready;
  $("ask").hidden = !ready;
  $("forget").hidden = !ready;
  if (!ready) $("result").hidden = true;
}

let last = "";

async function check(origin, refresh) {
  last = origin;
  status(t(lang, "checking"));
  $("result").hidden = true;
  $("go").disabled = true;
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), 90000);
  const send = () =>
    fetch("/v1/check", {
      method: "POST",
      headers: { "Content-Type": "application/json", Authorization: "Bearer " + getToken() },
      body: JSON.stringify(checkBody(origin, lang, refresh, null)),
      redirect: "error",
      credentials: "omit",
      cache: "no-store",
      referrerPolicy: "no-referrer",
      signal: abort.signal,
    });
  let response;
  try {
    try {
      response = await send();
    } catch (e) {
      // A phone that changes network loses a request now and then: asking
      // again is harmless, the answer is the same.
      if (abort.signal.aborted) throw e;
      await new Promise((r) => setTimeout(r, 800));
      response = await send();
    }
  } catch (e) {
    // The browser's own words for the failure, so that the person who runs
    // the server can tell a lost connection from a blocked request.
    return status(t(lang, "errNetwork") + failureNote(e, abort.signal.aborted, navigator.onLine));
  } finally {
    clearTimeout(timer);
    $("go").disabled = false;
  }
  if (response.status === 401) {
    // A revoked token is of no use: ask for another.
    setToken("");
    show();
    return status(t(lang, "errToken"));
  }
  if (!response.ok) return status(t(lang, errorKey(response.status)));
  let report = null;
  try {
    report = parseReport(await response.json());
  } catch {
    report = null;
  }
  if (!report) return status(t(lang, "errServer"));
  render(report);
}

function start() {
  document.documentElement.lang = lang;
  for (const [id, key] of [["setup-text", "setup"], ["token-label", "token"], ["token-save", "save"], ["url-label", "url"], ["paste", "paste"], ["go", "go"], ["forget", "forget"]]) {
    $(id).textContent = tt(key);
  }

  // A personal link carries the token after "#": that part of an address is
  // never sent to a server. It is stored, then removed from the address bar
  // and from the history entry.
  // The link may also be opened while the page is already there.
  const takeLink = () => {
    const fromLink = tokenFromHash(location.hash);
    if (location.hash) history.replaceState(null, "", location.pathname);
    if (fromLink) {
      setToken(fromLink);
      status("");
    }
    show();
  };
  window.addEventListener("hashchange", takeLink);
  takeLink();

  $("setup").addEventListener("submit", (e) => {
    e.preventDefault();
    // The token alone, or the whole personal link: an app installed on a
    // phone keeps its own storage and cannot open the link itself.
    const typed = tokenIn($("token").value);
    $("token").value = "";
    if (!validToken(typed)) {
      $("setup-error").textContent = tt("badToken");
      return;
    }
    $("setup-error").textContent = "";
    setToken(typed);
    status("");
    show();
  });

  $("ask").addEventListener("submit", (e) => {
    e.preventDefault();
    const origin = originOf(addressIn($("url").value));
    if (!origin) return status(tt("noAddress"));
    check(origin, false);
  });

  $("recheck").addEventListener("click", () => {
    $("recheck").disabled = true;
    if (last) check(last, true);
  });

  if (navigator.clipboard?.readText) {
    const paste = $("paste");
    paste.hidden = false;
    paste.addEventListener("click", async () => {
      try {
        $("url").value = (await navigator.clipboard.readText()).slice(0, 2000);
        $("url").focus();
      } catch {
        // The browser refused: the person pastes by hand.
        paste.hidden = true;
      }
    });
  }

  // Installing: the browser's own prompt where there is one, the two taps
  // to make on an iPhone otherwise, nothing once it runs from the home screen.
  let offer = null;
  const standalone = () => window.matchMedia?.("(display-mode: standalone)").matches || navigator.standalone === true;
  const install = () => {
    const way = installWay(standalone(), offer !== null, navigator.userAgent, navigator.maxTouchPoints);
    $("install").hidden = way !== "prompt" && way !== "ios";
    $("install-text").textContent = way === "prompt" ? tt("installPrompt") : way === "ios" ? tt("installIos") : "";
    $("install-go").hidden = way !== "prompt";
  };
  $("install-go").textContent = tt("installGo");
  $("install-go").addEventListener("click", async () => {
    const asked = offer;
    offer = null;
    install();
    try {
      await asked?.prompt();
    } catch {
      // The browser declined: nothing to do.
    }
  });
  window.addEventListener("beforeinstallprompt", (e) => {
    e.preventDefault();
    offer = e;
    install();
  });
  window.addEventListener("appinstalled", () => {
    offer = null;
    install();
  });
  install();

  $("forget").addEventListener("click", () => {
    setToken("");
    $("url").value = "";
    show();
    status(tt("forgotten"));
  });

  show();
}

start();
