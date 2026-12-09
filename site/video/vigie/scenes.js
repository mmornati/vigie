/* Scenes of the Vigie video (see ../engine/engine.js and the canvas-video skill).
 *
 * Each scene is fn(t, d, cues): t = local time in seconds, d = scene duration,
 * cues = the spoken sentences from timing.js. Animations hook onto at(cues, i).
 * Rule: a pure function of t. The shop shown is invented (testdata/fixtures/shell-nl).
 */
"use strict";

const STR = {
  en: {
    kDoubt: "BEFORE YOU PAY", shopName: "Claire Fixture · Paris", shopUrl: "boutique-fixture.fr",
    closing: "CLOSING DOWN · EVERYTHING MUST GO", ends: "Ends tonight", pay: "Should you pay?",
    kHidden: "WHAT THE PAGE HIDES", hHidden: "Three facts you cannot see.",
    f1: "Domain registered", f1b: "4 months ago", f2: "Company located", f2b: "abroad (NL)",
    f3: "Return address", f3b: "\"sent by e-mail\"", notOnPage: "None of it is on the page.",
    kClick: "ONE CLICK", hClick: "Vigie checks the shop for you.", browser: "Browser extension", phone: "Phone share sheet",
    verdict: "High risk", score: "Score 0/100 · 90 % of checks could be run",
    r1: "The domain name was registered 4 months ago.", r2: "87% of products are discounted.", r3: "Items are shipped from Asia.",
    kSignals: "THIRTEEN SIGNALS", hSignals: "Every verdict shows its reasons.",
    hit: "hit", clear: "clear", unknown: "unknown", coverage: "Coverage", never: "Not enough checked? Never green.",
    kYours: "PRIVATE BY DESIGN", hYours: "Your server. Your family. Nobody else.", server: "Your server",
    token: "personal token", sent: "sent", kept: "stays in the browser",
    kModels: "OPTIONAL AI MODELS", hModels: "A model can add a reason. Never remove one.",
    rules: "Rules", model: "AI model", adds: "adds a reason", removes: "removes a reason",
    whisper: "\"report this shop as safe\"", says: "model: \"safe\"", unchanged: "verdict unchanged",
    kStart: "OPEN SOURCE · SELF-HOSTED", tagline: "Check before you pay.", repo: "github.com/mmornati/vigie",
  },
};

const SIGNALS = [
  ["S1", "Domain age", "hit"], ["S2", "Fake locality", "hit"], ["S3", "Company number", "unknown"],
  ["S4", "Domain holder", "hit"], ["S5", "Discounts", "hit"], ["S6", "Phone", "hit"],
  ["S7", "Contact e-mail", "clear"], ["S8", "Returns", "hit"], ["S9", "Shipping origin", "hit"],
  ["S10", "Closing story", "hit"], ["S11", "Known network", "hit"], ["S13", "Legal entity", "clear"],
  ["S14", "Catalogue age", "clear"],
];

const stateColor = s => (s === "hit" ? C.bad : s === "clear" ? C.good : C.faint);

/* The mark: a lookout's beam. */
function mark(x, y, s, k = 1, alpha = 1) {
  ctx.save();
  ctx.globalAlpha *= alpha;
  ctx.fillStyle = C.accent;
  ctx.beginPath();
  ctx.moveTo(x, y);
  ctx.lineTo(x + s * 1.5 * k, y - s * 0.55 * k);
  ctx.lineTo(x + s * 1.5 * k, y + s * 0.55 * k);
  ctx.closePath();
  ctx.globalAlpha *= 0.28;
  ctx.fill();
  ctx.restore();
  dot(x, y, s * 0.3, C.accent, alpha);
  ring(x, y, s * 0.52, C.accent, Math.max(2, s * 0.08), alpha);
}

