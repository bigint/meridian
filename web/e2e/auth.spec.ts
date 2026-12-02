import type { Browser, Page } from "@playwright/test"
import { expect, test } from "./fixtures"
import { userState } from "./state"

const email = "ada@example.com"
const password = "correct horse battery"

// The server allows 10 sign-ins per 3 minutes from one address, and every test
// comes from 127.0.0.1 unless it sends X-Forwarded-For. So the tests share one
// user and sign in from 127.0.0.1 as rarely as they can: five POSTs in all,
// with shell.spec.ts.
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

  // The summary above the form, and the message under the field.
  const message = "Setup code doesn't match the one in Meridian's log"
  const summary = page.getByRole("alert")
  await expect(summary.getByTestId("alert-title")).toHaveText(
    "Please fix 1 problem",
  )
  await expect(summary.getByRole("listitem")).toHaveText([message])
  await expect(page.getByTestId("field-error")).toHaveText(
    "doesn't match the one in Meridian's log",
  )
  await expect(page).toHaveURL(/\/first_run$/)
  // The setup code is never sent back to the browser to fill in again.
  await expect(page.getByLabel("Setup code")).toHaveValue("")
})

test("first run creates the one user, then closes", async ({ page }) => {
  await page.goto("/first_run")
  await page.getByLabel("Setup code").fill(process.env.E2E_SETUP_CODE ?? "")
  await page.getByLabel("Name").fill("Ada")
  await page.getByLabel("Email").fill(email)
  await page.getByLabel("Password").fill(password)
  await page.getByRole("button", { name: "Create account" }).click()

  // First run lands on the projects page, with its welcome in a status box.
  await expect(page).toHaveURL("/projects")
  const welcome = "Welcome. Add your infra repository to begin."
  await expect(
    page.getByRole("status").filter({ hasText: welcome }),
  ).toBeVisible()
  // The notice is spent: the cookie that carried it is gone.
  await expect
    .poll(async () =>
      (await page.context().cookies()).map((cookie) => cookie.name),
    )
    .not.toContain("flash")

  // Leaving the page takes the notice with it, and coming back brings none.
  await page.locator("#sidebar").getByRole("link", { name: "Board" }).click()
  await expect(page).toHaveURL("/")
  await expect(page.getByText(welcome)).toHaveCount(0)
  await page.locator("#sidebar").getByRole("link", { name: "Projects" }).click()
  await expect(page).toHaveURL("/projects")
  await expect(page.getByText(welcome)).toHaveCount(0)
  await page.reload()
  await expect(page.getByText(welcome)).toHaveCount(0)
  await page.context().storageState({ path: userState })

  await page.goto("/first_run")
  await expect(page).toHaveURL("/")
})

test("without JavaScript a notice shows once, as text, and is cleared", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: "http://127.0.0.1:3100",
    javaScriptEnabled: false,
    storageState: userState,
  })
  const markup = "<b>Done</b>"
  await context.addCookies([
    {
      name: "flash",
      value: encodeURIComponent(JSON.stringify({ id: "a", notice: markup })),
      url: "http://127.0.0.1:3100",
    },
  ])
  const page = await context.newPage()

  await page.goto("/projects")
  const notice = page.getByRole("status").filter({ hasText: markup })
  await expect(notice).toBeVisible()
  await expect(notice.locator("b")).toHaveCount(0)
  await expect
    .poll(async () => (await context.cookies()).map((cookie) => cookie.name))
    .not.toContain("flash")

  await page.reload()
  await expect(page.getByText(markup)).toHaveCount(0)
  await context.close()
})

test("a wrong password starts no session", async ({ page }) => {
  await page.goto("/session/new")
  await signIn(page, email, "not the password")

  await expect(
    page.getByText("Try another email address or password."),
  ).toBeVisible()
  await expect(page.getByLabel("Email")).toHaveValue(email)
})

test("the sign-in form breaks no Content Security Policy", async ({ page }) => {
  // A user exists, so the form itself renders, and a wrong password renders
  // it again with the error. The fixture fails the test on any violation.
  const response = await page.goto("/session/new")
  expect(response?.headers()["content-security-policy"]).toMatch(
    /'nonce-[^']+'/,
  )
  await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible()
  await signIn(page, email, "not the password either")
  await expect(
    page.getByText("Try another email address or password."),
  ).toBeVisible()
  await page.waitForLoadState("networkidle")
})

// signInFrom opens the sign-in page in a fresh context whose every request
// claims to come from address, as a proxy in front would say.
async function signInFrom(browser: Browser, address: string) {
  const context = await browser.newContext({
    baseURL: "http://127.0.0.1:3100",
    storageState: { cookies: [], origins: [] },
    extraHTTPHeaders: { "X-Forwarded-For": address },
  })
  const page = await context.newPage()
  await page.goto("/session/new")
  // submit sends one wrong password and waits for the form's answer.
  const submit = async () => {
    const answered = page.waitForResponse(
      (r) =>
        r.request().method() === "POST" && r.url().includes("/session/new"),
    )
    await signIn(page, email, "not the password")
    await answered
  }
  return { context, page, submit }
}

test("sign-in attempts are limited per client address", async ({ browser }) => {
  // Keyed to two documentation addresses, so these attempts spend none of
  // the budget 127.0.0.1 has for the other tests.
  const first = await signInFrom(browser, "203.0.113.50")
  for (let attempt = 1; attempt <= 10; attempt++) {
    await first.submit()
    await expect(
      first.page.getByText("Try another email address or password."),
    ).toBeVisible()
  }
  await first.submit()
  await expect(first.page.getByText("Try again later.")).toBeVisible()
  await first.context.close()

  const second = await signInFrom(browser, "203.0.113.51")
  await second.submit()
  await expect(
    second.page.getByText("Try another email address or password."),
  ).toBeVisible()
  await second.context.close()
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
