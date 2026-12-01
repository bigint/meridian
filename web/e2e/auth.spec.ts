import { expect, test, type Page } from "@playwright/test"
import { join } from "node:path"

const email = "ada@example.com"
const password = "correct horse battery"

// Specs after this one start signed in from this file.
export const userState = join(import.meta.dirname, ".tmp", "user.json")

// The server allows 10 sign-ins per 3 minutes from one address, and every test
// comes from 127.0.0.1. So the tests share one user and sign in as rarely as
// they can: four POSTs in all.
test.describe.configure({ mode: "serial" })

async function signIn(page: Page, address = email, secret = password) {
  await page.getByLabel("Email").fill(address)
  await page.getByLabel("Password").fill(secret)
  await page.getByRole("button", { name: "Sign in" }).click()
}

test("no page breaks the Content Security Policy", async ({ page }) => {
  const problems: string[] = []
  page.on("console", (message) => {
    if (message.type() === "error") problems.push(message.text())
  })
  await page.addInitScript(() => {
    document.addEventListener("securitypolicyviolation", (event) => {
      console.error(`CSP violation: ${event.violatedDirective}`)
    })
  })

  // First run is still open, so the sign-in page redirects to it: both pages
  // render here.
  for (const path of ["/session/new", "/first_run"]) {
    const response = await page.goto(path)
    const policy = response?.headers()["content-security-policy"] ?? ""
    expect(policy).toMatch(/'nonce-[^']+'/)
    await page.waitForLoadState("networkidle")
  }
  expect(problems).toEqual([])
})

test("first run needs the setup code", async ({ page }) => {
  await page.goto("/")
  await expect(page).toHaveURL(/\/first_run$/)

  await page.getByLabel("Setup code").fill("wrong")
  await page.getByLabel("Name").fill("Ada")
  await page.getByLabel("Email").fill(email)
  await page.getByLabel("Password").fill(password)
  await page.getByRole("button", { name: "Create account" }).click()

  await expect(
    page.getByText("Setup code doesn't match the one in Meridian's log"),
  ).toBeVisible()
  await expect(page).toHaveURL(/\/first_run$/)
})

test("first run creates the one user, then closes", async ({ page }) => {
  await page.goto("/first_run")
  await page.getByLabel("Setup code").fill(process.env.E2E_SETUP_CODE ?? "")
  await page.getByLabel("Name").fill("Ada")
  await page.getByLabel("Email").fill(email)
  await page.getByLabel("Password").fill(password)
  await page.getByRole("button", { name: "Create account" }).click()

  await expect(page).toHaveURL("/")
  await page.context().storageState({ path: userState })

  await page.goto("/first_run")
  await expect(page).toHaveURL("/")
})

test("a wrong password starts no session", async ({ page }) => {
  await page.goto("/session/new")
  await signIn(page, email, "not the password")

  await expect(
    page.getByText("Try another email address or password."),
  ).toBeVisible()
  await expect(page.getByLabel("Email")).toHaveValue(email)
})

test("signing in goes back to the page that asked", async ({ page }) => {
  await page.goto("/settings")
  await expect(page).toHaveURL("/session/new?return_to=%2Fsettings")

  await signIn(page)
  await expect(page).toHaveURL("/settings")
})

test("sign-in refuses to leave the site", async ({ page }) => {
  await page.goto("/session/new?return_to=//evil.example")
  await signIn(page)

  await expect(page).toHaveURL("/")
  const url = new URL(page.url())
  expect(url.host).toBe("127.0.0.1:3100")
  expect(url.pathname).toBe("/")
})
