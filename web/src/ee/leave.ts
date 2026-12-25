/** Opens a page of another server. A module of its own, because tests have no other servers. */
export const leave = (url: string) => window.location.assign(url);

/**
 * Opens an empty window for a page of another server. Browsers only allow that right after a
 * click, so it comes before the request for the address. Returns null when they do not.
 */
export function openWindow() {
  const opened = window.open("about:blank", "_blank");
  if (!opened) return null;
  opened.opener = null; // the other server gets no hold of this page
  return { goTo: (url: string) => opened.location.replace(url), close: () => opened.close() };
}