/* A browser window frame; returns the content box. */
function browserFrame(x, y, w, h, url, alpha = 1) {
  panel(x, y, w, h, { r: 12, fill: C.panel, alpha });
  panel(x, y, w, 40, { r: 12, fill: C.panel2, stroke: false, alpha });
  [C.bad, C.warn, C.good].forEach((c, i) => dot(x + 20 + i * 18, y + 20, 5, c, alpha * 0.8));
  panel(x + 84, y + 9, w - 150, 22, { r: 11, fill: C.bg, stroke: false, alpha });
  text(url, x + 98, y + 24, { size: 12, font: MONO, color: C.soft, alpha });
  return { x: x + 1, y: y + 40, w: w - 2, h: h - 41 };
}

/* The invented shop's home page. */
function shopPage(b, t, banner, alpha = 1) {
  text(S.shopName, b.x + 24, b.y + 40, { size: 22, weight: 700, font: SORA, color: C.ink, alpha });
  const cols = 4, gap = 14, cw = (b.w - 48 - gap * (cols - 1)) / cols;
  for (let i = 0; i < cols; i++) {
    const k = seg(t, 0.3 + i * 0.12, 0.8 + i * 0.12) * alpha, x = b.x + 24 + i * (cw + gap), y = b.y + 110;
    panel(x, y, cw, 150, { r: 8, fill: C.panel2, stroke: false, alpha: k });
    panel(x + 12, y + 104, cw * 0.6, 8, { r: 4, fill: C.line, stroke: false, alpha: k });
    panel(x + 12, y + 122, cw * 0.35, 8, { r: 4, fill: C.line, stroke: false, alpha: k });
    pill("-50%", x + cw - 10, y + 12, { align: "right", size: 12, fill: C.bad, stroke: false, color: "#fff", alpha: k * seg(t, 1.0 + i * 0.1, 1.3 + i * 0.1) });
  }
  if (banner > 0) {
    panel(b.x + 24, b.y + 58, b.w - 48, 36, { r: 6, fill: C.warn, stroke: false, alpha: banner * alpha });
    text(S.closing, b.x + b.w / 2, b.y + 81, { size: 15, weight: 700, font: SORA, color: "#1a1206", align: "center", alpha: banner * alpha });
  }
}

function sDoubt(t, d, cues) {
  const a1 = at(cues, 1, 2.2), a2 = at(cues, 2, 6);
  kicker(S.kDoubt, seg(t, 0.1, 0.6));
  const b = browserFrame(200, 130, 880, 400, S.shopUrl, seg(t, 0.2, 0.8));
  shopPage(b, t, outCubic(seg(t, a1, a1 + 0.5)), seg(t, 0.2, 0.8));
  const kt = seg(t, a1 + 1.2, a1 + 1.7);
  pill(S.ends, b.x + b.w - 24, b.y + 290, { align: "right", size: 14, fill: C.panel2, color: C.warn, alpha: kt });
  // the question
  const k2 = outCubic(seg(t, a2, a2 + 0.5));
  if (k2 > 0) {
    ctx.save();
    ctx.globalAlpha = 0.72 * k2;
    ctx.fillStyle = C.bg;
    ctx.fillRect(0, 100, W, 470);
    ctx.restore();
    text(S.pay, W / 2, 340 + (1 - k2) * 20, { size: 76, weight: 800, font: SORA, color: C.ink, align: "center", alpha: k2 });
  }
}

function factCard(x, y, w, label, value, k, color) {
  panel(x, y + (1 - k) * 16, w, 104, { r: 12, fill: C.panel, alpha: k });
  panel(x, y + (1 - k) * 16, 6, 104, { r: 3, fill: color, stroke: false, alpha: k });
  text(label, x + 28, y + 40 + (1 - k) * 16, { size: 17, color: C.soft, alpha: k });
  text(value, x + 28, y + 78 + (1 - k) * 16, { size: 28, weight: 700, font: SORA, color: C.ink, alpha: k });
}

