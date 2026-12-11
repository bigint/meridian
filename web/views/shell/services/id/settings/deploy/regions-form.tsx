import { useQuery } from "@tanstack/react-query";
import { Flag } from "@/components/flag";
import { FieldErrors } from "@/components/form-errors";
import { Badge } from "@/components/page";
import { Spinner } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { Want } from "@/lib/api/types";
import { setServiceRegions } from "../../../changes";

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
  const count = (code: string) =>
    shown.find((w) => w.region === code)?.count ?? 0;
  // A region it already runs in stays listed, so saving never drops it.
  const rows = (all.data ?? []).filter(
    (r) => r.live_servers > 0 || count(r.code) > 0
  );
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
      {/* Keyed so the counts start over when what is stored changes. */}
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
          {all.data ? (
            <div className="flex flex-col gap-2">
              {rows.length === 0 && (
                <p className="text-sm text-ink-muted">No servers yet.</p>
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
                    min={0}
                    max={Math.max(r.live_servers, count(r.code))}
                    defaultValue={count(r.code)}
                  />
                </div>
              ))}
            </div>
          ) : (
            <Spinner />
          )}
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
