import { describe, expect, test } from "vitest";
import { MAX_ROWS, merge } from "./tail";

type Line = { id: string; at: number; stored?: boolean };

const line = (at: number, id = `l${at}`): Line => ({ id, at });
const join = (held: Line[], incoming: Line[]) =>
  merge(
    held,
    incoming,
    (l) => l.id,
    (l) => l.at
  );

describe("merge", () => {
  test("puts a late line in its place", () => {
    const { rows } = join([line(1), line(4)], [line(3), line(2)]);
    expect(rows.map((l) => l.at)).toEqual([1, 2, 3, 4]);
  });

  test("shows a live line and its stored copy once, the held one", () => {
    const held = [line(1)];
    const { rows } = join(held, [{ ...line(1), stored: true }, line(2)]);
    expect(rows).toEqual([line(1), line(2)]);
  });

  test("shows a line sent twice in one batch once", () => {
    expect(join([], [line(1), line(1)]).rows).toHaveLength(1);
  });

  test("gives back what it held when nothing is new", () => {
    const held = [line(1)];
    expect(join(held, [line(1)]).rows).toBe(held);
  });

  test("keeps lines of the same time in the order they came", () => {
    const { rows } = join([line(1, "a")], [line(1, "b"), line(1, "c")]);
    expect(rows.map((l) => l.id)).toEqual(["a", "b", "c"]);
  });

  test("lets the oldest go past what a page holds, and says so", () => {
    const held = Array.from({ length: MAX_ROWS }, (_, i) => line(i));
    const { rows, cut } = join(held, [line(MAX_ROWS)]);
    expect(rows).toHaveLength(MAX_ROWS);
    expect(rows[0]?.at).toBe(1);
    expect(cut).toBe(true);
  });
});