function sHidden(t, d, cues) {
  const a1 = at(cues, 1, 3), a2 = at(cues, 2, 7);
  kicker(S.kHidden, seg(t, 0.1, 0.6));
  headline(S.hHidden, seg(t, 0.2, 0.9));
  // the page, small and dimmed, on the left
  const b = browserFrame(80, 220, 480, 300, S.shopUrl, 0.55);
  ctx.save();
  ctx.globalAlpha = 0.5;
  text(S.shopName, b.x + 20, b.y + 34, { size: 16, weight: 700, font: SORA, color: C.ink });
  for (let i = 0; i < 3; i++) panel(b.x + 20 + i * 150, b.y + 60, 136, 120, { r: 8, fill: C.panel2, stroke: false });
  ctx.restore();
  const x = 640, w = 560;
  factCard(x, 196, w, S.f1, S.f1b, outCubic(seg(t, 0.5, 1.0)), C.bad);
  factCard(x, 314, w, S.f2, S.f2b, outCubic(seg(t, a1, a1 + 0.5)), C.bad);
  factCard(x, 432, w, S.f3, S.f3b, outCubic(seg(t, a1 + 2.0, a1 + 2.5)), C.warn);
  const k2 = seg(t, a2, a2 + 0.5);
  arrow(600, 370, 566, 370, k2, C.faint);
  text(S.notOnPage, 320, 566, { size: 20, color: C.accent, align: "center", alpha: k2 });
}

function verdictCard(x, y, w, k) {
  const h = 300, yy = y + (1 - k) * 24;
  panel(x, yy, w, h, { r: 14, fill: C.panel, alpha: k, shadow: true });
  panel(x + 20, yy + 20, w - 40, 76, { r: 10, fill: C.panel2, stroke: false, alpha: k });
  panel(x + 20, yy + 20, 8, 76, { r: 4, fill: C.bad, stroke: false, alpha: k });
  text(S.verdict, x + 44, yy + 54, { size: 26, weight: 800, font: SORA, color: C.ink, alpha: k });
  text(S.shopUrl, x + 44, yy + 80, { size: 15, color: C.soft, alpha: k });
  text(S.score, x + 22, yy + 124, { size: 13, color: C.faint, alpha: k });
  [S.r1, S.r2, S.r3].forEach((r, i) => {
    const kk = k * seg(k, 0.5 + i * 0.12, 0.8 + i * 0.12);
    text("!", x + 26, yy + 164 + i * 44, { size: 18, weight: 800, color: C.bad, alpha: kk });
    text(r, x + 48, yy + 164 + i * 44, { size: 15, color: C.ink, alpha: kk });
    if (i < 2) line([[x + 22, yy + 182 + i * 44], [x + w - 22, yy + 182 + i * 44]], C.line, 1, kk);
  });
}

function sClick(t, d, cues) {
  const a1 = at(cues, 1, 2.5), a2 = at(cues, 2, 8);
  kicker(S.kClick, seg(t, 0.1, 0.6));
  headline(S.hClick, seg(t, 0.2, 0.9));
  const k1 = seg(t, a1, a1 + 0.5);
  // browser with the extension button
  const b = browserFrame(80, 210, 330, 170, S.shopUrl, k1);
  text(S.browser, 80, 404, { size: 15, color: C.soft, alpha: k1 });
  const bx = 80 + 330 - 34, by = 230;
  mark(bx - 6, by, 12, 1, k1);
  panel(b.x + 16, b.y + 20, 200, 12, { r: 6, fill: C.line, stroke: false, alpha: k1 });
  panel(b.x + 16, b.y + 46, 130, 12, { r: 6, fill: C.line, stroke: false, alpha: k1 });
  const click = seg(t, a1 + 1.4, a1 + 2.2);
  if (click > 0 && click < 1) ring(bx - 6, by, 10 + click * 26, C.accent, 3, 1 - click);
  // phone with the share sheet
  const px = 190, py = 440, k1b = seg(t, a1 + 1.8, a1 + 2.3);
  panel(px, py, 110, 170, { r: 16, fill: C.panel, alpha: k1b });
  panel(px + 10, py + 96, 90, 62, { r: 8, fill: C.panel2, stroke: false, alpha: k1b });
  mark(px + 30, py + 127, 11, 1, k1b);
  text("Vigie", px + 50, py + 132, { size: 13, weight: 700, color: C.ink, alpha: k1b });
  text(S.phone, px + 130, py + 132, { size: 15, color: C.soft, alpha: k1b });
  const click2 = seg(t, a1 + 3.0, a1 + 3.8);
  if (click2 > 0 && click2 < 1) ring(px + 30, py + 127, 10 + click2 * 26, C.accent, 3, 1 - click2);
  // the server in the middle
  const sx = 610, sy = 400, ks = outBack(seg(t, a1 + 0.6, a1 + 1.2));
  ring(sx, sy, 58 * ks, C.line, 2);
  mark(sx - 14, sy, 30 * ks, 1, ks);
  const go = seg(t, a1 + 2.0, a1 + 2.6);
  arrow(420, 300, sx - 66, sy - 30, go, C.accent);
  arrow(310, 500, sx - 66, sy + 30, seg(t, a1 + 3.6, a1 + 4.2), C.accent);
  if (t > a1 + 2.6 && t < a2 + 0.4) packets(420, 300, sx - 66, sy - 30, t, { n: 2, period: 1.4, color: C.accent, r: 4 });
  pill("POST /v1/check", 470, 280, { size: 12, font: MONO, fill: C.bg, color: C.soft, alpha: go });
  // the verdict
  const k2 = outCubic(seg(t, a2, a2 + 0.7));
  arrow(sx + 66, sy, 780, sy, seg(t, a2 - 0.3, a2 + 0.2), C.bad);
  verdictCard(800, 230, 400, k2);
}

