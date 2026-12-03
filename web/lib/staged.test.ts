import { expect, test } from "vitest"
import { staged } from "./staged"

const settings = {
  source: { kind: "repo" as const, repo: "acme/shop", branch: "main" },
  port: 8080,
  restart: { policy: "on-failure" as const, max_retries: 10 },
  auto_deploy: true,
}

test("no draft stages nothing", () => {
  expect(staged(settings, null)).toEqual([])
})

test("a draft names what it changes; blank and missing are the same", () => {
  expect(
    staged(settings, {
      ...settings,
      source: { ...settings.source, root_dir: "" },
      port: 3000,
      health_path: "/up",
      restart: { policy: "always", max_retries: 10 },
    }),
  ).toEqual(["port", "health check path", "restart policy"])
})
