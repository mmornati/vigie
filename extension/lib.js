// Pure helpers shared by the popup and the options page. No browser API is
// used here, so this file is unit-tested with Node.

const TOKEN = /^vg_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$/;

/** True when s has the shape of a Vigie token. */
export function validToken(s) {
  return typeof s === "string" && TOKEN.test(s);
}

/**
 * The address sent to the server for a tab: the site's origin only. The path
 * and query of the page the person is reading never leave the browser.
 * Returns null for pages that are not public web pages.
 */
export function originOf(tabUrl) {
  let u;
  try {
    u = new URL(tabUrl);
  } catch {
    return null;
  }
  if (u.protocol !== "https:" && u.protocol !== "http:") return null;
  if (!u.hostname.includes(".") || u.username || u.password) return null;
  return u.protocol + "//" + u.hostname + "/";
}

const MAX_PRODUCT_FIELD = 200;

function shortText(v) {
  if (typeof v !== "string") return "";
  return v.replace(/\s+/g, " ").trim().slice(0, MAX_PRODUCT_FIELD);
}

function findProduct(node, depth) {
  if (!node || typeof node !== "object" || depth > 4) return null;
  if (Array.isArray(node)) {
    for (const item of node.slice(0, 50)) {
      const found = findProduct(item, depth + 1);
      if (found) return found;
    }
    return null;
  }
  const type = node["@type"];
  if (type === "Product" || (Array.isArray(type) && type.includes("Product"))) return node;
  return findProduct(node["@graph"], depth + 1);
}

/**
 * What is sent about the product page the person has open: the article's
 * title and the brand the page declares, and nothing else. `raw` is what
 * the page gave: its schema.org blocks (JSON text) and two Open Graph
 * values. Returns null when the page does not describe a product.
 */
export function productOf(raw) {
  if (!raw || typeof raw !== "object") return null;
  for (const block of Array.isArray(raw.ld) ? raw.ld.slice(0, 20) : []) {
    let doc;
    try {
      doc = JSON.parse(block);
    } catch {
      continue;
    }
    const p = findProduct(doc, 0);
    if (!p) continue;
    const name = shortText(p.name);
    const brand = shortText(typeof p.brand === "string" ? p.brand : p.brand && p.brand.name);
    if (name || brand) return { name, brand };
  }
  if (raw.ogType === "product" || raw.ogType === "og:product") {
    const name = shortText(raw.ogTitle);
    if (name) return { name, brand: "" };
  }
  return null;
}

/**
 * The body of a check request. The product is added only when the page
 * describes one.
 */
export function checkBody(origin, lang, refresh, product) {
  const body = { url: origin, lang };
  if (refresh) body.refresh = true;
  if (product) body.product = product;
  return body;
}

/**
 * Validates the server address typed in the options. HTTPS is required,
 * except for a server on this machine. Returns {origin, pattern} or {error}.
 */
export function normalizeServer(input) {
  let u;
  try {
    u = new URL(String(input).trim());
  } catch {
    return { error: "invalid" };
  }
  const local = u.hostname === "localhost" || u.hostname === "127.0.0.1";
  if (u.protocol !== "https:" && !(u.protocol === "http:" && local)) return { error: "https" };
  if (u.username || u.password) return { error: "invalid" };
  return { origin: u.origin, pattern: u.protocol + "//" + u.hostname + "/*" };
}

/**
 * The token to store when the settings are saved. A saved token belongs to
 * the server it was entered for: it is reused only if the address has not
 * changed. Pointing the extension at another server requires typing a token
 * again, so an old one is never sent somewhere new. Returns null when no
 * acceptable token is available.
 */
export function tokenToSave(typed, saved, newOrigin) {
  const fresh = String(typed || "").trim();
  if (fresh) return validToken(fresh) ? fresh : null;
  if (saved && saved.server === newOrigin && validToken(saved.token)) return saved.token;
  return null;
}

const ORDER = { hit: 0, unknown: 1, clear: 2 };

/** Signals with something to say first: findings, then what could not be checked. */
export function sortSignals(signals) {
  return [...(signals || [])]
    .filter((s) => s && s.state in ORDER)
    .sort((a, b) => ORDER[a.state] - ORDER[b.state] || (b.penalty || 0) - (a.penalty || 0));
}

/** Message key for a failed request. */
export function errorKey(status) {
  if (status === 401) return "errToken";
  if (status === 429) return "errRate";
  if (status === 503) return "errBusy";
  if (status === 400) return "errRefused";
  return "errServer";
}

const VERDICTS = new Set(["green", "orange", "red", "unknown", "established"]);

/**
 * Checks the shape of a server answer before anything is displayed. The
 * server is trusted, but a wrong address in the options could point at
 * anything: only expected fields with expected types get through.
 */
export function parseReport(data) {
  if (!data || typeof data !== "object" || !VERDICTS.has(data.verdict)) return null;
  const text = (v, max) => (typeof v === "string" ? v.slice(0, max) : "");
  const num = (v) => (Number.isFinite(v) ? Math.max(0, Math.min(100, Math.round(v))) : 0);
  return {
    verdict: data.verdict,
    label: text(data.verdict_label, 60),
    domain: text(data.domain, 255),
    score: num(data.score),
    coverage: num(data.coverage),
    summary: text(data.summary, 600),
    notice: text(data.notice, 300),
    links: linksOf(data.links),
    cached: data.cached === true,
    checkedAt: timeOf(data.checked_at),
    signals: sortSignals(Array.isArray(data.signals) ? data.signals.slice(0, 30) : []).map((s) => ({
      state: s.state,
      message: text(s.message, 300),
    })),
  };
}

