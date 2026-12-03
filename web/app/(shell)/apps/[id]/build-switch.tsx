"use client"

import { Check } from "@/components/ui/field"

// One of an app's build switches: its own form, saved as soon as it changes,
// so it sends only its own value. Without JavaScript its Save button does it.
export function BuildSwitch({
  action,
  name,
  label,
  on,
  children,
}: {
  action: (form: FormData) => Promise<void>
  name: string
  label: string
  on: boolean
  children?: React.ReactNode
}) {
  return (
    <form action={action} className="flex items-center gap-2">
      <Check align="center">
        <input
          type="checkbox"
          role="switch"
          name={name}
          value="1"
          defaultChecked={on}
          onChange={(event) => event.currentTarget.form?.requestSubmit()}
        />
        <span>{label}</span>
      </Check>
      {children}
      <noscript>
        <button type="submit" className="text-xs text-accent">
          Save
        </button>
      </noscript>
    </form>
  )
}
