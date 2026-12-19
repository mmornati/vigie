import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { test } from "node:test";
import { linksOf } from "../lib.js";
import { ageOf, checkBody, errorKey, normalizeServer, originOf, parseReport, pickLang, productOf, sortSignals, t, tokenToSave, validToken } from "../lib.js";

const dir = new URL("../", import.meta.url);
const read = (name) => readFileSync(new URL(name, dir), "utf8");

test("only the origin of the page is sent", () => {
  assert.equal(originOf("https://shop.example.com/panier?client=42#x"), "https://shop.example.com/");
  assert.equal(originOf("http://shop.example.com:8080/a"), "http://shop.example.com/");
  for (const u of ["about:blank", "chrome://extensions", "file:///etc/passwd", "moz-extension://abc/popup.html",
    "javascript:alert(1)", "data:text/html,hi", "http://localhost/", "https://user:pw@shop.example.com/", "", undefined]) {
    assert.equal(originOf(u), null, String(u));
  }
});

test("server address must be https, except on this machine", () => {
  assert.deepEqual(normalizeServer(" https://vigie.example.org/some/path "), {
    origin: "https://vigie.example.org", pattern: "https://vigie.example.org/*",
  });
  assert.deepEqual(normalizeServer("https://vigie.example.org:8443"), {
    origin: "https://vigie.example.org:8443", pattern: "https://vigie.example.org/*",
  });
  assert.equal(normalizeServer("http://localhost:8080").origin, "http://localhost:8080");
  assert.equal(normalizeServer("http://vigie.example.org").error, "https");
  assert.equal(normalizeServer("ftp://vigie.example.org").error, "https");
  assert.equal(normalizeServer("https://u:p@vigie.example.org").error, "invalid");
  assert.equal(normalizeServer("not a url").error, "invalid");
});

test("token shape", () => {
  assert.ok(validToken("vg_0a1b2c3d_" + "A".repeat(43)));
  for (const bad of ["", "vg_0a1b2c3d_" + "A".repeat(42), "xx_0a1b2c3d_" + "A".repeat(43), null, 42]) {
    assert.equal(validToken(bad), false);
  }
});

test("signals are ordered: findings, unknowns, clears", () => {
  const sorted = sortSignals([
    { state: "clear" }, { state: "unknown" }, { state: "hit", penalty: 5 }, { state: "hit", penalty: 30 }, { state: "weird" }, null,
  ]);
  assert.deepEqual(sorted.map((s) => s.state + (s.penalty || "")), ["hit30", "hit5", "unknown", "clear"]);
  assert.deepEqual(sortSignals(undefined), []);
});

test("unexpected server answers are refused or reduced", () => {
  assert.equal(parseReport(null), null);
  assert.equal(parseReport({ verdict: "definitely-safe" }), null);
  assert.equal(parseReport("<html>"), null);
  const r = parseReport({
    verdict: "red", verdict_label: "x".repeat(500), domain: 42, score: 1e9, coverage: "85",
    signals: [{ state: "hit", message: { nested: true } }, { state: "hit", message: "ok", extra: "<img src=x>" }],
    extra: "ignored",
  });
  assert.equal(r.summary, "");
  assert.equal(parseReport({ verdict: "red", summary: "s".repeat(5000) }).summary.length, 600);
  assert.equal(parseReport({ verdict: "red", summary: { html: "<b>" } }).summary, "");
  assert.equal(r.label.length, 60);
  assert.equal(r.domain, "");
  assert.equal(r.score, 100);
  assert.equal(r.coverage, 0);
  assert.deepEqual(r.signals, [{ state: "hit", message: "" }, { state: "hit", message: "ok" }]);
  assert.equal(parseReport({ verdict: "green", signals: Array(500).fill({ state: "clear", message: "m" }) }).signals.length, 30);
});

