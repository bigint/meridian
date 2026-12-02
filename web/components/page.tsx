import { Icon, type IconName } from "@/components/icon"
import { longTime, timeAgoInWords } from "@/lib/time"
import { parameterize } from "@/lib/text"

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
      className={tone ? `alert alert--${tone}` : "alert"}
      role={tone === "bad" ? "alert" : "status"}
    >
      <Icon name={tone ?? "info"} className="alert__icon" />
      <div className="alert__body">
        {title && (
          <p className="alert__title" data-testid="alert-title">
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
  tone?: "ok" | "warn" | "bad"
  mono?: boolean
  tooltip?: string
  children: React.ReactNode
}) {
  const classes = ["badge", tone && `badge--${tone}`, mono && "badge--mono"]
  return (
    <span
      className={classes.filter(Boolean).join(" ")}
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
    <div className="empty">
      {icon && <Icon name={icon} />}
      <p className="empty__title">{title}</p>
      {children && <div className="empty__body">{children}</div>}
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
