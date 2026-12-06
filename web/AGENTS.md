## Meridian rules

- The web app is a single-page app: Vite builds it to `dist/`, which the Rust server serves (`MERIDIAN_WEB_DIR`); in development `pnpm dev` serves it and sends the API to the Rust server (`vite.config.ts`). Nothing of ours runs on a server but the Rust one.
- Routes live in `routes/` (TanStack Router file routes): each is thin, a title (`staticData.title`) and the view it renders, or a redirect. The code lives in `views/` (a page's view, forms and changes), `components/` and `lib/`.
- The browser reads all the data. A view reads the API with React Query (`lib/api/queries.ts`) and changes it with `useAction` (`lib/api/action.ts`).
- Move between pages with `Link` (`components/link.tsx`) and the hooks in `lib/navigation.ts`, which take an href: a path with its query.
- Layouts and the no-session redirect are not authentication boundaries; the Rust API is. The query client sends any `401` to sign in (`lib/api/query-client.ts`).