test("links go to the review services only", () => {
  const ok = { label: "Avis sur Trustpilot", url: "https://fr.trustpilot.com/search?query=shop.example" };
  assert.deepEqual(linksOf([ok]), [ok]);
  for (const url of ["http://fr.trustpilot.com/x", "https://evil.example/", "javascript:alert(1)", "https://fr.trustpilot.com.evil.example/",
    "https://user@www.trustpilot.com/", "https://www.trustpilot.com:8443/", "nonsense", 42]) {
    assert.deepEqual(linksOf([{ label: "x", url }]), [], String(url));
  }
  assert.deepEqual(linksOf("<a>"), []);
  assert.equal(linksOf(Array(10).fill(ok)).length, 3);
  assert.equal(linksOf([{ ...ok, label: "l".repeat(200) }])[0].label.length, 60);
  const r = parseReport({ verdict: "unknown", notice: "n".repeat(900), links: [ok, { label: "x", url: "https://evil.example/" }] });
  assert.equal(r.notice.length, 300);
  assert.deepEqual(r.links, [ok]);
  assert.deepEqual(parseReport({ verdict: "red" }).links, []);
});

test("errors and languages", () => {
  assert.equal(errorKey(401), "errToken");
  assert.equal(errorKey(429), "errRate");
  assert.equal(errorKey(500), "errServer");
  assert.equal(pickLang("fr-FR"), "fr");
  assert.equal(pickLang("de"), "en");
  assert.equal(pickLang(undefined), "en");
  assert.notEqual(t("fr", "checking"), t("en", "checking"));
  assert.equal(t("xx", "checking"), t("en", "checking"));
});

test("manifest asks for nothing it does not need", () => {
  const m = JSON.parse(read("manifest.json"));
  assert.equal(m.manifest_version, 3);
  // "scripting" with "activeTab" reads the open page once, when the person
  // clicks the extension, to see which product it shows.
  assert.deepEqual(m.permissions.sort(), ["activeTab", "scripting", "storage"]);
  assert.equal(m.host_permissions, undefined, "no site access is granted at install time");
  assert.equal(m.content_scripts, undefined, "the extension never runs in a page the person did not ask about");
  assert.equal(m.background, undefined);
  assert.equal(m.content_security_policy, undefined, "the strict MV3 default applies");
  for (const p of m.optional_host_permissions) assert.notEqual(p, "<all_urls>");
});

test("pages never build HTML from data or run inline code", () => {
  for (const f of readdirSync(dir).filter((n) => n.endsWith(".js"))) {
    const src = read(f);
    for (const banned of ["innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function"]) {
      assert.ok(!src.includes(banned), `${f} uses ${banned}`);
    }
    assert.ok(!src.includes("storage.sync"), `${f}: the token must stay on the device`);
  }
  for (const f of readdirSync(dir).filter((n) => n.endsWith(".html"))) {
    const html = read(f);
    assert.ok(!/<script(?![^>]*\bsrc=)[^>]*>/.test(html), `${f} has an inline script`);
    assert.ok(!/\son[a-z]+\s*=/.test(html), `${f} has an inline event handler`);
    assert.ok(!/https?:\/\/(?!vigie\.example\.org)/.test(html), `${f} loads something remote`);
  }
});

test("the request cannot leak the token", () => {
  const src = read("popup.js");
  for (const needed of ['redirect: "error"', 'credentials: "omit"', 'referrerPolicy: "no-referrer"', "checkBody(origin, lang, refresh, product)"]) {
    assert.ok(src.includes(needed), `popup.js lacks ${needed}`);
  }
  assert.ok(!src.includes("console."), "nothing is logged");
});

test("a saved token is never reused for a different server", () => {
  const old = "vg_0a1b2c3d_" + "A".repeat(43);
  const fresh = "vg_11111111_" + "B".repeat(43);
  const saved = { server: "https://vigie.example.org", token: old };
  assert.equal(tokenToSave("", saved, "https://vigie.example.org"), old);
  assert.equal(tokenToSave("", saved, "https://evil.example.net"), null);
  assert.equal(tokenToSave("", saved, "https://vigie.example.org:8443"), null);
  assert.equal(tokenToSave("", saved, "http://vigie.example.org"), null);
  assert.equal(tokenToSave(" " + fresh + " ", saved, "https://evil.example.net"), fresh);
  assert.equal(tokenToSave("garbage", saved, "https://vigie.example.org"), null, "a bad typed token does not fall back to the saved one");
  assert.equal(tokenToSave("", {}, "https://vigie.example.org"), null);
  assert.equal(tokenToSave("", undefined, "https://vigie.example.org"), null);
  // The options page goes through this function and nothing else.
  const src = read("options.js");
  assert.ok(src.includes("tokenToSave(typed, saved, server.origin)"));
  assert.ok(!src.includes("|| saved.token"));
});

