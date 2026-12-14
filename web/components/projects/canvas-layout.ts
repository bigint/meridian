import type { ServiceLink } from "@/lib/api/types";

// A service's card and what hangs off it, in canvas pixels.
export const CARD_W = 232;
export const CARD_H = 64;
// A domain's link sits above its card.
export const PILL_H = 16;
export const PILL_GAP = 12;
// A volume's tab hangs under its card.
export const VOLUME_H = 30;
// A service on more servers than one is a deck: the edge of a card shows under
// it for its second server, and one more for every server past that.
export const LAYER_H = 5;
const LAYERS = 2;
// Moved cards land on this grid.
const GRID = 8;

const GAP_X = 64;
const GAP_Y = 80;
const PER_ROW = 4;

export type Point = { x: number; y: number };

export type Rect = { x: number; y: number; w: number; h: number };

// What the layout needs to know of a service.
export type Item = {
  id: string;
  open: boolean;
  volume: boolean;
  layers: number;
  position: Point | null;
};

const above = (item: Item): number => (item.open ? PILL_H + PILL_GAP : 0);

const below = (item: Item): number =>
  (item.volume ? VOLUME_H : 0) + item.layers * LAYER_H;

// None with a volume: its tab hangs there, and it runs on one server.
export const layersOf = (servers: number, volume: boolean): number =>
  volume ? 0 : Math.min(Math.max(servers - 1, 0), LAYERS);

// The card with its pill, volume and layers, its top left at the card's.
export const rectOf = (item: Item, at: Point): Rect => ({
  x: at.x,
  y: at.y - above(item),
  w: CARD_W,
  h: above(item) + CARD_H + below(item)
});

export const boundsOf = (rects: Rect[]): Rect => {
  if (rects.length === 0) return { x: 0, y: 0, w: 0, h: 0 };
  const left = Math.min(...rects.map((r) => r.x));
  const top = Math.min(...rects.map((r) => r.y));
  const right = Math.max(...rects.map((r) => r.x + r.w));
  const bottom = Math.max(...rects.map((r) => r.y + r.h));
  return { x: left, y: top, w: right - left, h: bottom - top };
};

export const snap = (value: number): number => Math.round(value / GRID) * GRID;

// Rows by how far each service is from the public ones: a service with a
// domain on top, then what it reaches, and so on, each row centred.
const autoLayout = (items: Item[], links: ServiceLink[]) => {
  const ids = items.map((i) => i.id);
  const byId = new Map(items.map((i) => [i.id, i]));
  const open = new Set(items.filter((i) => i.open).map((i) => i.id));
  const depth = new Map(ids.map((id) => [id, 0]));
  // As many passes as services: a loop stops growing past it.
  for (let pass = 0; pass < ids.length; pass++) {
    for (const l of links) {
      if (open.has(l.to) || l.from === l.to) continue;
      const next = Math.min((depth.get(l.from) ?? 0) + 1, ids.length - 1);
      if (next > (depth.get(l.to) ?? 0)) depth.set(l.to, next);
    }
  }
  const layers: string[][] = [];
  for (const id of ids) {
    const d = depth.get(id) ?? 0;
    layers[d] = [...(layers[d] ?? []), id];
  }
  const lines: string[][] = [];
  const column = new Map<string, number>();
  for (const layer of layers.filter(Boolean)) {
    const pull = (id: string) => {
      const from = links
        .filter((l) => l.to === id && column.has(l.from))
        .map((l) => column.get(l.from) ?? 0);
      return from.length
        ? from.reduce((a, b) => a + b, 0) / from.length
        : Number.POSITIVE_INFINITY;
    };
    const inRow = (id: string) =>
      links.filter((l) => l.from === id && layer.includes(l.to)).length;
    const sorted = [...layer].sort(
      (a, b) => pull(a) - pull(b) || inRow(b) - inRow(a)
    );
    for (let i = 0; i < sorted.length; i += PER_ROW) {
      const line = sorted.slice(i, i + PER_ROW);
      line.forEach((id, j) => {
        column.set(id, j + (PER_ROW - line.length) / 2);
      });
      lines.push(line);
    }
  }
  const widest = Math.max(1, ...lines.map((l) => l.length));
  const width = widest * CARD_W + (widest - 1) * GAP_X;
  const out = new Map<string, Point>();
  let y = 0;
  for (const line of lines) {
    const inLine = line.flatMap((id) => byId.get(id) ?? []);
    const top = y + Math.max(0, ...inLine.map(above));
    const span = line.length * CARD_W + (line.length - 1) * GAP_X;
    const left = (width - span) / 2;
    line.forEach((id, j) => {
      out.set(id, { x: snap(left + j * (CARD_W + GAP_X)), y: snap(top) });
    });
    y = top + CARD_H + Math.max(0, ...inLine.map(below)) + GAP_Y;
  }
  return out;
};

