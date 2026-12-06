import { Icon, type IconName } from "@/components/icon";
import { Alert } from "@/components/ui/alert";
import { problemsOf } from "@/lib/api/action";
import { toSentence } from "@/lib/text";

// Password managers leave these fields alone.
export const noManager = {
  "data-1p-ignore": "",
  "data-lpignore": "true",
  "data-bwignore": ""
} as const;

// A card's title: the icon, the name, what it is for.
export const Title = ({
  icon,
  name,
  purpose
}: {
  icon: IconName;
  name: string;
  purpose: string;
}) => {
  return (
    <>
      <span
        className="inline-flex size-8 items-center justify-center rounded-lg bg-raised"
        aria-hidden="true"
      >
        <Icon name={icon} />
      </span>
      <span className="flex flex-col leading-tight">
        {name}
        <span className="text-xs font-normal text-ink-muted">{purpose}</span>
      </span>
    </>
  );
};

// What a form shows that none of its fields do.
export const FormProblems = ({
  title,
  error,
  fields
}: {
  title: string;
  error: unknown;
  fields: string[];
}) => {
  const state = problemsOf(error);
  const others = Object.entries(state.errors ?? {}).filter(
    ([name]) => !fields.includes(name)
  );
  if (!state.error && others.length === 0) return null;
  return (
    <Alert tone="bad" title={title}>
      {state.error && <p>{state.error}</p>}
      {others.map(([name, messages]) => (
        <p key={name}>
          {name === "base" ? "" : `${name} `}
          {toSentence(messages)}
        </p>
      ))}
    </Alert>
  );
};
