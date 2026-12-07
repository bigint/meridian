import { Alert } from "@/components/ui/alert";
import { pluralize, toSentence } from "@/lib/text";

export const ErrorSummary = ({
  errors,
  labels
}: {
  errors?: Record<string, string[]>;
  labels: Record<string, string>;
}) => {
  const messages = Object.entries(errors ?? {}).flatMap(([name, list]) =>
    list.map((message) =>
      name === "base" ? message : `${labels[name] ?? name} ${message}`
    )
  );
  if (messages.length === 0) return null;
  return (
    <Alert
      tone="bad"
      title={`Please fix ${pluralize(messages.length, "problem")}`}
    >
      <ul>
        {messages.map((message) => (
          <li key={message}>{message}</li>
        ))}
      </ul>
    </Alert>
  );
};

export const FieldErrors = ({
  errors,
  name,
  id
}: {
  errors?: Record<string, string[]>;
  name: string;
  id?: string;
}) => {
  const messages = errors?.[name];
  if (!messages?.length) return null;
  return (
    <p
      id={id}
      role="alert"
      className="text-xs text-bad"
      data-testid="field-error"
    >
      {toSentence(messages)}
    </p>
  );
};