// Saved spots first. With none saved, Meridian lays out every card; a card
// added since the others were moved goes in a row under them.
export const placeCards = (
  items: Item[],
  links: ServiceLink[]
): Map<string, Point> => {
  const saved = items.flatMap((i) =>
    i.position ? [{ item: i, at: i.position }] : []
  );
  if (saved.length === 0) return autoLayout(items, links);
  const out = new Map(saved.map(({ item, at }) => [item.id, at]));
  const rest = items.filter((i) => !i.position);
  if (rest.length === 0) return out;
  const box = boundsOf(saved.map(({ item, at }) => rectOf(item, at)));
  const top = box.y + box.h + GAP_Y + Math.max(0, ...rest.map(above));
  rest.forEach((item, n) => {
    out.set(item.id, {
      x: snap(box.x + n * (CARD_W + GAP_X)),
      y: snap(top)
    });
  });
  return out;
};

// Where a line meets a card, and the way it leaves or enters.
type End = { x: number; y: number; dx: number; dy: number };

type Shape = Rect & { card: number; pill: boolean };

const shapeOf = (item: Item, at: Point): Shape => ({
  ...rectOf(item, at),
  card: at.y,
  pill: item.open
});

// A card with a pill above is reached from the side, so the line misses it.
const side = (s: Shape, towards: number): End => {
  const left = towards < s.x + s.w / 2;
  return {
    x: left ? s.x : s.x + s.w,
    y: s.card + CARD_H / 2,
    dx: left ? -1 : 1,
    dy: 0
  };
};

const ROOM = 24;

export type Edge = { d: string; end: Point; mid: Point; length: number };

// A curve from under one card (and its volume) into the top of the other,
// or between their sides when neither is clear above the other.
export const edgeOf = (
  from: { item: Item; at: Point },
  to: { item: Item; at: Point }
): Edge => {
  const a = shapeOf(from.item, from.at);
  const b = shapeOf(to.item, to.at);
  const ax = a.x + a.w / 2;
  const bx = b.x + b.w / 2;
  let start: End;
  let end: End;
  if (b.y >= a.y + a.h + ROOM) {
    start = { x: ax, y: a.y + a.h, dx: 0, dy: 1 };
    end = b.pill ? side(b, ax) : { x: bx, y: b.card, dx: 0, dy: -1 };
  } else if (a.y >= b.y + b.h + ROOM) {
    start = a.pill ? side(a, bx) : { x: ax, y: a.card, dx: 0, dy: -1 };
    end = { x: bx, y: b.y + b.h, dx: 0, dy: 1 };
  } else {
    const right = bx > ax;
    start = {
      x: right ? a.x + a.w : a.x,
      y: a.card + CARD_H / 2,
      dx: right ? 1 : -1,
      dy: 0
    };
    end = {
      x: right ? b.x : b.x + b.w,
      y: b.card + CARD_H / 2,
      dx: right ? -1 : 1,
      dy: 0
    };
  }
  const length = Math.hypot(end.x - start.x, end.y - start.y);
  const reach = Math.max(32, length / 3);
  const c1 = { x: start.x + start.dx * reach, y: start.y + start.dy * reach };
  const c2 = { x: end.x + end.dx * reach, y: end.y + end.dy * reach };
  // The curve's halfway point, for its label.
  const mid = {
    x: (start.x + 3 * c1.x + 3 * c2.x + end.x) / 8,
    y: (start.y + 3 * c1.y + 3 * c2.y + end.y) / 8
  };
  return {
    d: `M${start.x} ${start.y} C${c1.x} ${c1.y} ${c2.x} ${c2.y} ${end.x} ${end.y}`,
    end: { x: end.x, y: end.y },
    mid,
    length
  };
};