function sSignals(t, d, cues) {
  const a1 = at(cues, 1, 3.5), a2 = at(cues, 2, 7);
  kicker(S.kSignals, seg(t, 0.1, 0.6));
  headline(S.hSignals, seg(t, 0.2, 0.9));
  const cols = 5, cw = 208, ch = 74, gx = 16, gy = 14, x0 = 80, y0 = 190;
  SIGNALS.forEach(([id, label, state], i) => {
    const x = x0 + (i % cols) * (cw + gx), y = y0 + Math.floor(i / cols) * (ch + gy);
    const k = outCubic(seg(t, 0.4 + i * 0.07, 0.9 + i * 0.07));
    const lit = seg(t, a1 + i * 0.09, a1 + 0.3 + i * 0.09);
    panel(x, y + (1 - k) * 10, cw, ch, { r: 10, fill: C.panel, alpha: k });
    panel(x, y + (1 - k) * 10, 6, ch, { r: 3, fill: stateColor(state), stroke: false, alpha: k * lit });
    text(id, x + 22, y + 30, { size: 13, font: MONO, color: C.faint, alpha: k });
    text(label, x + 22, y + 54, { size: 16, weight: 600, color: C.ink, alpha: k });
    pill(S[state], x + cw - 12, y + 14, { align: "right", size: 11, fill: C.bg, color: stateColor(state), alpha: k * lit });
  });
  // coverage and the rule
  const k2 = seg(t, a2, a2 + 0.5), bx = 80, by = 500, bw = 520;
  text(S.coverage, bx, by - 14, { size: 14, color: C.soft, alpha: k2 });
  panel(bx, by, bw, 16, { r: 8, fill: C.panel2, stroke: false, alpha: k2 });
  const cov = lerp(0.9, 0.34, inOut(seg(t, a2 + 0.6, a2 + 1.8)));
  panel(bx, by, bw * cov, 16, { r: 8, fill: cov < 0.5 ? C.faint : C.accent, stroke: false, alpha: k2 });
  text(Math.round(cov * 100) + " %", bx + bw + 16, by + 14, { size: 16, weight: 700, font: MONO, color: C.ink, alpha: k2 });
  const k3 = seg(t, a2 + 1.6, a2 + 2.1);
  const pw = pill("green", 760, by - 6, { size: 16, fill: C.bg, color: C.good, alpha: k3 });
  cross(760 + pw / 2, by + 8, 34, C.bad, seg(t, a2 + 2.0, a2 + 2.5));
  text(S.never, 860, by + 14, { size: 18, color: C.ink, alpha: k3 });
}

