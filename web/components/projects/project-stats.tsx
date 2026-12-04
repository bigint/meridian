import { errorTone, formatValue, type Range } from "@/components/charts/format";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import {
  averagePerMinute,
  avgNote,
  windowOf
} from "@/components/service/window";
import type { components } from "@/lib/api/schema";
import { pluralize } from "@/lib/text";
import { change, tileOf } from "./data";

type HistorySummary = components["schemas"]["HistorySummary"];

// A project's figures over the range: traffic, errors and latency, then
// CPU, memory and egress, each against the range before.
export const ProjectStats = ({
  data,
  range,
  servers
}: {
  data: HistorySummary;
  range: Range;
  // How many servers run one of its services.
  servers: number;
}) => {
  const requests = tileOf(data, "requests");
  const errors = tileOf(data, "error_rate");
  const p95 = tileOf(data, "p95");
  const cpu = tileOf(data, "cpu");
  const memory = tileOf(data, "memory");
  const egress = tileOf(data, "egress");
  const against = `vs. previous ${range}`;
  const window = windowOf(range, data);
  // CPU and memory are means over the range; the cards and charts below
  // read now.
  const avg = `avg over the ${window.label}`;
  return (
    <StatGrid label="Project summary">
      <StatTile
        label="Requests"
        value={formatValue(
          averagePerMinute(requests?.value, window),
          "per_min"
        )}
        delta={change(requests, "up")}
        spark={requests?.spark ?? []}
        note={avgNote(requests?.value, window)}
      />
      <StatTile
        label="Error rate"
        value={formatValue(errors?.value, "percent")}
        delta={change(errors, "down")}
        spark={errors?.spark ?? []}
        tone={errorTone(errors?.value)}
        note={`5xx, ${against}`}
      />
      <StatTile
        label="p95 latency"
        value={formatValue(p95?.value, "ms")}
        delta={change(p95, "down")}
        spark={p95?.spark ?? []}
        tone="2"
        note={against}
      />
      <StatTile
        label="CPU"
        value={formatValue(cpu?.value, "cores")}
        delta={change(cpu, "none")}
        spark={cpu?.spark ?? []}
        note={
          servers > 0
            ? `${avg}, across ${pluralize(servers, "server")}`
            : `${avg}, ${against}`
        }
      />
      <StatTile
        label="Memory"
        value={formatValue(memory?.value, "bytes")}
        delta={change(memory, "none")}
        spark={memory?.spark ?? []}
        tone="3"
        note={`${avg}, ${against}`}
      />
      <StatTile
        label="Egress"
        value={formatValue(egress?.value, "bytes")}
        delta={change(egress, "none")}
        spark={egress?.spark ?? []}
        tone="2"
        note={`sent to clients, ${against}`}
      />
    </StatGrid>
  );
};
