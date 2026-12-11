import { useQuery } from "@tanstack/react-query";
import { useId, useRef, useState } from "react";
import { Flag } from "@/components/flag";
import { FieldErrors } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { Spinner } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { IconButton } from "@/components/ui/icon-button";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { RegionInfo, Want } from "@/lib/api/types";
import { usePopover } from "@/lib/use-popover";
import { setServiceRegions } from "../../../changes";

const GUTTER = 8;
const GAP = 6;

const item =
  "flex w-full cursor-pointer items-center gap-2 rounded-md border-0 bg-transparent px-2 py-1.5 text-start text-sm text-ink hover:bg-raised";

// Opens a list of the regions not yet picked; choosing one adds it.
const AddRegion = ({
  regions,
  onAdd
}: {
  regions: RegionInfo[];
  onAdd: (code: string) => void;
}) => {
  const id = useId();
  const opener = useRef<HTMLButtonElement>(null);
  const menu = usePopover<HTMLDivElement>("menu", opener);

  // Under the button, its left edge on the button's, kept on screen.
  const place = () => {
    const el = menu.ref.current;
    const at = opener.current?.getBoundingClientRect();
    if (!el || !at) return;
    const width = el.offsetWidth || 288;
    const left = Math.min(
      Math.max(at.left, GUTTER),
      window.innerWidth - GUTTER - width
    );
    el.style.setProperty("left", `${Math.round(left)}px`);
    el.style.setProperty("top", `${Math.round(at.bottom + GAP)}px`);
  };

  return (
    <>
      <Button
        ref={opener}
        type="button"
        size="small"
        className="self-start"
        disabled={regions.length === 0}
        aria-expanded={menu.open}
        aria-controls={id}
        onClick={() => {
          place();
          menu.toggle();
        }}
      >
        <Icon name="plus" /> Add region
      </Button>
      <div
        ref={menu.ref}
        id={id}
        popover="manual"
        className="fixed m-0 max-h-80 w-72 origin-top-left overflow-y-auto rounded-lg border border-line bg-canvas p-1 shadow-lg"
      >
        {regions.map((r) => (
          <button
            key={r.code}
            type="button"
            className={item}
            onClick={() => {
              menu.close();
              onAdd(r.code);
            }}
          >
            <Flag code={r.country} />
            <span className="min-w-0 flex-1 truncate">
              {r.name} <span className="text-ink-muted">({r.city})</span>
            </span>
            <span className="text-xs text-ink-muted">
              {r.live_servers} {r.live_servers === 1 ? "server" : "servers"}
            </span>
          </button>
        ))}
      </div>
    </>
  );
};

// The regions the service runs in, each with its copy count.
const RegionRows = ({ all, shown }: { all: RegionInfo[]; shown: Want[] }) => {
  const [picked, setPicked] = useState(() => shown.map((w) => w.region));
  const count = (code: string) =>
    shown.find((w) => w.region === code)?.count ?? 1;
  const rows = picked.flatMap((code) => {
    const r = all.find((x) => x.code === code);
    return r ? [r] : [];
  });
  // Only regions with a live server can take a new copy; one it runs in can come back.
  const more = all.filter(
    (r) =>
      (r.live_servers > 0 || shown.some((w) => w.region === r.code)) &&
      !picked.includes(r.code)
  );
  return (
    <div className="flex flex-col gap-2">
      {rows.length === 0 && (
        <p className="text-sm text-ink-muted">
          {all.some((r) => r.live_servers > 0)
            ? "Not in any region. Add one to run it."
            : "No servers yet."}
        </p>
      )}
      {rows.map((r) => (
        <div key={r.code} className="flex items-center gap-2 text-sm">
          <label
            htmlFor={`count-${r.code}`}
            className="inline-flex min-w-0 flex-1 items-center gap-2"
          >
            <Flag code={r.country} />
            <span className="font-mono">{r.code}</span>
            <span className="truncate text-ink-muted">{r.city}</span>
          </label>
          <input
            type="number"
            id={`count-${r.code}`}
            name={r.code}
            className="w-20 font-mono"
            min={1}
            max={Math.max(r.live_servers, count(r.code))}
            defaultValue={count(r.code)}
          />
          <IconButton
            icon="close"
            label={`Remove ${r.code}`}
            onClick={() => setPicked((p) => p.filter((c) => c !== r.code))}
          />
        </div>
      ))}
      <AddRegion
        regions={more}
        onAdd={(code) => setPicked((p) => [...p, code])}
      />
    </div>
  );
};

export const RegionsCard = ({
  id,
  regions,
  draftRegions,
  short,
  hasVolume
}: {
  id: string;
  regions: Want[];
  draftRegions: Want[] | null;
  short: string[];
  hasVolume: boolean;
}) => {
  const all = useQuery(queries.regions());
  const save = useAction({
    run: (form: FormData) => setServiceRegions(id, form),
    done: () => ({ notice: "Staged. Deploy the changes to apply them." })
  });
  const { error, errors } = problemsOf(save.error);
  const shown = draftRegions ?? regions;
  return (
    <Card
      as="section"
      id="regions"
      aria-labelledby="h-regions"
      className="min-w-0"
    >
      <CardHeader id="h-regions" title="Regions">
        {draftRegions && <Badge tone="info">Regions staged</Badge>}
      </CardHeader>
      {/* Keyed so the regions and counts start over when what is stored changes. */}
      <form
        key={shown.map((w) => `${w.region}:${w.count}`).join()}
        onSubmit={onSubmit((fields) => save.mutate(fields))}
      >
        <CardBody>
          {error && (
            <Alert tone="bad">
              <p>{error}</p>
            </Alert>
          )}
          {short.map((line) => (
            <Alert key={line} tone="warn">
              <p>{line}</p>
            </Alert>
          ))}
          {all.data ? <RegionRows all={all.data} shown={shown} /> : <Spinner />}
          <FieldErrors errors={errors} name="regions" />
        </CardBody>
        <CardFooter
          action={
            <Button
              type="submit"
              variant="primary"
              size="small"
              disabled={save.isPending}
            >
              Save
            </Button>
          }
        >
          <span>
            {hasVolume
              ? "With a volume it runs one copy in one region."
              : "Meridian picks the servers in each region; the old copies serve until the new ones are healthy."}
          </span>
        </CardFooter>
      </form>
    </Card>
  );
};
