# Tailwind replaces the hand-written CSS

Status: approved, 2026-12-02. Implemented by `contributing/plans/2026-12-02-tailwind.md`.

## Why

The maintainer wants the web app on Tailwind, the styling layer most Next.js teams use, for the same reason Meridian moved to Go and Next.js ([decision 55](../decisions.md#55-go-and-nextjs-replace-rails)): its value to them as a career. Tailwind only: no shadcn, no component library, no other new frontend tooling.

Tailwind was tried once, in the Rails app, and removed by [decision 28](../decisions.md#28-back-to-vanilla-plain-css-partials-and-helpers-no-build-step). Most of what went wrong then was Rails-shaped (a form builder injecting class strings, ViewComponent not seeing the form builder, link lambdas passed into components) and doesn't exist in React. One failure would recur here: about 200 arbitrary values and group variants, and `!important` overrides. This design is built to stop that.

## Goals

- Every style in `web/` is a Tailwind utility in the markup, except the base element styles and a few named exceptions (below).
- Tailwind's default scales, with no pixel values hard-coded anywhere: type, spacing, radii, shadows, fonts, line heights, letter spacing and breakpoints all come from Tailwind's defaults. The maintainer chose this over keeping today's exact sizes (2026-12-02). The app stays recognisably the same layout, palette and behaviour, but sizes snap to the nearest default step, so it reads a little larger and looser than today's 13px-based UI.
- It behaves the same as today, in both themes, at every breakpoint.
- One way to style things. When this lands, no hand-written component CSS is left to choose between.
- The theme stays exactly as it works now: `light-dark()` colours, `html[data-theme]` and the `theme` cookie, no flash.
- Existing suites stay green: `pnpm lint`, `typecheck`, `test`, `e2e`.

## Non-goals

- Redesign: new layouts, a new palette, or a scale of Meridian's own.
- shadcn, Radix, Headless UI, or any component or headless library.
- `clsx`, `tailwind-merge`, `cva` or other class helpers as dependencies.
- Changing pages, routes, data fetching, or the Go API.

## Anti-goals (a failure even if it works)

- Arbitrary values (`w-[37px]`, `text-[#333]`, `grid-cols-[...]`) and `!important` (`!p-2`) spreading through the TSX. This is what sank decision 22.
- `dark:` variants. Colours switch theme on their own, as now.
- A second class library rebuilt with `@apply` (`.btn { @apply … }`). Repeated UI becomes a React component instead.
- Raw palette utilities in the TSX (`bg-zinc-800`, `text-indigo-500`). Components use the semantic colour names, so themes keep working without `dark:`.
- Hard-coded lengths anywhere, including the base layer and the exceptions: no `px`, and no literal `rem` where a default token exists. CSS uses `--spacing(n)`, `var(--text-sm)`, `var(--radius-md)` and the like.
- Inline `style` attributes. The CSP (`style-src 'self'`) blocks them, as today.

## Approaches considered

- **A. Full swap, semantic tokens (picked).** The palette and scales become Tailwind theme tokens that keep their `light-dark()` values. All component CSS moves into utilities in the TSX. Repeated UI becomes small React components. A lint check bans arbitrary values and `!important`. It touches about 60 TSX files at once, but leaves one way to do each thing.
- **B. Tailwind beside the old CSS, migrating as files are touched.** A cheap start, but two systems for a long time. That contradicts decision 55's "one way to do each thing".
- **C. Utilities for layout and spacing, `@apply` for component classes.** A smaller diff, but Tailwind's docs advise against heavy `@apply`, and there would still be two places to look.

The maintainer picked A.

## Design

### Setup

- Tailwind 4 through `@tailwindcss/postcss`, set up as `node_modules/next/dist/docs/01-app/01-getting-started/11-css.md` describes: `postcss.config.mjs`, `tailwindcss` and `@tailwindcss/postcss` as dev dependencies.
- `prettier-plugin-tailwindcss` sorts classes, so `pnpm lint` (`prettier --check`) keeps them in one order.
- One entry stylesheet, `web/app/styles/app.css`: `@import "tailwindcss"`, then the theme, the base layer and the exceptions. The root layout imports only this file. Today's 13 imports go.
- Tailwind's own output is a static stylesheet served from `'self'`, so the CSP doesn't change.

### Theme tokens

Tailwind's defaults are kept, not cleared. The only additions to `@theme` are Meridian's **semantic colour names**, because they carry the light and dark pair and stop components needing `dark:`. Each one points at Tailwind's default palette instead of a hex value:

```css
@theme {
  --color-canvas: light-dark(var(--color-white), var(--color-zinc-950));
  --color-ink-muted: light-dark(var(--color-zinc-600), var(--color-zinc-400));
  --color-accent: light-dark(var(--color-indigo-700), var(--color-indigo-400));
  --color-accent-soft: light-dark(var(--color-indigo-50), color-mix(in oklab, var(--color-indigo-400) 14%, transparent));
  /* … one line per name in today's colors.css */
}
```

Almost every hex value today is a Tailwind 3 step of zinc, indigo, green, amber, red or violet, so it maps to the same step name. The two exceptions are dark-mode `surface` (`#111113`) and `raised` (`#1c1c1f`), which sit between zinc steps and snap to `zinc-900` and `zinc-800`. That makes dark panels a shade lighter, so it's checked in the screenshot pass. Tailwind 4 defines them in oklch, so colours shift imperceptibly. `--color-backdrop` becomes `color-mix(in oklab, var(--color-black) 40%, transparent)`.

Everything else uses Tailwind's default tokens directly, mapped to the nearest step:

| Today | Default | Notes |
|---|---|---|
| text 11, 12px | `text-xs` (12px) | |
| text 13, 14px | `text-sm` (14px) | body text goes from 13 to 14px |
| text 18px, 24px | `text-lg`, `text-2xl` | |
| text 10, 10.5px (counts, small caps labels) | `text-xs` | no `text-2xs` is added |
| radius 4, 6, 8px | `rounded-sm`, `rounded-md`, `rounded-lg` | same values |
| spacing `--space-xs` … `--space-xl` | `1` … `6` on the default spacing scale | same values |
| widths like 15rem, 4rem | `w-60`, `w-16` | spacing-scale steps |
| letter spacing 0.04em, -0.02em | `tracking-wider`, `tracking-tight` | |
| line heights 1.4, 1.6, 1rem, 1.75rem | `leading-snug`, `leading-relaxed`, `leading-4`, `leading-7` | |
| `--shadow-float` | `shadow-lg` | |
| `--font-sans`, `--font-mono` | the defaults `font-sans`, `font-mono` | close to today's system stacks |
| breakpoints 40rem, 64rem | `sm`, `lg` | same values |
| `#fff` on the sidebar count | `text-white` via a semantic name (`--color-on-accent`) | |

`html[data-theme="light"|"dark"] { color-scheme: … }` stays in the base layer. Nothing else knows about themes.

### Base layer

Tailwind's preflight replaces `reset`. Today's `base.css` (type, links, inputs, selects with `::picker`, tables, focus rings, `details`) stays as CSS in `@layer base` inside `app.css`, written with theme variables (`var(--color-line)`, `var(--text-sm)`, `--spacing(2)`), never literal lengths. Forms and tables still need no classes, as `contributing/design.md` says today.

### Components for repeated UI

Today's class families become React components in `web/components/ui/`, each a plain function that picks classes from a variant map:

- `Button` (and link-styled `ButtonLink`), from `.btn` and its variants
- `Badge`, `Chip`, `Cell`, from `badges.css` (`Avatar` already exists in `components/avatar.tsx`)
- `Alert`, `Card`, `EmptyState`, `Field` (label, input and `.field__error`), `Menu`, `CodeBlock` (already a component), `Pagination`, from `blocks.css` (only where a class is used in more than one place)

A one-off class used in a single component becomes utilities in that component, with no new component.

Conditional classes go through a five-line `cx(...parts)` helper in `web/lib/cx.ts` that joins truthy strings. There's no merging, so a component's variant classes and the caller's `className` must not fight. Callers pass layout classes (margin, width, grid placement) only.

### State and variants

State stays in the attributes the markup already carries (`aria-current`, `data-state`, `data-collapsed`, `[open]`). Styling reads them with Tailwind's attribute variants: `aria-[current=page]:bg-raised`, `data-[state=live]:text-ok`, `group-data-collapsed:hidden`. Where a pair repeats, it becomes a named variant with `@custom-variant` in `app.css` (for example `@custom-variant collapsed (&:where([data-collapsed] *))`).

### The arbitrary-value rule

`pnpm lint` fails on:

- any bracketed value in a utility (`w-[…]`, `text-[…]`, `grid-cols-[…]`, `[mask:…]`). Bracketed attribute variants (`data-[…]:`, `aria-[…]:`, `has-[…]:`, `group-data-[…]:`) stay allowed.
- the `!` important modifier.
- any colour utility outside the theme (already impossible once the defaults are cleared, but the check makes the error say so).

Also banned: arbitrary selector variants (`[&_svg]:size-4`) and arbitrary properties (`[--x:1]`). Allowed, because each names something defined once:

- variable references in parentheses, `w-(--share)`, for custom properties that JS sets at run time (live-stats' `--share`, the log viewer's and tooltips' `style.setProperty` calls);
- named variants from `@custom-variant` in `app.css`, such as `icons:size-4` for `& svg`, or `cells:px-3` for a table's `th` and `td`, which replace descendant styling;
- named utilities from `@utility` in `app.css`, each a single property or a small set of them that would otherwise be a bracketed value. They are not `@apply` component classes.

When a value has no default step, the design snaps it to the nearest one. A `@custom-variant` or `@utility` may name a combination of default tokens, but never a new length. If no default works, the style goes in an exception below, still written with default tokens. The builder picks the mechanism: an ESLint plugin rule, or a small custom rule or script. The plan uses a vitest test beside `test/no-inline-style.test.ts`, so `pnpm test` enforces it. *(Builder check: allowing parentheses, named variants and `@utility` is the designer's call, so descendant icon sizing and JS-set properties stay mechanical.)*

### Named exceptions that stay CSS

A few pieces use selectors or layout that utilities can't express without arbitrary values: the board's matrix (`board.css`), the world map (`map.css`), the log viewer's per-container colours and scroller (`logs.css`), and the live tiles' sparklines and keyframes (`live.css`, `@keyframes live-pulse`, `flow`). These stay as CSS in `@layer components` in `app.css`, or as one small file each imported by `app.css`, written with theme variables and trimmed to what utilities can't do. Each starts with a comment saying why it isn't utilities. `@starting-style`, `:popover-open`, `::backdrop` and `::-webkit-details-marker` rules go in the same place when they can't be written as variants.

The world map's SVG labels size their text in viewBox units (7 and 10), not CSS pixels. They scale with the map and stay as they are.

The list isn't closed. Anything that passes the same test (utilities can't express it without arbitrary values) may join it with its comment. Expected candidates are the shell's collapsible grid rail and drawer, including the `--tooltip`/`--tooltip-side` properties that `tooltips.tsx` reads, so its behaviour doesn't change, and the walkthrough's connector line. `.code-block`'s syntax-token rules match nothing the app emits and are deleted. *(Designer's call.)*

### Hooks that read class names

Code and tests that find elements by class need stable hooks that don't depend on styling:

- `components/sidebar.tsx` finds `.shell` with `closest(".shell")`. It becomes `closest("[data-shell]")`.
- `components/logs-viewer.tsx` finds `.logs__json`. It becomes a `data-` attribute.
- The e2e specs locate `.alert__title`, `.field__error`, `.shell`, `.badge` and `.connection`. Each becomes a role or text locator (`getByRole("alert")`, `getByRole("status")`) where the markup has one, or a `data-testid` where it doesn't. Test intent stays the same.

### Checking nothing changed

Before the swap, the builder takes full-page screenshots of every page at a phone and a desktop width, in light and dark. After it, they take them again and compare by eye, not pixel by pixel. There are two sources:

- the e2e server (`e2e/serve.sh`) for sign-in, forms, settings and empty states;
- `bin/lab`'s running fleet for the populated board, map, live tiles, meters and logs. Its numbers move between runs, which is why the comparison is by eye.

The screenshot script is a throwaway and isn't committed. No fixture dataset or faked streams are built. Sizes are expected to change by a step. What's checked is that nothing breaks: overflow, clipping, wrapping in the sidebar and board, contrast in both themes, and the phone drawer. Breakages are fixed. The size shift is described in the PR. *(Designer's call.)*

### Docs

- `contributing/decisions.md`: decision 60, "Tailwind replaces the hand-written CSS". It reverses the CSS half of 28, links 22, and gives the reason (career value, as in 55) and the guard against 22's failure (the lint rule, cleared defaults, components over `@apply`).
- `contributing/design.md`: the CSS section is rewritten for tokens, the base layer, `components/ui`, variants and exceptions. The `light-dark()` explanation stays.
- `CONTRIBUTING.md`: the "Plain CSS and small components" ground rule becomes "Tailwind with Meridian's tokens, and small components: no component library, no arbitrary values, no inline `style`."
- `CHANGELOG.md`: one line, saying text is a little larger (`docs/changelog.mdx` is generated from it).
- `docs/screenshots`: regenerated, because sizes change.

## Left to the builder

- The order of the migration inside the branch (for example tokens and base first, then `components/ui`, then pages, then exceptions, then deleting the old files), as long as the branch ends with the old stylesheets gone.
- Which ESLint plugin or script enforces the arbitrary-value rule.
- The exact `@custom-variant`s, and whether each exception lives inline in `app.css` or in its own file.
- Whether a class used twice is worth a component.
