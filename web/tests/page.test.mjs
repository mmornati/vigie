import test from "node:test";
import assert from "node:assert/strict";
import { addressIn, failureNote, tokenFromHash } from "../app/page.js";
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
