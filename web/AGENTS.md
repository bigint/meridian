<!-- BEGIN:nextjs-agent-rules -->

## This is NOT the Next.js you know

This version has breaking changes — APIs, conventions, and file structure may all differ from your training data. Read the relevant guide in `node_modules/next/dist/docs/` (resolved from this file's directory; in monorepos the `next` package may not be visible from the repo root) before writing any code. Heed deprecation notices.

This block is written and re-added by `next dev` — verify at `node_modules/next/dist/server/lib/generate-agent-files.js`. Removing it from a diff only re-creates the uncommitted change; committing it with your work keeps the tree clean.

<!-- END:nextjs-agent-rules -->

## Meridian rules

- The browser reads the data, not the Next.js server. A `page.tsx` exports its metadata and renders a client view; the view reads the API with React Query (`lib/api/queries.ts`) and changes it with `useAction` (`lib/api/action.ts`). The server renders only the document and the shell, from cookies. No server actions, and no API calls from server components.
- `proxy.ts` and layouts are not authentication boundaries; the Go API is. The query client sends any `401` to sign in (`lib/api/query-client.ts`).
- The internal token authorizes nothing. It only stands in for the `Host` and `Origin` checks.
- Never build an absolute URL from `request.url` (behind the Go proxy it is `127.0.0.1:3001`).
