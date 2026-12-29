/**
 * The address to open a live preview at. A local server's preview has two:
 * one on the computer itself (localhost) and one for phones over phone
 * access. `url` is as the server gave it; when it is one of `urls`, the one
 * on `hostname` (where the app was opened) takes its place, with the same path.
 */
export function previewHref(url: string, urls: string[] | null | undefined, hostname = location.hostname): string {
  if (!urls || urls.length < 2) return url;
  let u: URL;
  try {
    u = new URL(url);
  } catch {
    return url;
  }
  const all = urls.map((x) => new URL(x));
  const here = all.find((x) => x.hostname === hostname);
  if (!here || !all.some((x) => x.origin === u.origin)) return url;
  return here.origin + u.pathname + u.search + u.hash;
}
