import { Icon, type IconName } from "@/components/icon";

export const noManager = {
  "data-1p-ignore": "",
  "data-lpignore": "true",
  "data-bwignore": ""
} as const;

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
