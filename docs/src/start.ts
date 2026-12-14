import { createMiddleware, createStart } from "@tanstack/react-start";

// Pages have no trailing slash. TanStack Router sends /docs/ to /docs with a
// 307; this answers first with a 308, so search engines treat the move as
// permanent and keep one URL per page.
const trailingSlash = createMiddleware({ type: "request" }).server(
  ({ request, next }) => {
    const url = new URL(request.url);
    if (url.pathname === "/" || !url.pathname.endsWith("/")) return next();
    // Leading slashes are collapsed too, so the Location stays on this site.
    const path = `/${url.pathname.replace(/^\/+|\/+$/g, "")}`;
    return new Response(null, {
      status: 308,
      headers: { Location: `${path}${url.search}` }
    });
  }
);

export const startInstance = createStart(() => ({
  requestMiddleware: [trailingSlash]
}));