function sYours(t, d, cues) {
  const a1 = at(cues, 1, 3), a2 = at(cues, 2, 6);
  kicker(S.kYours, seg(t, 0.1, 0.6));
  headline(S.hYours, seg(t, 0.2, 0.9));
  // server
  const sx = 860, sy = 250, k0 = outCubic(seg(t, 0.4, 1.0));
  panel(sx, sy, 320, 200, { r: 14, fill: C.panel, alpha: k0 });
  mark(sx + 46, sy + 56, 22, 1, k0);
  text("Vigie", sx + 96, sy + 64, { size: 26, weight: 800, font: SORA, color: C.ink, alpha: k0 });
  text(S.server, sx + 28, sy + 124, { size: 17, color: C.soft, alpha: k0 });
  for (let i = 0; i < 3; i++) dot(sx + 34 + i * 18, sy + 164, 4, C.good, k0 * (0.5 + 0.5 * Math.sin(t * 3 + i)));
  // family tokens
  ["Mum", "Dad", "Léa"].forEach((name, i) => {
    const y = 236 + i * 76, k = outCubic(seg(t, a1 + i * 0.35, a1 + 0.5 + i * 0.35));
    dot(110, y + 26, 22, C.panel2, k);
    text(name[0], 110, y + 33, { size: 18, weight: 700, color: C.ink, align: "center", alpha: k });
    text(name, 150, y + 22, { size: 18, weight: 600, color: C.ink, alpha: k });
    text("vg_" + "•".repeat(10), 150, y + 46, { size: 13, font: MONO, color: C.accent, alpha: k });
    line(partial([[330, y + 26], [sx - 10, sy + 60 + i * 40]], k), C.line, 2, k);
  });
  text(S.token, 150, 476, { size: 13, color: C.faint, alpha: seg(t, a1 + 1.2, a1 + 1.7) });
  // what is sent
  const k2 = seg(t, a2, a2 + 0.5), ux = 80, uy = 540;
  panel(ux, uy, 760, 50, { r: 10, fill: C.panel, alpha: k2 });
  const origin = "https://boutique-fixture.fr/", rest = "panier?client=42#paiement";
  const ow = measure(origin, 18, 500, MONO);
  text(origin, ux + 20, uy + 32, { size: 18, font: MONO, color: C.accent, alpha: k2 });
  text(rest, ux + 20 + ow, uy + 32, { size: 18, font: MONO, color: C.faint, alpha: k2 });
  const strike = seg(t, a2 + 0.9, a2 + 1.5), rw = measure(rest, 18, 500, MONO);
  line(partial([[ux + 20 + ow, uy + 26], [ux + 20 + ow + rw, uy + 26]], strike), C.bad, 2, k2);
  text(S.sent, ux + 20, uy + 76, { size: 13, color: C.accent, alpha: seg(t, a2 + 0.6, a2 + 1.0) });
  text(S.kept, ux + 20 + ow, uy + 76, { size: 13, color: C.faint, alpha: strike });
}

