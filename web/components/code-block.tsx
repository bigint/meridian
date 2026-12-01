"use client"

import { useState } from "react"
import { Icon } from "./icon"

// Code to copy, with its label and a Copy button.
export function CodeBlock({ code, label }: { code: string; label: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="code-block" data-copied={copied ? "" : undefined}>
      <div className="code-block__bar">
        <span>{label}</span>
        <button
          type="button"
          className="code-block__copy"
          onClick={async () => {
            await navigator.clipboard.writeText(code)
            setCopied(true)
            setTimeout(() => setCopied(false), 2000)
          }}
        >
          <Icon name={copied ? "copied" : "copy"} />
          <span>{copied ? "Copied" : "Copy"}</span>
        </button>
      </div>
      <pre>
        <code>{code}</code>
      </pre>
    </div>
  )
}
