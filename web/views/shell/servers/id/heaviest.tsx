import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { formatValue, type Range } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Badge, Section, SectionHeader, SectionTitle } from "@/components/page";
import { WindowNote, windowOf } from "@/components/service/window";
import { ButtonLink } from "@/components/ui/button";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { Truncate } from "@/components/ui/text";
import { queries } from "@/lib/api/queries";
import type { HeaviestBy } from "@/lib/api/types";
import { formatNumber, sentenceCase } from "@/lib/text";

const BY: [HeaviestBy, string][] = [
  ["cpu", "CPU"],
  ["memory", "Memory"]
];

export const HeaviestContainers = ({
  id,
  running,
  range
}: {
  id: string;
  running: number;
  range: Range;
}) => {
  const [by, setBy] = useState<HeaviestBy>("cpu");
  const read = useQuery(queries.serverHeaviest(id, { range, by }));
  const window = windowOf(range, read.data);
  return (
    <Section aria-labelledby="section-heaviest">
      <SectionHeader>
        <SectionTitle id="section-heaviest">Heaviest containers</SectionTitle>
        <span className="inline-flex items-center gap-3">
          <span className="text-xs text-ink-muted">
            {formatNumber(running)} running · averaged over {window.label}
          </span>
          <Segmented role="group" aria-label="Heaviest by">
            {BY.map(([value, label]) => (
              <button
                key={value}
                type="button"
                aria-pressed={value === by}
                onClick={() => setBy(value)}
                className={segmentClass()}
              >
                {label}
              </button>
            ))}
          </Segmented>
        </span>
      </SectionHeader>
      <WindowNote window={window} />
      <HistoryState query={read}>
        {(data) => (
          <TableWrap>
            <Table>
              <thead>
                <tr>
                  <th scope="col">Container</th>
                  <th scope="col">State</th>
                  <th scope="col" className="text-end">
                    CPU
                  </th>
                  <th scope="col" className="text-end">
                    Memory
                  </th>
                  <th scope="col">
                    <span className="sr-only">Logs</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {data.rows.map((p) => (
                  <tr key={p.id}>
                    <td>
                      <div>
                        {p.service_id != null ? (
                          <Link href={`/services/${p.service_id}`}>
                            {p.service}
                          </Link>
                        ) : (
                          p.service
                        )}
                        {p.kind !== "app" && (
                          <>
                            {" "}
                            <Badge>{p.kind}</Badge>
                          </>
                        )}
                      </div>
                      <div className="text-xs text-ink-faint">
                        <Truncate text={p.name} mono className="max-w-56" />
                      </div>
                    </td>
                    <td className="whitespace-nowrap">
                      {p.state && sentenceCase(p.state)}{" "}
                      {p.health === "unhealthy" && (
                        <Badge tone="bad">Unhealthy</Badge>
                      )}
                    </td>
                    <td className="text-end font-mono text-xs whitespace-nowrap">
                      {formatValue(p.cpu_cores, "cores")}
                    </td>
                    <td className="text-end font-mono text-xs whitespace-nowrap">
                      {formatValue(p.mem_used, "bytes")}
                    </td>
                    <td>
                      <ButtonLink
                        href={`/placements/${p.id}/logs`}
                        variant="plain"
                        size="icon"
                        aria-label={`Logs of ${p.name}`}
                        data-tooltip="Logs"
                      >
                        <Icon name="logs" />
                      </ButtonLink>
                    </td>
                  </tr>
                ))}
                {data.rows.length === 0 && (
                  <EmptyRow columns={5}>
                    No container use measured in this range.
                  </EmptyRow>
                )}
              </tbody>
            </Table>
          </TableWrap>
        )}
      </HistoryState>
    </Section>
  );
};
