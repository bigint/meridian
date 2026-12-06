// readCookie is the value of the cookie name, or undefined when the browser
// has none by that name. Only the page's own cookies: the session cookie is
// HttpOnly, out of reach here.
export const readCookie = (name: string): string | undefined => {
  for (const pair of document.cookie.split("; ")) {
    const at = pair.indexOf("=");
    if (at > 0 && pair.slice(0, at) === name) {
      return decodeURIComponent(pair.slice(at + 1));
    }
  }
  return undefined;
};
