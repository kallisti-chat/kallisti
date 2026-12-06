import { channelLink, dmLink } from "./messageLink";
import type { View } from "./place";

// The address bar follows the shown view (web only): a text channel or its
// open thread (a chat), a direct chat with a registered user, else "/" (the
// voice view has none: /voice/<id> asks to join).
export const viewPath = (view: View, thread: number | null): string =>
  view.kind === "text" ? channelLink("", thread ?? view.id) : view.kind === "dm" && view.userId != null ? dmLink("", view.userId) : "/";

// An added server's view on the home site: /s/<host><path> (host: null
// for the home server).
export const addressPath = (host: string | null, path: string) => (host === null ? path : `/s/${host}${path === "/" ? "" : path}`);

// The server an address of the home site shows (host: null for home) and
// the path for that server's client; null: not this site.
export const readAddress = (url: string, home: string): { host: string | null; path: string } | null => {
  let u: URL;
  try {
    u = new URL(url, home);
    if (u.origin !== new URL(home).origin) return null;
  } catch {
    return null;
  }
  const rest = u.search + u.hash;
  const s = /^\/s\/([^/]*)(\/.*)?$/.exec(u.pathname);
  if (!s) return { host: null, path: u.pathname + rest };
  const host = (s[1] ?? "").toLowerCase();
  try {
    if (!host || new URL(`https://${host}`).host !== host) return null;
  } catch {
    return null;
  }
  return { host, path: (s[2] ?? "/") + rest };
};

// How to write the address: null (it is there already), replace (the
// start, or an automatic change) or push (the user moved, after the start).
export const nextWrite = (path: string, current: string, started: boolean, moved: boolean): "push" | "replace" | null =>
  path === current ? null : started && moved ? "push" : "replace";
