// Same crop as /world.svg's land.
export const W = 1000;
const NORTH = 84;
const SOUTH = -58;
export const H = 394.4;

type GeoPoint = {
  lat: number;
  lng: number;
};

type Point = {
  x: number;
  y: number;
};

export const project = (p: GeoPoint): Point => ({
  x: ((p.lng + 180) / 360) * W,
  y: ((NORTH - Math.min(NORTH, Math.max(SOUTH, p.lat))) / (NORTH - SOUTH)) * H
});

export const arc = (a: Point, b: Point, bend: number): string => {
  const lift = Math.hypot(b.x - a.x, b.y - a.y) * bend;
  return `M${a.x} ${a.y} Q${(a.x + b.x) / 2} ${(a.y + b.y) / 2 - lift} ${b.x} ${b.y}`;
};
