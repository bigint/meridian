import type { Page } from "@playwright/test"
import { expect, test } from "./fixtures"
import { userState } from "./state"

// Starts signed in from the session auth.spec.ts saved: zero sign-ins. The
// server reads GitHub from the fake serve.sh starts, which has example/infra
// and no other repository.
test.use({ storageState: userState })
test.describe.configure({ mode: "serial" })

// Where the tests find the projects they add.
let infra = ""
let gone = ""

// eventually reloads the page until check passes, for up to 30 seconds: a
// sync finishes in the background, and nothing pushes it to the page yet.
async function eventually(page: Page, check: () => Promise<void>) {
  await expect(async () => {
    await page.reload()
    await check()
  }).toPass({ timeout: 30_000 })
}

function configsFound(page: Page) {
  return page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: /^Configs found/ }) })
    .locator("tbody th")
}

function notice(page: Page, text: string) {
  return page.getByRole("status").filter({ hasText: text })
}

async function addProject(page: Page, name: string, repository: string) {
  await page.goto("/projects")
  await page.getByRole("link", { name: "Add project" }).click()
  await expect(page).toHaveTitle("Add project · Meridian")
  await page.getByLabel("Name", { exact: true }).fill(name)
  await page.getByLabel("Repository").fill(repository)
}

test("adding a project syncs it and shows its apps", async ({ page }) => {
  await page.goto("/projects")
  await expect(page).toHaveTitle("Projects · Meridian")
  await expect(page.getByText("No projects yet.")).toBeVisible()

  await addProject(page, "Infra", "example/infra")
  await expect(page.getByLabel("Branch")).toHaveValue("main")
  await page.getByLabel("Config paths").fill("deploy/*.yml")
  await page.getByRole("button", { name: "Create Project" }).click()

  await expect(page).toHaveURL(/\/projects\/\d+$/)
  infra = new URL(page.url()).pathname
  await expect(notice(page, "Project added. Syncing now.")).toBeVisible()
  await expect(page).toHaveTitle("Infra · Meridian")
  await eventually(page, async () => {
    await expect(configsFound(page)).toHaveText(
      ["api", "blog", "web · production", "web · staging"],
      { timeout: 1_000 },
    )
  })
})

test("an app with an accessory opens", async ({ page }) => {
  await page.goto(infra)
  await page.getByRole("link", { name: "api", exact: true }).first().click()
  await expect(page).toHaveURL(/\/apps\/\d+$/)
  await expect(page.getByRole("heading", { name: "api" })).toBeVisible()
  const accessories = page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: /^Accessories/ }) })
  await expect(accessories.getByText("db", { exact: true })).toBeVisible()
  await expect(accessories.getByText("db-1.example.com")).toBeVisible()
})

test("a config error shows its file and line", async ({ page }) => {
  await page.goto(infra)
  const errors = page.locator("[data-config-errors]")
  await expect(errors.locator("code")).toHaveText("deploy/broken.yml:6")
  await expect(errors.getByRole("listitem")).toContainText(
    "servers/web/hosts: should be an array",
  )
  await expect(errors.getByRole("link", { name: "view" })).toHaveAttribute(
    "href",
    `http://127.0.0.1:3190/example/infra/blob/${"a".repeat(40)}/deploy/broken.yml#L6`,
  )
})

test("the list shows each project's sync state", async ({ page }) => {
  await page.goto("/projects")
  const row = page.getByRole("row").filter({ hasText: "Infra" })
  await expect(row.locator("td").nth(1)).toHaveText("4")
  await expect(row.locator("code")).toHaveText("aaaaaaa")
  await expect(row.getByTestId("badge")).toHaveText("✕ 1 parse error")
})

test("a notice shows once, without JavaScript too", async ({ browser }) => {
  const context = await browser.newContext({
    baseURL: "http://127.0.0.1:3100",
    javaScriptEnabled: false,
    storageState: userState,
  })
  const page = await context.newPage()
  await page.goto(infra)
  await page.getByRole("button", { name: "Sync now" }).click()

  await expect(page).toHaveURL(new RegExp(`${infra}$`))
  await expect(notice(page, "Syncing example/infra.")).toBeVisible()
  await page.reload()
  await expect(page.getByText("Syncing example/infra.")).toHaveCount(0)
  await context.close()
})

test("a form with problems says so and keeps what was typed", async ({
  page,
}) => {
  await addProject(page, "Nope", "nope")
  await page.getByRole("button", { name: "Create Project" }).click()

  const summary = page.getByRole("alert")
  await expect(summary.getByTestId("alert-title")).toHaveText(
    "Please fix 1 problem",
  )
  await expect(summary.getByRole("listitem")).toHaveText([
    "Repo full name must look like owner/name",
  ])
  await expect(page.getByTestId("field-error")).toHaveText(
    "must look like owner/name",
  )
  await expect(page.getByLabel("Name", { exact: true })).toHaveValue("Nope")
  await expect(page.getByLabel("Repository")).toHaveValue("nope")
  await expect(page).toHaveURL(/\/projects\/new$/)
})

