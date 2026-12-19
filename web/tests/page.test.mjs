import test from "node:test";
import assert from "node:assert/strict";
import { addressIn, failureNote, installWay, tokenFromHash, tokenIn } from "../app/page.js";
import { originOf } from "../app/lib.js";

const token = "vg_0a1b2c3d_" + "A".repeat(43);

test("a personal link gives its token and nothing else does", () => {
  assert.equal(tokenFromHash("#token=" + token), token);
  for (const h of ["", "#", "#token=", "#token=vg_short", "#token=" + token + "&x=1", "#token=" + token + "<script>", "#other=" + token,
    "token=" + token, "#token=vx_0a1b2c3d_" + "A".repeat(43), undefined, null]) {
    assert.equal(tokenFromHash(h), "", String(h));
  }
});

test("the address is found in what a person pastes", () => {
  assert.equal(addressIn("https://shop.example/products/bag?x=1"), "https://shop.example/products/bag?x=1");
  assert.equal(addressIn("Regarde ça : https://shop.example/p/1. Pas cher !"), "https://shop.example/p/1");
  assert.equal(addressIn("(https://shop.example/a)"), "https://shop.example/a");
  assert.equal(addressIn("shop.example"), "https://shop.example/");
  assert.equal(addressIn("  WWW.Shop.Example/panier  "), "https://www.shop.example/");
  for (const s of ["", "bonjour", "une phrase sans adresse.", "javascript:alert(1)", "<img src=x>", undefined]) {
    assert.equal(addressIn(s), "", String(s));
  }
  // Only the site's address leaves the page, as with the extension.
  assert.equal(originOf(addressIn("vu sur https://shop.example/p/1?client=42")), "https://shop.example/");
  assert.equal(originOf(addressIn("http://localhost/admin")), null);
});

test("a failed request says what the browser said, and nothing else", () => {
  assert.equal(failureNote(new TypeError("Load failed"), false, true), " (TypeError: Load failed)");
  assert.equal(failureNote(new Error("x"), true, true), " (timeout)");
  assert.equal(failureNote(new TypeError("Failed to fetch"), false, false), " (offline)");
  assert.equal(failureNote(null, false, true), " (Error)");
  // No address, no markup, no long text.
  const note = failureNote(new TypeError("<b>bad</b> https://shop.example/x?token=1 " + "y".repeat(200)), false, true);
  assert.ok(!note.includes("shop.example") && note.length < 100, note);
});

test("a device is set up with the token or with the whole personal link", () => {
  const token = "vg_0a1b2c3d_" + "A".repeat(43);
  assert.equal(tokenIn(token), token);
  assert.equal(tokenIn("  " + token + "\n"), token);
  assert.equal(tokenIn("https://vigie.example/#token=" + token), token);
  assert.equal(tokenIn("Voici ton lien : https://vigie.example/#token=" + token + " garde-le"), token);
  assert.equal(tokenIn(token + "A"), "");
  assert.equal(tokenIn("vx_0a1b2c3d_" + "A".repeat(43)), "");
  assert.equal(tokenIn("hello"), "");
});

test("the install hint fits the device", () => {
  const iphone = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_6 like Mac OS X) AppleWebKit/605.1.15 Safari/604.1";
  const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Safari/605.1.15";
  assert.equal(installWay(true, true, iphone, 5), "installed");
  assert.equal(installWay(false, true, "Mozilla/5.0 (Linux; Android 14) Chrome/130", 5), "prompt");
  assert.equal(installWay(false, false, iphone, 5), "ios");
  assert.equal(installWay(false, false, mac, 5), "ios"); // an iPad
  assert.equal(installWay(false, false, mac, 0), "");
  assert.equal(installWay(false, false, "Mozilla/5.0 (Windows NT 10.0) Firefox/130", 0), "");
});