test("the age of a cached answer is shown, never trusted", () => {
  const r = parseReport({ verdict: "red", cached: true, checked_at: "2026-12-09T08:00:00Z" });
  assert.equal(r.cached, true);
  assert.equal(r.checkedAt, Date.parse("2026-12-09T08:00:00Z"));
  for (const bad of [undefined, 12, "yesterday", { html: "<b>" }, "x".repeat(100)]) {
    assert.equal(parseReport({ verdict: "red", checked_at: bad }).checkedAt, null, String(bad));
  }
  assert.equal(parseReport({ verdict: "red", cached: "true" }).cached, false);

  const at = Date.parse("2026-12-09T08:00:00Z");
  const after = (minutes) => ageOf(at, at + minutes * 60000);
  assert.deepEqual(after(0), { key: "ageNow", n: 0 });
  assert.deepEqual(after(-5), { key: "ageNow", n: 0 }, "a clock that disagrees is not an error");
  assert.deepEqual(after(17), { key: "ageMinutes", n: 17 });
  assert.deepEqual(after(60 * 5 + 20), { key: "ageHours", n: 5 });
  assert.deepEqual(after(60 * 24 * 3), { key: "ageDays", n: 3 });
  assert.equal(ageOf(null, at), null);
  assert.equal(t("fr", "ageHours", 5), "Analysé il y a 5 h.");
  assert.equal(t("en", "ageDays", 3), "Checked 3 days ago.");
  assert.equal(t("en", "ageDays", "<b>"), "Checked {n} days ago.");
});

test("the popup can ask for a fresh analysis, and only then", () => {
  const popup = read("popup.js");
  assert.match(popup, /checkBody\(origin, lang, refresh, product\)/);
  assert.deepEqual(checkBody("https://shop.example.com/", "en", true, null), { url: "https://shop.example.com/", lang: "en", refresh: true });
  assert.match(read("popup.html"), /<button id="recheck" type="button" hidden>/);
});

test("only the title and the brand of a product page are kept", () => {
  const ld = (o) => JSON.stringify(o);
  const product = {
    "@context": "https://schema.org", "@type": "Product", name: "  Zadig & Voltaire -\n Sac sunny  ",
    brand: { "@type": "Brand", name: "Ma boutique" }, sku: "A-1", description: "Long text",
    offers: { "@type": "Offer", price: "139.00", priceCurrency: "EUR", url: "https://shop.example.com/products/x?ref=42" },
  };
  assert.deepEqual(productOf({ ld: [ld({ "@type": "Organization", name: "Shop" }), ld(product)] }),
    { name: "Zadig & Voltaire - Sac sunny", brand: "Ma boutique" });
  assert.deepEqual(productOf({ ld: [ld({ "@graph": [{ "@type": "WebSite" }, { "@type": ["Product", "Thing"], name: "Sac", brand: "Atelier" }] })] }),
    { name: "Sac", brand: "Atelier" });
  assert.deepEqual(productOf({ ld: ["not json"], ogType: "product", ogTitle: "Baskets" }), { name: "Baskets", brand: "" });
  assert.equal(productOf({ ld: [ld(product)] }).name.length <= 200, true);
  assert.equal(productOf({ ld: [ld({ "@type": "Product", name: "x".repeat(900) })] }).name.length, 200);
  for (const raw of [null, undefined, "x", {}, { ld: "x" }, { ld: [ld({ "@type": "Organization", name: "Shop" })] },
    { ld: [], ogType: "website", ogTitle: "Accueil" }, { ld: [ld({ "@type": "Product", name: 42, brand: { name: {} } })] }]) {
    assert.equal(productOf(raw), null, JSON.stringify(raw));
  }
});

test("the request names a product only when there is one", () => {
  assert.deepEqual(checkBody("https://shop.example.com/", "fr", false, null), { url: "https://shop.example.com/", lang: "fr" });
  assert.deepEqual(checkBody("https://shop.example.com/", "fr", true, { name: "Sac", brand: "" }),
    { url: "https://shop.example.com/", lang: "fr", refresh: true, product: { name: "Sac", brand: "" } });
});
