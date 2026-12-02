import { execFileSync } from "node:child_process"
import { resolve } from "node:path"
import type { Page } from "@playwright/test"
import { expect, test } from "./fixtures"
import { userState } from "./state"

// Starts signed in from the session auth.spec.ts saved. Signing in again would
// spend one of the ten attempts the server allows per 3 minutes.
test.use({ storageState: userState })

const labels = [
  "Board",
  "Map",
  "Apps",
  "Servers",
  "Traffic",
  "Activity",
  "Projects",
  "Agents",
  "Tunnels",
  "Secrets",
  "Settings",
]

// withoutScripts opens the page as the server renders it, with the
// cookies this page holds and JavaScript off.
async function withoutScripts(page: Page, path: string): Promise<Page> {
  const context = await page
    .context()
    .browser()!
    .newContext({
      baseURL: "http://127.0.0.1:3100",
      javaScriptEnabled: false,
      storageState: await page.context().storageState(),
    })
  const plain = await context.newPage()
  await plain.goto(path)
  return plain
}

test("the sidebar names its places and offers to collapse", async ({
  page,
}) => {
  await page.goto("/")
  const sidebar = page.locator("#sidebar")

  await expect(
    sidebar.getByRole("link").filter({ hasNotText: /^Meridian$/ }),
  ).toHaveText(labels)
  await expect(sidebar.getByRole("link", { name: "Board" })).toHaveAttribute(
    "aria-current",
    "page",
  )
  await expect(sidebar.getByRole("link", { name: "Apps" })).not.toHaveAttribute(
    "aria-current",
    "page",
  )
  await expect(page.getByRole("heading", { name: "Board" })).toBeVisible()

  const toggle = page.getByRole("button", { name: "Collapse sidebar" })
  await expect(toggle).toHaveAttribute("aria-expanded", "true")

  await page.goto("/traffic/3")
  await expect(sidebar.getByRole("link", { name: "Traffic" })).toHaveAttribute(
    "aria-current",
    "page",
  )
  await expect(page.getByRole("heading", { name: "Traffic" })).toBeVisible()
  await expect(
    page.getByText("This page arrives in a later phase of the rewrite."),
  ).toBeVisible()
})

test("a collapsed sidebar is rendered collapsed, with no flicker", async ({
  page,
}) => {
  await page.goto("/")
  await page.getByRole("button", { name: "Collapse sidebar" }).click()
  await expect(page.locator("[data-shell]")).toHaveAttribute(
    "data-collapsed",
    "",
  )
  await expect(
    page.getByRole("button", { name: "Expand sidebar" }),
  ).toHaveAttribute("aria-expanded", "false")

  const plain = await withoutScripts(page, "/")
  await expect(plain.locator("[data-shell]")).toHaveAttribute(
    "data-collapsed",
    "",
  )
  await plain.context().close()

  // Leave the saved state as it was found.
  await page.getByRole("button", { name: "Expand sidebar" }).click()
  await expect(page.locator("[data-shell]")).not.toHaveAttribute(
    "data-collapsed",
  )
})

test("the theme is rendered from the cookie", async ({ page }) => {
  await page.goto("/")
  await page.getByRole("button", { name: /^Account:/ }).click()

  await page.getByRole("button", { name: "Dark" }).click()
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark")
  let plain = await withoutScripts(page, "/")
  await expect(plain.locator("html")).toHaveAttribute("data-theme", "dark")
  await plain.context().close()

  await page.getByRole("button", { name: "System" }).click()
  await expect(page.locator("html")).not.toHaveAttribute("data-theme")
  plain = await withoutScripts(page, "/")
  await expect(plain.locator("html")).not.toHaveAttribute("data-theme")
  await plain.context().close()
})

test("choosing a theme recolours the page", async ({ page }) => {
  await page.goto("/")
  const background = () =>
    page.evaluate(() => getComputedStyle(document.body).backgroundColor)
  // The computed value of a palette variable, as a colour the body can match.
  const palette = (name: string) =>
    page.evaluate((n) => {
      const probe = document.createElement("span")
      probe.style.color = `var(${n})`
      document.body.append(probe)
      const colour = getComputedStyle(probe).color
      probe.remove()
      return colour
    }, name)

  await page.getByRole("button", { name: /^Account:/ }).click()
  await page.getByRole("button", { name: "Dark" }).click()
  expect(await background()).toBe(await palette("--color-zinc-950"))

  await page.getByRole("button", { name: "Light" }).click()
  expect(await background()).toBe(await palette("--color-white"))

  // Leave the theme as it was found.
  await page.getByRole("button", { name: "System" }).click()
})

