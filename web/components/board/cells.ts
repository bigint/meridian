import type { components } from "@/lib/api/schema";

type Board = components["schemas"]["Board"];
type BoardCell = components["schemas"]["BoardCell"];

// The board's cells by service and server, built once per board so finding
// one is a lookup, not a scan of every cell. A server sits in one group, so
// the pair names one cell.
export type Cells = (service: string, server: string) => BoardCell | undefined;

export const cellsOf = (board: Board): Cells => {
  const all = new Map<string, BoardCell>();
  for (const group of board.groups) {
    for (const cell of group.cells) {
      const key = `${cell.service_id}:${cell.server_id}`;
      if (!all.has(key)) all.set(key, cell);
    }
  }
  return (service, server) => all.get(`${service}:${server}`);
};

// A list as a map by id.
export const byId = <T extends { id: string }>(items: T[]): Map<string, T> => {
  return new Map(items.map((item) => [item.id, item]));
};