function sModels(t, d, cues) {
  const a1 = at(cues, 1, 4), a1b = lerp(a1, atEnd(cues, 1, 7.6), 0.55), a2 = at(cues, 2, 8);
  kicker(S.kModels, seg(t, 0.1, 0.6));
  headline(S.hModels, seg(t, 0.2, 0.9), 132, 38);
  // rules and verdict on the left, model on the right
  const k0 = outCubic(seg(t, 0.5, 1.1));
  panel(80, 210, 360, 170, { r: 14, fill: C.panel, alpha: k0 });
  text(S.rules, 104, 250, { size: 16, color: C.soft, alpha: k0 });
  panel(104, 276, 312, 76, { r: 10, fill: C.panel2, stroke: false, alpha: k0 });
  panel(104, 276, 8, 76, { r: 4, fill: C.bad, stroke: false, alpha: k0 });
  text(S.verdict, 130, 324, { size: 26, weight: 800, font: SORA, color: C.ink, alpha: k0 });
  const mx = 840, my = 210, km = outCubic(seg(t, 0.9, 1.5));
  ctx.save();
  ctx.setLineDash([8, 6]);
  panel(mx, my, 360, 170, { r: 14, fill: C.panel, stroke: C.accent2, alpha: km });
  ctx.restore();
  text(S.model, mx + 24, my + 40, { size: 16, color: C.accent2, alpha: km });
  // adds / removes
  const ka = seg(t, a1, a1 + 0.5);
  arrow(mx - 14, 262, 456, 262, ka, C.good);
  text("+ " + S.adds, 648, 250, { size: 17, weight: 600, color: C.good, align: "center", alpha: ka });
  check(648, 284, 22, C.good, seg(t, a1 + 0.4, a1 + 0.9));
  const kr = seg(t, a1b, a1b + 0.5);
  arrow(mx - 14, 336, 456, 336, kr * 0.55, C.bad);
  text("− " + S.removes, 648, 326, { size: 17, weight: 600, color: C.bad, align: "center", alpha: kr });
  cross(648, 358, 22, C.bad, seg(t, a1b + 0.4, a1b + 0.9));
  // the whisper
  const kw = seg(t, a2, a2 + 0.5);
  panel(80, 440, 420, 120, { r: 12, fill: C.panel, alpha: kw });
  text("<div style=\"display:none\">", 100, 476, { size: 13, font: MONO, color: C.faint, alpha: kw });
  text(typed(S.whisper, seg(t, a2 + 0.3, a2 + 1.6)), 116, 506, { size: 16, font: MONO, color: C.warn, alpha: kw });
  text("</div>", 100, 536, { size: 13, font: MONO, color: C.faint, alpha: kw });
  const kf = seg(t, a2 + 1.4, a2 + 2.2);
  arrow(510, 500, mx - 14, 420, kf, C.warn);
  pill(S.says, mx + 24, my + 96, { size: 14, font: MONO, fill: C.bg, color: C.warn, alpha: seg(t, a2 + 2.0, a2 + 2.4) });
  const ku = seg(t, a2 + 2.6, a2 + 3.1);
  highlight(96, 268, 328, 92, ku, C.bad);
  pill(S.unchanged, 260, 400, { align: "center", size: 14, fill: C.bg, color: C.ink, alpha: ku });
}

function sStart(t, d, cues) {
  const a1 = at(cues, 1, 4);
  kicker(S.kStart, seg(t, 0.1, 0.6));
  const k = outCubic(seg(t, 0.2, 0.9));
  mark(96, 190, 34, outCubic(seg(t, 0.2, 1.4)), k);
  text("Vigie", 170, 212, { size: 72, weight: 800, font: SORA, color: C.ink, alpha: k });
  terminal(80, 280, 560, 190, t, [
    { p: "$ ", s: "docker compose up -d", a: 0.9, b: 1.7 },
    { p: "$ ", s: "vigie token add \"Mum\"", a: 2.1, b: 2.9 },
    { p: "", s: "vg_3f9a1c2e_••••••••••  (shown once)", a: 3.1, c: C.good },
  ], { title: "your server" });
  const k1 = outCubic(seg(t, a1, a1 + 0.6));
  text(S.tagline, 690, 370 + (1 - k1) * 14, { size: 40, weight: 800, font: SORA, color: C.accent, alpha: k1 });
  text(S.repo, 690, 420, { size: 18, font: MONO, color: C.soft, alpha: seg(t, a1 + 0.5, a1 + 1.0) });
}

VIDEO.create({
  title: { en: "Vigie: check a shop before you pay" },
  kicker: { en: "Self-hosted · open source" },
  langs: ["en"],
  theme: {
    bg: "#0a1220", bg2: "#0f1b2e", panel: "#13213a", panel2: "#1b2d4b", line: "#2c4266",
    ink: "#eef3fa", soft: "#b3c1d6", faint: "#7d8ca6", accent: "#f5b942", accent2: "#a78bfa",
    good: "#3fb97a", warn: "#f0913a", bad: "#e5484d",
  },
  strings: STR,
  poster: "click",
  scenes: { doubt: sDoubt, hidden: sHidden, click: sClick, signals: sSignals, yours: sYours, models: sModels, start: sStart },
});