test("editing the config paths syncs again", async ({ page }) => {
  await page.goto(infra)
  await page.getByRole("link", { name: "Edit", exact: true }).click()
  await expect(page).toHaveTitle("Edit Infra · Meridian")
  await expect(page.getByLabel("Config paths")).toHaveValue("deploy/*.yml")
  await page.getByLabel("Config paths").fill("deploy/blog.yml")
  await page.getByRole("button", { name: "Update Project" }).click()

  await expect(page).toHaveURL(new RegExp(`${infra}$`))
  await expect(notice(page, "Project saved. Syncing now.")).toBeVisible()
  await eventually(page, async () => {
    await expect(configsFound(page)).toHaveText(["blog"], { timeout: 1_000 })
  })

  // A new name changes nothing sync reads: no sync. Then the name goes back.
  for (const name of ["Infra repository", "Infra"]) {
    await page.goto(`${infra}/edit`)
    await page.getByLabel("Name", { exact: true }).fill(name)
    await page.getByRole("button", { name: "Update Project" }).click()
    await expect(page).toHaveURL(new RegExp(`${infra}$`))
    await expect(notice(page, "Project saved.")).toHaveText("Project saved.")
    await expect(page.getByRole("heading", { name, exact: true })).toBeVisible()
  }
})

test("deploying with Meridian's servers needs a secrets key", async ({
  page,
}) => {
  // serve.sh sets no MERIDIAN_SECRETS_KEY.
  const refused = "needs MERIDIAN_SECRETS_KEY set first"
  await page.goto(`${infra}/edit`)
  await expect(page.getByLabel("CI (GitHub Actions)")).toBeChecked()
  await page.getByLabel("Meridian's servers").check()
  await page.getByRole("button", { name: "Update Project" }).click()

  await expect(page.getByRole("alert").getByRole("listitem")).toHaveText([
    `Deploy with ${refused}`,
  ])
  await expect(page.getByTestId("field-error")).toHaveText(refused)
  await expect(page.getByLabel("Meridian's servers")).toBeChecked()
  await expect(page).toHaveURL(new RegExp(`${infra}/edit$`))
})

test("a repository GitHub doesn't have says so", async ({ page }) => {
  await addProject(page, "Gone", "example/gone")
  await page.getByRole("button", { name: "Create Project" }).click()
  await expect(page).toHaveURL(/\/projects\/\d+$/)
  gone = new URL(page.url()).pathname

  await eventually(page, async () => {
    await expect(
      page.getByText("Meridian can't read this repository from GitHub"),
    ).toBeVisible({ timeout: 1_000 })
  })
  await expect(page.locator("[data-sync-error]")).toContainText("404")

  await page.goto("/projects")
  const row = page.getByRole("row").filter({ hasText: "Gone" })
  await expect(row.getByTestId("badge")).toHaveText("✕ Can't read GitHub")
})

test("removing a project asks first", async ({ page }) => {
  const question = "Remove this project from Meridian? Nothing in Git changes."
  await page.goto(`${gone}/edit`)
  await expect(page).toHaveTitle("Edit Gone · Meridian")

  // No keeps it.
  page.once("dialog", async (dialog) => {
    expect(dialog.message()).toBe(question)
    await dialog.dismiss()
  })
  await page.getByRole("button", { name: "Remove project" }).click()
  await expect(page).toHaveURL(new RegExp(`${gone}/edit$`))

  // Yes removes it.
  let asked = ""
  page.once("dialog", async (dialog) => {
    asked = dialog.message()
    await dialog.accept()
  })
  await page.getByRole("button", { name: "Remove project" }).click()
  await expect(page).toHaveURL(/\/projects$/)
  expect(asked).toBe(question)
  await expect(
    notice(page, "Project removed. Nothing in Git was changed."),
  ).toBeVisible()
  await expect(page.getByRole("row").filter({ hasText: "Gone" })).toHaveCount(0)
  await expect(page.getByRole("row").filter({ hasText: "Infra" })).toHaveCount(
    1,
  )
})

test("a project that isn't there is a 404", async ({ page }) => {
  for (const path of ["/projects/99999", "/projects/abc"]) {
    const response = await page.goto(path)
    expect(response?.status(), path).toBe(404)
    await expect(
      page.getByRole("heading", { name: "Page not found" }),
    ).toBeVisible()
  }
})
