// Query parameters on the current hash route, e.g. #/files?path=/etc → {path: "/etc"}.
// Used for deep links from Webux Vanguard.
export function routeParam(name: string): string | null {
  const h = window.location.hash;
  const i = h.indexOf('?');
  if (i < 0) return null;
  return new URLSearchParams(h.slice(i + 1)).get(name);
}
