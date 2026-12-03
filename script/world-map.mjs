#!/usr/bin/env node
// Regenerates web/public/world.svg from Natural Earth's public-domain 110m
// land outlines, in the map's projection (server/internal/fleet/worldmap.go):
//
//   curl -fsSLO https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_110m_land.geojson
//   node script/world-map.mjs ne_110m_land.geojson
import { readFileSync, writeFileSync } from "node:fs"
import { fileURLToPath } from "node:url"

// Rounds half away from zero to one decimal, as the server does.
const round1 = (value) => {
  return Math.sign(value) * Math.round(Math.abs(value) * 10) / 10
}

const WIDTH = 1000
const NORTH = 84
const SOUTH = -58
const HEIGHT = round1((WIDTH * (NORTH - SOUTH)) / 360)

// A number as the SVG has always written it: 12.0, never 12.
const num = (value) => {
  return Number.isInteger(value) ? value.toFixed(1) : String(value)
}

const project = (lat, lng) => {
  const x = ((lng + 180) / 360) * WIDTH
  const y = ((NORTH - Math.min(Math.max(lat, SOUTH), NORTH)) / (NORTH - SOUTH)) * HEIGHT
  return [round1(x), round1(y)]
}

const source = process.argv[2]
if (!source) {
  console.error("usage: node script/world-map.mjs ne_110m_land.geojson")
  process.exit(1)
}
const geojson = JSON.parse(readFileSync(source, "utf8"))
const rings = geojson.features.flatMap(({ geometry }) =>
  (geometry.type === "Polygon" ? [geometry.coordinates] : geometry.coordinates).flat(),
)
const d = rings
  .map((ring) => {
    const points = ring
      .map(([lng, lat]) => project(lat, lng))
      .filter((p, i, all) => i === 0 || p[0] !== all[i - 1][0] || p[1] !== all[i - 1][1])
    if (points.length < 3) return null
    return "M" + points.map(([x, y]) => `${num(x)} ${num(y)}`).join("L") + "Z"
  })
  .filter(Boolean)
  .join("")

const box = `0 0 ${WIDTH} ${num(HEIGHT)}`
const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${box}">
  <!-- Land outlines: Natural Earth 1:110m, public domain (naturalearthdata.com). -->
  <symbol id="land" viewBox="${box}"><path fill="currentColor" d="${d}"/></symbol>
  <use href="#land"/>
</svg>
`
writeFileSync(fileURLToPath(new URL("../web/public/world.svg", import.meta.url)), svg)
console.log(`Wrote world.svg: ${rings.length} rings, ${Math.floor(svg.length / 1024)} KB`)
