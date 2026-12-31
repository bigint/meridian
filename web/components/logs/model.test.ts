import { describe, expect, test } from "vitest";
import type { LogSource } from "@/lib/api/types";
import { rowsOf } from "./model";

const source = {
  id: "s1",
  container_id: "0123456789abcdef",
  server: "node-1",
  name: "api",
  label: "api",
  tone: 0
} as LogSource;

const at = (second: number) => `2026-12-31T10:00:${second}.000000000Z`;
const ms = (second: number) => Date.parse(at(second));
const make = () => rowsOf([source], {});
const said = (row: { segments: readonly { text: string }[] }) =>
  row.segments.map((s) => s.text).join("");

test("a live line and its stored copy share an id", () => {
  const { live, stored } = make();
  const [line] = live({
    source: "s1",
    lines: [{ t: "2026-12-31T10:00:27.28Z", s: "out", m: "ready" }]
  });
  const copy = stored({
    ts: "2026-12-31T10:00:27.280000000Z",
    server: "node-1",
    replica: "0123456789ab",
    stream: "stdout",
    level: "info",
    message: "ready"
  });
  expect(copy?.id).toBe(line?.id);
});

describe("withGaps", () => {
  const lines = (...seconds: number[]) =>
    make().live({
      source: "s1",
      lines: seconds.map((s) => ({ t: at(s), s: "out", m: `at ${s}` }))
    });

  test("divides the lines where some may be missing", () => {
    const gap = { source: "s1", from: ms(12), to: ms(40) };
    const rows = make().withGaps(lines(11, 12, 40, 41), [gap]);
    expect(rows.map(said)).toEqual([
      "at 11",
      "at 12",
      "The connection dropped: lines from 10:00:12 to 10:00:40 UTC may be missing",
      "at 40",
      "at 41"
    ]);
  });

  test("leaves out a gap whose lines were let go, or of a container not shown", () => {
    const rows = lines(40, 41);
    const gaps = [
      { source: "s1", from: ms(12), to: ms(40) },
      { source: "gone", from: ms(40), to: ms(41) }
    ];
    expect(make().withGaps(rows, gaps)).toEqual(rows);
  });
});
