import { describe, expect, test } from "vitest";
import {
  bringIn,
  clashesIn,
  type Edit,
  problemsIn,
  type Row,
  reread,
  rowsOf,
  unsavedIn,
  type Vars,
  varsOf
} from "./env";

const row = (key: number, name: string, value: string): Row => ({
  key,
  name,
  value
});

const editOf = (base: Vars, rows = rowsOf(base)): Edit => ({
  rows,
  base,
  version: "v1",
  latest: null
});

describe("problemsIn", () => {
  test("marks a value with no name", () => {
    const rows = [row(0, "A", "1"), row(1, " ", "secret")];
    expect([...problemsIn(rows).keys()]).toEqual([1]);
  });

  test("marks every row that shares a name, spaces aside", () => {
    const rows = [row(0, "A", "1"), row(1, "B", "2"), row(2, " A ", "3")];
    expect([...problemsIn(rows).keys()]).toEqual([0, 2]);
  });

  test("leaves an empty row and an empty value alone", () => {
    expect(problemsIn([row(0, "", ""), row(1, "A", "")]).size).toBe(0);
  });
});

describe("unsavedIn", () => {
  test("counts what was added, changed and removed", () => {
    const rows = [row(0, "A", "2"), row(1, "C", "3")];
    expect(unsavedIn(rows, { A: "1", B: "2" })).toBe(3);
  });

  test("counts a value with no name, which leaving would lose", () => {
    const rows = [row(0, "A", "1"), row(1, "", "secret")];
    expect(unsavedIn(rows, { A: "1" })).toBe(1);
  });

  test("counts nothing in an untouched editor", () => {
    expect(unsavedIn(rowsOf({}), {})).toBe(0);
    expect(unsavedIn(rowsOf({ A: "1" }), { A: "1" })).toBe(0);
  });
});

describe("reread", () => {
  test("an untouched editor takes what was saved", () => {
    const next = reread(editOf({ A: "1" }), {
      vars: { A: "1", B: "2" },
      version: "v2"
    });
    expect(varsOf(next.rows)).toEqual({ A: "1", B: "2" });
    expect(next).toMatchObject({ version: "v2", latest: null });
  });

  test("edits stay, with the version they were made on", () => {
    const edit = editOf({ A: "1" }, [row(0, "A", "mine")]);
    const read = { vars: { A: "1", API_KEY: "theirs" }, version: "v2" };
    const next = reread(edit, read);
    expect(next.rows).toEqual(edit.rows);
    expect(next.version).toBe("v1");
    expect(next.latest).toEqual(read);
  });

  test("a value with no name yet isn't dropped", () => {
    const rows = [row(0, "A", "1"), row(1, "", "secret")];
    const next = reread(editOf({ A: "1" }, rows), {
      vars: { A: "1", B: "2" },
      version: "v2"
    });
    expect(next.rows).toEqual(rows);
    expect(next.latest).not.toBeNull();
  });

  test("the same variables under a new version aren't a change", () => {
    const edit = editOf({ A: "1" }, [row(0, "A", "mine")]);
    const next = reread(edit, { vars: { A: "1" }, version: "v2" });
    expect(next).toEqual({ ...edit, version: "v2" });
  });

  test("a read of what was just saved leaves the rows as they are", () => {
    const rows = [row(4, "B", "2"), row(1, "A", "1")];
    const next = reread(editOf({}, rows), {
      vars: { A: "1", B: "2" },
      version: "v2"
    });
    expect(next.rows).toEqual(rows);
    expect(next).toMatchObject({ version: "v2", latest: null });
  });
});

describe("bringIn", () => {
  const edit: Edit = {
    ...editOf({ KEPT: "1", GONE: "1", MOVED: "1", BOTH: "1" }, [
      row(0, "KEPT", "mine"),
      row(1, "GONE", "1"),
      row(2, "MOVED", "1"),
      row(3, "BOTH", "mine"),
      row(4, "ADDED", "mine")
    ]),
    latest: {
      vars: { KEPT: "1", MOVED: "theirs", BOTH: "theirs", API_KEY: "theirs" },
      version: "v2"
    }
  };

  test("keeps my changes and takes theirs", () => {
    const next = bringIn(edit);
    expect(varsOf(next.rows)).toEqual({
      KEPT: "mine",
      MOVED: "theirs",
      BOTH: "mine",
      ADDED: "mine",
      API_KEY: "theirs"
    });
    expect(next.base).toEqual(edit.latest?.vars);
    expect(next).toMatchObject({ version: "v2", latest: null });
    expect(new Set(next.rows.map((r) => r.key)).size).toBe(next.rows.length);
  });

  test("keeps a value with no name yet", () => {
    const rows = [...edit.rows, row(9, "", "secret")];
    expect(bringIn({ ...edit, rows }).rows).toContainEqual(rows.at(-1));
  });

  test("names what both changed", () => {
    expect(clashesIn(edit)).toEqual(["BOTH"]);
    expect(clashesIn({ ...edit, latest: null })).toEqual([]);
  });

  test("a variable I removed and they changed clashes, and stays removed", () => {
    const removed = { ...editOf({ A: "1" }, []), latest: null };
    const both = { ...removed, latest: { vars: { A: "2" }, version: "v2" } };
    expect(clashesIn(both)).toEqual(["A"]);
    expect(varsOf(bringIn(both).rows)).toEqual({});
  });
});
