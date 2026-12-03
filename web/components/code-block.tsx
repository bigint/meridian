"use client";

import { useState } from "react";
import { cx } from "@/lib/cx";
import { Icon } from "./icon";

// Code to copy, with its label and a Copy button.
export const CodeBlock = ({ code, label }: { code: string; label: string }) => {
  const [copied, setCopied] = useState(false);
  return (
    <div className="overflow-hidden rounded-lg border border-line">
      <div className="flex items-center justify-between border-b border-line bg-surface px-3 py-1.5 font-mono text-xs text-ink-muted">
        <span>{label}</span>
        <button
          type="button"
          className={cx(
            "inline-flex cursor-pointer items-center gap-1 rounded-sm border-0 bg-transparent px-1 py-0.5 font-sans text-xs font-medium hover:bg-raised icons:size-3.5",
            copied ? "text-ok" : "text-ink-muted hover:text-ink"
          )}
          onClick={async () => {
            await navigator.clipboard.writeText(code);
            setCopied(true);
            setTimeout(() => setCopied(false), 2000);
          }}
        >
          <Icon name={copied ? "copied" : "copy"} />
          <span>{copied ? "Copied" : "Copy"}</span>
        </button>
      </div>
      <pre className="overflow-x-auto bg-canvas p-3 leading-relaxed">
        <code>{code}</code>
      </pre>
    </div>
  );
};
