import { AlertBox } from "@/components/page"
import { pluralize, toSentence } from "@/lib/text"

// ErrorSummary lists every field error above a form: "<label> <message>",
// one to a line. labels
// names each field the way a sentence starts. A message that is a sentence
// of its own, ending in a full stop, goes without the label.
export function ErrorSummary({
  errors,
  labels,
}: {
  errors?: Record<string, string[]>
  labels: Record<string, string>
}) {
  const messages = Object.entries(errors ?? {}).flatMap(([name, list]) =>
    list.map((message) =>
      name === "base" || message.endsWith(".")
        ? message
        : `${labels[name] ?? name} ${message}`,
    ),
  )
  if (messages.length === 0) return null
  return (
    <AlertBox
      tone="bad"
      title={`Please fix ${pluralize(messages.length, "problem")}`}
    >
      <ul>
        {messages.map((message) => (
          <li key={message}>{message}</li>
        ))}
      </ul>
    </AlertBox>
  )
}

// FieldErrors is a field's own messages under it, with no label.
export function FieldErrors({
  errors,
  name,
}: {
  errors?: Record<string, string[]>
  name: string
}) {
  const messages = errors?.[name]
  if (!messages?.length) return null
  return (
    <p className="text-xs text-bad" data-testid="field-error">
      {toSentence(messages)}
    </p>
  )
}
