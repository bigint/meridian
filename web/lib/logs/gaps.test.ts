import { describe, expect, test } from "vitest";
import { dropped, heard, noLinks } from "./gaps";

describe("a gap", () => {
  const before = heard(noLinks, "api", [1, 2, 3]);

  test("isn't there while the socket holds", () => {
    expect(heard(before, "api", [50, 51]).gaps).toEqual([]);
  });

  test("isn't there when the lines sent again reach the last one held", () => {
    expect(heard(dropped(before), "api", [3, 4, 5]).gaps).toEqual([]);
  });

  test("lies between the last line held and the first sent again", () => {
    expect(heard(dropped(before), "api", [40, 41]).gaps).toEqual([
      { source: "api", from: 3, to: 40 }
    ]);
  });

  test("goes when a live line overtook the ones sent again", () => {
    const overtaken = heard(dropped(before), "api", [60]);
    expect(overtaken.gaps).toHaveLength(1);
    expect(heard(overtaken, "api", [2, 3, 59, 60]).gaps).toEqual([]);
  });

  test("narrows when what is sent again starts before the live line", () => {
    const overtaken = heard(dropped(before), "api", [60]);
    expect(heard(overtaken, "api", [40, 59, 60]).gaps).toEqual([
      { source: "api", from: 3, to: 40 }
    ]);
  });

  test("is each source's own, and one never heard before has none", () => {
    const both = heard(before, "web", [3]);
    let links = heard(dropped(both), "web", [3, 9]);
    links = heard(links, "api", [40]);
    links = heard(links, "new", [40]);
    expect(links.gaps.map((g) => g.source)).toEqual(["api"]);
  });

  test("stays when the socket drops again", () => {
    let links = heard(dropped(before), "api", [40, 41]);
    // Retries while it is down say so each time.
    links = heard(dropped(dropped(links)), "api", [90]);
    expect(links.gaps).toEqual([
      { source: "api", from: 3, to: 40 },
      { source: "api", from: 41, to: 90 }
    ]);
  });
});
