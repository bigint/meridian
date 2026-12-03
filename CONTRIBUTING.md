# Contributing

Thank you for helping. Meridian aims to be small, clear and boring in the best way. To set up a development copy, see [`contributing/development.md`](contributing/development.md).

## Ground rules

- **Read the [principles](README.md#principles).** A change that makes Meridian connect in to servers, build anywhere but the builder, or put a variable's value in a log, an event or a build won't be merged.
- **The API is the boundary.** The Go server owns the data and every rule; `server/api/openapi.yaml` is its contract. The Next.js app renders pages from the API and holds no state and no secrets.
- **Tailwind on its default tokens, and small components.** No component library, no arbitrary values, no pixels, no inline `style` (the CSP blocks it). Styles are utilities in the markup, shared looks are components in `web/components/ui/`, and `web/app/styles/app.css` holds the theme and the few exceptions; a test checks the class rules. See [`contributing/design.md`](contributing/design.md).
- **Icons come from Lucide,** through `lucide-react` (see `contributing/design.md`); don't draw new ones.
- **Prefer deleting code to adding it.** The only planned abstraction is the Git host adapter (`server/internal/githost`).
- **Every change keeps `bin/ci` green.** A change in behaviour comes with a test: a Go test for the server, a unit test for the web app, and a browser test only for what only a browser shows.
- **Examples use `example.com` and documentation IP ranges.** Never commit real hostnames, IPs, tokens or anyone's infrastructure.
- **When a choice is ambiguous,** pick the simplest option that keeps the database as the record, and add one short entry to [`contributing/decisions.md`](contributing/decisions.md).

## Setup

You need Go (see `server/go.mod`) and Node 24 with corepack.

```bash
bin/setup
bin/dev   # the app on :3000
bin/ci
```

## Commits

Use small conventional commits (`feat(board): …`, `fix(agent): …`, `docs: …`), and add a line to `CHANGELOG.md` for anything a user would notice.
