import { describe, expect, it } from "vitest"
import {
  container,
  EMPTY_CONTAINER,
  EMPTY_TILE,
  formatBytes,
  formatRate,
  sparkline,
  status,
  tile,
} from "./live-stats"

describe("formatBytes and formatRate", () => {
  it("uses binary units", () => {
    expect(formatBytes(512)).toBe("512 B")
    expect(formatBytes(3.4 * 1024 * 1024)).toBe("3.4 MB")
    expect(formatRate(0)).toBe("0 B/s")
    expect(formatRate(14.7)).toBe("14.7 B/s")
    expect(formatRate(1229)).toBe("1.2 KB/s")
  })
})

describe("tile", () => {
  const host = {
    cpu_cores: 3.6,
    cores: 4,
    memory_used: 512,
    memory_total: 1024,
  }

  it("is empty without a host or a value", () => {
    expect(tile("cpu", null, [])).toBe(EMPTY_TILE)
    expect(tile("disk", host, [host])).toBe(EMPTY_TILE)
  })

  it("reads CPU as a share of the cores, levelled bad at 90%", () => {
    const view = tile("cpu", host, [{ cpu_cores: 1.8, cores: 4 }, host])
    expect(view.value).toBe("90.0%")
    expect(view.capacity).toBe("of 4 cores")
    expect(view.share).toBe("")
    expect(view.range).toBe("avg 67.5% · peak 90.0%")
    expect(view.level).toBe("bad")
    expect(view.trace).toMatch(/^M/)
  })

  it("adds the share to byte metrics", () => {
    const view = tile("memory", host, [host])
    expect(view.value).toBe("512 B")
    expect(view.capacity).toBe("of 1.0 KB")
    expect(view.share).toBe(" 50.0%")
    expect(view.level).toBeNull()
    expect(view.trace).toBe("") // one point draws no line
  })
})

describe("sparkline", () => {
  it("puts the newest point at the right edge", () => {
    expect(sparkline([1, 1], 100).trace).toMatch(/L120\.00 /)
  })
})

describe("container", () => {
  it("is empty without stats", () => {
    expect(container(undefined, null)).toBe(EMPTY_CONTAINER)
  })

  it("shows CPU against one core when the host is unknown", () => {
    const view = container({ id: "a", cpu_cores: 0.5, net_rx: 2048 }, null)
    expect(view.cpu).toBe("50.0%")
    expect(view.cpuTooltip).toBe(
      "0.500 cores (host cores unknown, shown against one)",
    )
    expect(view.memoryShare).toBeNull()
    expect(view.rx).toBe("2.0 KB/s")
    expect(view.tx).toBe("0 B/s")
  })
})

describe("status", () => {
  it("goes connecting, live, paused", () => {
    expect(status(null, 10_000)).toBe("connecting")
    expect(status(10_000, 14_000)).toBe("live")
    expect(status(10_000, 16_000)).toBe("paused")
  })
})
