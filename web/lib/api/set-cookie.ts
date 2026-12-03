// The cookie the API signs a session in with.
export const sessionCookie = "meridian_session";

export type SetCookie = {
  name: string;
  value: string;
  secure: boolean;
  expires?: Date;
  maxAge?: number;
  // expired is true when the header tells the browser to drop the cookie.
  expired: boolean;
};

// parseSetCookie reads the parts of a Set-Cookie header the session relay
// keeps, or returns null when the header has no name=value pair.
export function parseSetCookie(header: string): SetCookie | null {
  const [pair = "", ...attributes] = header.split(";");
  const eq = pair.indexOf("=");
  const name = pair.slice(0, eq).trim();
  if (eq < 0 || name === "") return null;
  const cookie: SetCookie = {
    name,
    value: pair.slice(eq + 1).trim(),
    secure: false,
    expires: undefined,
    maxAge: undefined,
    expired: false
  };
  for (const attribute of attributes) {
    const [key = "", ...rest] = attribute.split("=");
    const value = rest.join("=").trim();
    switch (key.trim().toLowerCase()) {
      case "secure":
        cookie.secure = true;
        break;
      case "expires": {
        const date = new Date(value);
        if (!Number.isNaN(date.getTime())) cookie.expires = date;
        break;
      }
      case "max-age": {
        const seconds = Number.parseInt(value, 10);
        if (!Number.isNaN(seconds)) cookie.maxAge = seconds;
        break;
      }
    }
  }
  // Max-Age wins over Expires, as in browsers.
  cookie.expired =
    cookie.maxAge !== undefined
      ? cookie.maxAge <= 0
      : cookie.expires !== undefined && cookie.expires.getTime() <= Date.now();
  return cookie;
}

// sessionCookieFrom picks the session cookie out of a response's Set-Cookie
// headers, ignoring other cookies and headers it can't read. The last one
// wins, as in browsers.
export function sessionCookieFrom(headers: string[]): SetCookie | null {
  let found: SetCookie | null = null;
  for (const header of headers) {
    const cookie = parseSetCookie(header);
    if (cookie?.name === sessionCookie) found = cookie;
  }
  return found;
}
