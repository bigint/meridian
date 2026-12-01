import { expect, test, type Page } from "@playwright/test"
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
  await expect(
    page.getByText("This page arrives in a later phase of the rewrite."),
  ).toBeVisible()

  const toggle = page.getByRole("button", { name: "Collapse sidebar" })
  await expect(toggle).toHaveAttribute("aria-expanded", "true")

  await page.goto("/apps/3")
  await expect(sidebar.getByRole("link", { name: "Apps" })).toHaveAttribute(
    "aria-current",
    "page",
  )
  await expect(page.getByRole("heading", { name: "Apps" })).toBeVisible()
})

test("a collapsed sidebar is rendered collapsed, with no flicker", async ({
  page,
}) => {
  await page.goto("/")
  await page.getByRole("button", { name: "Collapse sidebar" }).click()
  await expect(page.locator(".shell")).toHaveAttribute("data-collapsed", "")
  await expect(
    page.getByRole("button", { name: "Expand sidebar" }),
  ).toHaveAttribute("aria-expanded", "false")

  const plain = await withoutScripts(page, "/")
  await expect(plain.locator(".shell")).toHaveAttribute("data-collapsed", "")
  await plain.context().close()

  // Leave the saved state as it was found.
  await page.getByRole("button", { name: "Expand sidebar" }).click()
  await expect(page.locator(".shell")).not.toHaveAttribute("data-collapsed")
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
  await page.getByRole("button", { name: "Collapse sidebar" }).hover()
  await page.waitForLoadState("networkidle")
  expect(problems).toEqual([])
})
