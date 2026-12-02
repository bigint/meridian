import { Icon, type IconName } from "@/components/icon"
import { longTime, timeAgoInWords } from "@/lib/time"
import { parameterize } from "@/lib/text"
import { badgeClass } from "@/components/ui/badge"
import type { Tone } from "@/components/ui/tone"
import { cx } from "@/lib/cx"

const alertTone = {
  info: "border-accent/30 bg-accent-soft",
  warn: "border-warn/30 bg-warn-soft",
  bad: "border-bad/30 bg-bad-soft",
}
const alertIcon = {
  info: "text-accent-strong",
  warn: "text-warn",
  bad: "text-bad",
}

// A page's title, a line of context, and its actions (the children).
export function PageHeader({
  title,
  meta,
  children,
}: {
  title: string
  meta?: React.ReactNode
  children?: React.ReactNode
}) {
  return (
    <header className="page-header">
      <div className="page-header__row">
        <h1 className="page-header__title">{title}</h1>
        {meta && <span className="page-header__meta">{meta}</span>}
        {children && <div className="page-header__actions">{children}</div>}
      </div>
    </header>
  )
}

// A titled block of a page, labelled for screen readers by its heading.
export function TitledSection({
  title,
  count,
  children,
}: {
  title: string
  count?: number
  children: React.ReactNode
}) {
  const id = `section-${parameterize(title)}`
  return (
    <section className="section" aria-labelledby={id}>
      <div className="section__header">
        <h2 id={id} className="section__title">
          {title}
          {count !== undefined && (
            <span className="section__count">{count}</span>
          )}
        </h2>
      </div>
      {children}
    </section>
  )
}

// A notice (no tone), a warning, or an error, with its icon.
export function AlertBox({
  tone,
  title,
  children,
}: {
  tone?: "warn" | "bad"
  title?: string
  children: React.ReactNode
}) {
  return (
    <div
      className={cx(
        "flex gap-2.5 rounded-md border px-3 py-2.5 text-sm",
        alertTone[tone ?? "info"],
      )}
      role={tone === "bad" ? "alert" : "status"}
    >
      <Icon
        name={tone ?? "info"}
        className={cx("mt-0.5 size-4", alertIcon[tone ?? "info"])}
      />
      <div className="flex min-w-0 flex-col gap-1">
        {title && (
          <p className="font-medium" data-testid="alert-title">
            {title}
          </p>
        )}
        {children}
      </div>
    </div>
  )
}

export function Badge({
  tone,
  mono,
  tooltip,
  children,
}: {
  tone?: Tone
  mono?: boolean
  tooltip?: string
  children: React.ReactNode
}) {
  return (
    <span
      className={badgeClass(tone, mono)}
      data-testid="badge"
      data-tooltip={tooltip}
    >
      {children}
    </span>
  )
}

// What a list shows when it has nothing to list.
export function EmptyState({
  title,
  icon,
  children,
}: {
  title: string
  icon?: IconName
  children?: React.ReactNode
}) {
  return (
    <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed border-line px-6 py-10 text-center text-ink-muted">
      {icon && <Icon name={icon} className="size-6 text-ink-faint" />}
      <p className="font-medium text-ink">{title}</p>
      {children && <div className="max-w-md">{children}</div>}
    </div>
  )
}

// How long ago a time was, measured from the server's clock, with the time in
// full as a tooltip. "never" when there is no time.
export function TimeAgo({ time }: { time: string | null | undefined }) {
  const date = time ? new Date(time) : null
  if (!date || Number.isNaN(date.getTime())) {
    return <span className="txt-faint">never</span>
  }
  return (
    <time
      dateTime={date.toISOString().replace(/\.\d{3}Z$/, "Z")}
      data-tooltip={longTime(date)}
    >
      {timeAgoInWords(date, new Date())} ago
    </time>
  )
}

// A commit's first seven characters.
export function ShortSha({ sha }: { sha: string }) {
  return <code>{sha.slice(0, 7)}</code>
}
