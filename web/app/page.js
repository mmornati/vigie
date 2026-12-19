// Pure helpers of the web page, unit-tested with Node.
import { validToken } from "./lib.js";

/**
 * The token carried by a personal link, "#token=vg_…", or "" when the
 * fragment holds anything else.
 */
export function tokenFromHash(hash) {
  const m = /^#token=([A-Za-z0-9_-]{1,80})$/.exec(String(hash || ""));
  return m && validToken(m[1]) ? m[1] : "";
}

/**
 * The first web address in what a person pasted: a link alone, a link inside
 * a shared message, or a bare site name. Returns "" when there is none.
 */
export function addressIn(text) {
  const s = String(text || "").slice(0, 2000);
  const link = /https?:\/\/[^\s<>"']+/i.exec(s);
  if (link) return link[0].replace(/[).,;!?]+$/, "");
  const name = /(?:^|\s)((?:[a-z0-9-]+\.)+[a-z]{2,24})(?:[/?#][^\s]*)?(?=\s|$)/i.exec(s);
  return name ? "https://" + name[1].toLowerCase() + "/" : "";
}

// failureNote is the short technical note shown after "cannot reach the
// server": what the browser said, in its own words. Nothing in it comes from
// a site or from the server.
export function failureNote(error, timedOut, online) {
  if (timedOut) return " (timeout)";
  if (online === false) return " (offline)";
  const name = String(error?.name || "Error").replace(/[^A-Za-z]/g, "").slice(0, 24);
  const message = String(error?.message || "").replace(/[^ -~]/g, "").replace(/https?:\S+/g, "").trim().slice(0, 60);
  return " (" + name + (message ? ": " + message : "") + ")";
}
