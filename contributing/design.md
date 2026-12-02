# Design

Meridian's interface is called **Inspector**: a dense grid of what runs where, and a side panel for the thing you picked. It should read like a well-made instrument panel. It is neutral, precise about versions and hosts, and quiet everywhere else. It has one accent colour, no shadows, and no decoration that carries no information.

It is styled with Tailwind and built from small React components: pages are server components that render HTML from the API, and only the few pieces that move in the browser (the theme switch, search, live numbers and logs) are client components. The direction, the map and the sidebar were each picked from mockups drawn side by side first. [Decisions 25 to 29](decisions.md#25-the-inspector-layout-picked-from-three-mockups) record why.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../docs/screenshots/board-dark.png">
  <img alt="The board: Needs attention sentences above a grid of apps and servers, each cell showing the version that runs there" src="../docs/screenshots/board.png">
</picture>

## Principles

- **Sentences first, tables second.** Every page opens with what most people came for. The board starts with **Needs attention** in plain sentences ("web isn't running on web-2, but Git says it should"). The grid comes after.
- **Technical values are monospace.** Versions, SHAs, hostnames, labels and file paths use `font-mono`, so they line up and are easy to copy.
- **State is never colour alone.** Every drift state is a symbol and a word as well as a tint (`✓ In sync`, `≠ Drifted`, `✕ Missing`, `? Stray`, `… Stale`, `– Unknown`).
- **One primary action per view.** The primary `Button` variant is indigo. Everything else is a plain, danger or quiet button.
- **No shadows on the page.** Surfaces are separated by 1px lines and a slightly different background, never by elevation. Only what floats over the page (the account menu, search results, an open dropdown) gets one soft shadow, `shadow-lg`, so it reads as above the content.
- **Icons are Lucide's**, from `lucide-react`. `<Icon name="servers" />` (`web/components/icon.tsx`) maps a meaning to a Lucide icon in its `ICONS` table: add one there. The logo is Meridian's own.
- **No keyboard shortcuts for now.** Every place is one click from the sidebar, or a few letters in the search box.

## CSS

Tailwind 4 on its default tokens, set up through `@tailwindcss/postcss`. Pages and components carry their styles as utilities in the markup, and `web/app/styles/app.css` is the only stylesheet; the root layout imports it. A test (`web/test/tailwind-classes.test.ts`) keeps it that way: `app/styles/` holds only `app.css`, and every string literal in a `.tsx` file (in `className=`, `cx(` or a constant map) passes the class rules below, and `app.css` has no `@apply`, no `dark:` and no `px` or `rem`.

`app.css` holds, in order:

- **The layer order**, `theme, base, components, utilities`.
- **The theme**: the semantic colours below, over Tailwind's default palette. Spacing, type sizes, radii and shadows are Tailwind's defaults, so there are no pixels anywhere.
- **Custom variants** the components use: `icons:` (the svg inside a button), `collapsed:` (inside the collapsed shell), `live-paused:`, and the table and facts variants (`cells:`, `head-cells:`, `body-rows:`, `terms:`, `defs:` and a few more), set from `components/ui/table.tsx` and `facts.tsx` so a cell needs no class. `grid-cols-facts` is the one custom utility. The data-cell variant is `body-cells:`, so it is not mistaken for Tailwind's `data-*:` variants.
- **The base layer**: type, links, inputs, selects (with their own chevron and, where the browser allows, their own list), checkboxes, tables, focus and `details`. Inputs, selects and tables are styled by element, so forms need no classes.
- **Exceptions**, each a commented block that says what utilities can't express: the walkthrough's connector line, the shell's grid and phone drawer, the map's SVG paint, the live pulse and sparklines, and the log viewer's tones, ANSI colours and line grid. They are keyed on `data-` attributes and ids the markup carries anyway, such as `data-state`, `data-collapsed` and `data-tone`.

The rules for a class string, in TSX and in `components/ui/`: no bracketed values (`w-[2px]`), no arbitrary variants or properties (`[&_svg]:size-4`), no `!important`, no raw palette colours (`bg-zinc-800`; use the semantic names), no `dark:` variants and no `@apply`. Bracketed attribute variants (`data-[state=live]:`, `aria-[current=true]:`; the brackets hold an attribute test, never a media or container query or a selector with `&`, `.` or `_`) and variable references (`w-(--share)`) are allowed. An exception goes in `app.css`, not in a class.

The look of a repeated thing is a component, not a copied class string: `web/components/ui/` holds `Button`, `badgeClass`, `Card`, `Table`, `Facts`, `Field`, `Row`, `Segmented`, `Split`, `LivePill` and the tone maps they share. A component takes `className` only for layout, such as margin, and puts it last in `cx` (`web/lib/cx.ts`), which joins class names and drops the falsy ones. It does not merge conflicting utilities, so give each property one source.

Classes are sorted by `prettier-plugin-tailwindcss`, which `pnpm lint` checks.

> **Warning:** Never use an inline `style` attribute. The Content Security Policy blocks it.

## Colour and themes

`app.css` defines each colour once, for both themes, as a step of Tailwind's palette:

```css web/app/styles/app.css
--color-ink: light-dark(var(--color-zinc-900), var(--color-zinc-100));
```

`light-dark()` follows the page's `color-scheme`. That is the system's by default, or the person's choice from **Theme: System / Light / Dark** in the account menu. `web/components/theme-switch.tsx` sets `html[data-theme]` and a `theme` cookie, so the server renders the same theme on the next page with no flash. System clears both. Nothing else in the CSS knows about themes. Lightning CSS compiles `light-dark()` into variables set at the root, so the theme switches on `<html>` only.

| Token | Use |
| --- | --- |
| `canvas`, `surface`, `raised` | Page background, quiet panels and table heads, hover |
| `ink`, `ink-muted`, `ink-faint` | Text, secondary text, placeholders |
| `line`, `line-strong` | Borders and dividers |
| `accent`, `accent-strong`, `accent-soft`, `accent-ink`, `on-accent` | Indigo: primary buttons, focus, current navigation, links; `on-accent` is text on a solid accent that stays white in both themes |
| `backdrop` | The dim layer behind the phone drawer |
| `ok`, `warn`, `bad` and `info`, each with `-soft` and `-line`, and `mute` with `mute-soft` | Drift states, health, alerts and badges |

Each token is a theme colour, used as `bg-surface`, `text-ink-muted` and so on. Neutrals are zinc. Type is the system sans stack at Tailwind's `text-sm`, with `font-mono` for technical values. Corners are `rounded-md` and `rounded-lg`, with `rounded-sm` for small chips and segments and `rounded-full` for dots and pills.

## Layout

- **Sidebar** (`web/components/sidebar.tsx`): the main places, then Manage (Projects, Agents, Tunnels, Secrets), then Settings. One toggle collapses it to an icon rail and back. The choice is a cookie, so the server renders the right width on every page.
- **Top bar** (`web/components/topbar.tsx`): search that finds any app, server or project as you type (Enter opens the first match), and the account menu.
- **Phones:** the sidebar is a native `popover` drawer behind a **Menu** button, so it needs no JavaScript.
- **Main column and side panel** (`Split`): an app and a server put their content on the left and what you act on in a `Panel` on the right. An app's panel ships versions, and a server's holds its facts. The Board and the Map take the full width: an app's name on the board opens its page, and a place on the map opens its server, or the board for its region. On narrow screens the panel drops below.
- **Logs and traffic** fill the page below their header, so the scroller of lines gets every row the window has.
- **Error pages** are Next.js's own: `web/app/not-found.tsx`, `error.tsx` and `global-error.tsx`. While the web server is down, the Go server answers with a plain page of its own.

## Components

Small, repeated pieces are components in `web/components/page.tsx`: `PageHeader`, `TitledSection`, `AlertBox`, `Badge`, `EmptyState`, `TimeAgo`, `ShortSha`. The board's pieces are in `web/components/board.tsx`: `StateBadge`, `Chip`, `VersionCell`, `Matrix`, `Attention`, `Disclosure`, `Pagination`. `Badge`, `AlertBox` and `EmptyState` are not in `components/ui/`; only `badgeClass` is.

Links that change one query parameter (the board's chips and pages, Activity's pages) are built by `pathWith` (`web/lib/drift.ts`) from the page's own path and query, never from a URL the request carries, so a query string can't pick the link's host or route.

**The version cell** is the unit of the whole interface: one app on one server, showing the version actually running, tinted by its drift state. Green is what Git says. Amber with ≠ is another version. Red ✕ is missing. Dotted is stray. Dashed is a quiet agent or unknown. The state is also a word for screen readers and a different border.

**The map** marks each place with its worst state (purple while a deploy goes out) and the number of servers there. It names only Meridian, places that need you and the one you picked. The rest are named on hover and in the table.

## Accessibility

- Everything has visible focus: a 2px indigo outline.
- Every input has a label, visible or `.sr-only`. Icon-only buttons have an `aria-label`.
- Current navigation uses `aria-current`. Sections are labelled by their headings.
- Alerts use `role="alert"` for errors and `role="status"` for everything else.
- Animations respect `prefers-reduced-motion`.

## From basic to advanced

1. **Basic.** Open Meridian and read the sentences under Needs attention. Each links to the app or server it's about. If nothing needs attention, Meridian says so.
2. **Regular.** Move between places with the sidebar or the search box. Click an app in the grid to open its page, where you deploy it or roll it back. The state chips filter the grid.
3. **Advanced.** Open the filters (label, project, state, grouping), switch between apps × servers and servers × apps, and read the map for where things run and what is moving between them.