// The only places a result may link to: the review services the server
// names. A link anywhere else is dropped, whatever the server says.
const LINK_HOSTS = new Set(["fr.trustpilot.com", "www.trustpilot.com", "www.signal-arnaques.com"]);

/** Links to what other people say about the site: https, known hosts only. */
export function linksOf(list) {
  const out = [];
  for (const l of Array.isArray(list) ? list.slice(0, 6) : []) {
    if (!l || typeof l.url !== "string" || typeof l.label !== "string" || l.url.length > 400) continue;
    let u;
    try {
      u = new URL(l.url);
    } catch {
      continue;
    }
    if (u.protocol !== "https:" || !LINK_HOSTS.has(u.hostname) || u.username || u.password || u.port) continue;
    out.push({ label: l.label.slice(0, 60), url: u.href });
  }
  return out.slice(0, 3);
}

/** Milliseconds of an ISO date, or null when it is not one. */
function timeOf(v) {
  if (typeof v !== "string" || v.length > 40) return null;
  const ms = Date.parse(v);
  return Number.isFinite(ms) ? ms : null;
}

/**
 * How old a result is, as a message key and a number: an answer served from
 * the server's cache can be a day old, and the person should know.
 */
export function ageOf(checkedAt, now) {
  if (checkedAt === null || !Number.isFinite(now)) return null;
  const minutes = Math.floor((now - checkedAt) / 60000);
  if (minutes < 2) return { key: "ageNow", n: 0 };
  if (minutes < 60) return { key: "ageMinutes", n: minutes };
  if (minutes < 48 * 60) return { key: "ageHours", n: Math.floor(minutes / 60) };
  return { key: "ageDays", n: Math.floor(minutes / 1440) };
}

const STRINGS = {
  fr: {
    setup: "Indiquez l'adresse de votre serveur Vigie et votre jeton.",
    openOptions: "Ouvrir les réglages",
    notAShop: "Cette page n'est pas un site web public.",
    checking: "Analyse en cours…",
    score: "Score",
    coverage: "vérifications possibles",
    findings: "Ce qui a été trouvé",
    unknowns: "Ce qui n'a pas pu être vérifié",
    clears: "Ce qui est en ordre",
    errToken: "Jeton refusé. Vérifiez-le dans les réglages.",
    errRate: "Trop de demandes. Réessayez plus tard.",
    errBusy: "Le serveur est occupé. Réessayez dans un instant.",
    errRefused: "Cette adresse ne peut pas être analysée.",
    errServer: "Le serveur Vigie ne répond pas correctement.",
    errNetwork: "Impossible de joindre le serveur Vigie.",
    disclaimer: "Avis automatique, à titre indicatif. Aucun signal n'est une preuve.",
    ageNow: "Analysé à l'instant.",
    ageMinutes: "Analysé il y a {n} min.",
    ageHours: "Analysé il y a {n} h.",
    ageDays: "Analysé il y a {n} jours.",
    recheck: "Analyser à nouveau",
    links: "Ce qu'en disent les autres :",
    optServer: "Adresse du serveur",
    optToken: "Jeton personnel",
    optSave: "Enregistrer",
    optSaved: "Réglages enregistrés.",
    optBadServer: "Adresse invalide.",
    optNeedHttps: "L'adresse doit commencer par https://",
    optBadToken: "Ce jeton n'a pas la bonne forme.",
    optDenied: "L'autorisation de contacter ce serveur a été refusée.",
    optTokenKept: "Un jeton est enregistré pour ce serveur. Laissez vide pour le conserver.",
    optNewServer: "Nouvelle adresse de serveur : saisissez le jeton correspondant.",
  },
  en: {
    setup: "Enter your Vigie server address and your token.",
    openOptions: "Open settings",
    notAShop: "This page is not a public website.",
    checking: "Checking…",
    score: "Score",
    coverage: "of checks could be run",
    findings: "What was found",
    unknowns: "What could not be checked",
    clears: "What looks fine",
    errToken: "Token refused. Check it in the settings.",
    errRate: "Too many requests. Try again later.",
    errBusy: "The server is busy. Try again in a moment.",
    errRefused: "This address cannot be analysed.",
    errServer: "The Vigie server did not answer properly.",
    errNetwork: "Cannot reach the Vigie server.",
    disclaimer: "Automated opinion, for guidance only. No signal is proof.",
    ageNow: "Checked just now.",
    ageMinutes: "Checked {n} min ago.",
    ageHours: "Checked {n} h ago.",
    ageDays: "Checked {n} days ago.",
    recheck: "Check again",
    links: "What others say:",
    optServer: "Server address",
    optToken: "Personal token",
    optSave: "Save",
    optSaved: "Settings saved.",
    optBadServer: "Invalid address.",
    optNeedHttps: "The address must start with https://",
    optBadToken: "This token does not have the right shape.",
    optDenied: "Permission to contact this server was refused.",
    optTokenKept: "A token is saved for this server. Leave empty to keep it.",
    optNewServer: "New server address: enter the token for it.",
  },
};

/** "fr" for French browsers, "en" otherwise. */
export function pickLang(tag) {
  return String(tag || "").toLowerCase().startsWith("fr") ? "fr" : "en";
}

/** UI string for a key; {n} is replaced by a whole number. */
export function t(lang, key, n) {
  const s = (STRINGS[lang] || STRINGS.en)[key] || key;
  return Number.isInteger(n) ? s.replace("{n}", String(n)) : s;
}