test("signing out ends the session", async ({ browser }) => {
  // Its own context, so the saved session the other tests use stays valid.
  const context = await browser.newContext({
    baseURL: "http://127.0.0.1:3100",
    storageState: { cookies: [], origins: [] },
  })
  const page = await context.newPage()
  await page.goto("/session/new")
  await page.getByLabel("Email").fill("ada@example.com")
  await page.getByLabel("Password").fill("correct horse battery")
  await page.getByRole("button", { name: "Sign in" }).click()
  await expect(page).toHaveURL("/")

  await page.getByRole("button", { name: /^Account:/ }).click()
  await page.getByRole("button", { name: "Sign out" }).click()
  await expect(page).toHaveURL(/\/session\/new$/)

  await page.goto("/")
  await expect(page).toHaveURL(/\/session\/new/)
  await context.close()
})

test("the shell breaks no Content Security Policy", async ({ page }) => {
  const problems: string[] = []
  page.on("console", (message) => {
    if (message.type() === "error") problems.push(message.text())
  })
  await page.addInitScript(() => {
    document.addEventListener("securitypolicyviolation", (event) => {
      console.error(`CSP violation: ${event.violatedDirective}`)
    })
  })

  await page.goto("/")
  await page.getByRole("button", { name: /^Account:/ }).click()
  await page.keyboard.press("Escape")

  // Collapsed, the links' tooltips are on, and the tooltip is the one thing
  // that writes styles.
  await page.getByRole("button", { name: "Collapse sidebar" }).click()
  await page.locator("#sidebar").getByRole("link", { name: "Apps" }).hover()
  await expect(page.locator("#tooltip")).toBeVisible()
  expect(problems).toEqual([])

  // Leave the saved state as it was found.
  await page.getByRole("button", { name: "Expand sidebar" }).click()
})

test("the phone drawer closes after picking a place", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto("/")
  await page.getByRole("button", { name: "Menu" }).click()
  await expect(page.locator("#sidebar")).toBeVisible()

  await page.locator("#sidebar").getByRole("link", { name: "Apps" }).click()
  await expect(page).toHaveURL("/apps")
  await expect
    .poll(() =>
      page.locator("#sidebar").evaluate((el) => el.matches(":popover-open")),
    )
    .toBe(false)
})

test("on a phone the sidebar is a drawer and tables don't widen the page", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto("/")
  const sidebar = page.locator("#sidebar")
  const open = () => sidebar.evaluate((el) => el.matches(":popover-open"))
  await expect(sidebar).toBeHidden()

  await page.getByRole("button", { name: "Menu" }).click()
  await expect.poll(open).toBe(true)
  await expect(sidebar.getByRole("link", { name: "Apps" })).toBeVisible()
  await expect(sidebar.getByText("Manage")).toBeVisible()

  await page.keyboard.press("Escape")
  await expect.poll(open).toBe(false)
  await expect(sidebar).toBeHidden()

  await page.goto("/apps")
  await expect(page.getByRole("heading", { name: "Apps" })).toBeVisible()
  // The table is there with or without apps. Make one cell far wider than the
  // phone, so the check cannot pass just because the data is empty.
  const table = page.locator("table").first()
  await expect(table).toBeVisible()
  await table
    .locator("td")
    .first()
    .evaluate((td) => {
      const wide = document.createElement("div")
      wide.style.width = "900px"
      td.append(wide)
    })
  const wrap = table.locator("xpath=..")
  expect(await wrap.evaluate((el) => el.scrollWidth)).toBeGreaterThan(375)
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(375)
})

test("the server says so while the web app is down", async ({
  page,
  request,
}) => {
  // Next.js renames its process to "next-server (v…)", which hides the path
  // of start.mjs from pkill -f. So find this run's Go server by the absolute
  // path serve.sh built it at, and kill the child of it that is a
  // next-server: the one Next.js server it supervises, never another one on
  // this machine, and never a parse, which is the Go server's child too.
  const server = resolve(__dirname, ".tmp", "meridian")
  const pid = execFileSync("pgrep", ["-f", `^${server}$`], {
    encoding: "utf8",
  }).trim()
  execFileSync("pkill", ["-KILL", "-P", pid, "-f", "^next-server "])

  await expect
    .poll(async () => (await request.get("/up")).status(), { timeout: 2_000 })
    .toBe(503)
  const down = await request.get("/", { maxRedirects: 0 })
  expect(down.status()).toBe(502)
  expect(await down.text()).toBe("Meridian is starting. Try again in a moment.")
  expect((await request.get("/api/first_run")).status()).toBe(200)

  await expect(async () => {
    await page.goto("/")
    await expect(page.getByRole("heading", { name: "Board" })).toBeVisible({
      timeout: 1_000,
    })
  }).toPass({ timeout: 10_000 })
})
