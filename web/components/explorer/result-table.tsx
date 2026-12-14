import { useMemo } from "react";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { SpacerRow, useVirtualRows } from "@/components/ui/virtual";
import type { OlderState } from "@/lib/logs/tail";
import type { Source } from "./filters";
import type { Row } from "./model";
import { ResultRow } from "./result-row";
import { TableHeader, TableTail, useOlderOnView } from "./result-table-parts";
import { useRowKeys } from "./use-row-keys";

// Identical rows share an id, so repeats get a count.
const keyed = (rows: Row[]): [string, Row][] => {
  const seen = new Map<string, number>();
  return rows.map((row) => {
    const id = String(row.id);
    const n = seen.get(id) ?? 0;
    seen.set(id, n + 1);
    return [`${id}:${n}`, row];
  });
};

const ROW = 33;
const HEADER = 34;

export const ResultTable = ({
  rows,
  source,
  search,
  picked,
  onPick,
  onOpen,
  scroller,
  onNewer,
  older,
  oldest,
  empty
}: {
  rows: Row[];
  source: Source;
  search: string;
  picked: string | null;
  onPick: (id: string | null) => void;
  onOpen: () => void;
  scroller: React.RefObject<HTMLElement | null>;
  onNewer: () => void;
  older: {
    more: boolean;
    state: OlderState;
    load: () => void;
  };
  oldest: string | null;
  empty: string;
}) => {
  const end = useOlderOnView(scroller, older);

  const ids = useMemo(() => rows.map((r) => String(r.id)), [rows]);
  const stop = picked !== null && ids.includes(picked) ? picked : ids[0];
  const entries = useMemo(() => keyed(rows), [rows]);
  const list = useVirtualRows({
    rows: entries,
    keyOf: ([key]) => key,
    scroller,
    estimate: ROW,
    newest: "start",
    header: HEADER
  });
  const { keyDown, toggle } = useRowKeys({
    ids,
    onPick,
    onOpen,
    scroller,
    list
  });

  return (
    <div className="relative min-w-0 flex-[2_1_560px]">
      <section
        ref={scroller}
        className="max-h-240 overflow-auto [overflow-anchor:none]"
        aria-label="Result rows"
      >
        <table className="w-full table-fixed border-collapse text-sm">
          <TableHeader source={source} />
          <tbody>
            <tr>
              <td
                colSpan={3}
                className="border-b border-line bg-surface px-4 py-2 text-center"
              >
                <Button
                  type="button"
                  variant="plain"
                  size="small"
                  onClick={onNewer}
                >
                  <Icon name="upload" size={14} />
                  Load newer
                </Button>
              </td>
            </tr>
            <SpacerRow ref={list.start} height={list.before} columns={3} />
            {list.items.map((item) => {
              const entry = entries[item.index];
              if (!entry) return null;
              const [key, row] = entry;
              const id = String(row.id);
              const first = key.endsWith(":0");
              return (
                <ResultRow
                  key={key}
                  index={item.index}
                  measure={list.measure}
                  row={row}
                  source={source}
                  search={search}
                  first={first}
                  on={first && id === picked}
                  tabbable={first && id === stop}
                  onKeyDown={keyDown}
                  onToggle={toggle}
                />
              );
            })}
            <SpacerRow height={list.after} columns={3} />
            <TableTail
              end={end}
              count={rows.length}
              empty={empty}
              oldest={oldest}
              older={older}
            />
          </tbody>
        </table>
      </section>
    </div>
  );
};
