import Link from "next/link"
import { Icon } from "@/components/icon"
import { Badge } from "@/components/page"

// An accessory or connector on one host: running, stopped, not started, or unknown.
export function ConnectorState({ state }: { state: string }) {
  switch (state) {
    case "running":
      return <Badge tone="ok">running</Badge>
    case "stopped":
      return <Badge tone="warn">stopped</Badge>
    case "missing":
      return <Badge tone="bad">not started</Badge>
    default:
      return (
        <Badge tooltip="No agent is reporting from this server">unknown</Badge>
      )
  }
}

// One step of a walk-through, ticked off when Meridian can see it done.
export function Step({
  number,
  title,
  done,
  children,
}: {
  number: number
  title: string
  done: boolean
  children: React.ReactNode
}) {
  return (
    <li className={`walk__step${done ? " walk__step--done" : ""}`}>
      <span className="walk__mark">
        {done ? <Icon name="copied" /> : number}
      </span>
      <div className="walk__body">
        <h3 className="walk__title">
          {title}
          {done && (
            <>
              {" "}
              <Badge tone="ok">Done</Badge>
            </>
          )}
        </h3>
        {children}
      </div>
    </li>
  )
}

export function AppLink({ id, name }: { id: number; name: string }) {
  return <Link href={`/apps/${id}`}>{name}</Link>
}
