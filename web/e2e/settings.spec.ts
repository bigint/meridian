import { expect, test } from "./fixtures"
import { userState } from "./state"

// Starts signed in from the session auth.spec.ts saved: zero sign-ins. These
// tests never change the password, which shell.spec.ts signs in with.
test.use({ storageState: userState })
test.describe.configure({ mode: "serial" })

test("the account name changes", async ({ page }) => {
  await page.goto("/settings")
  await expect(page).toHaveTitle("Settings · Meridian")

  await page.getByLabel("Name", { exact: true }).fill("Ada King")
  await page.getByRole("button", { name: "Save account" }).click()
  await expect(page.getByText("Account saved.")).toBeVisible()
  await expect(
    page.getByRole("button", { name: "Account: Ada King" }),
  ).toBeVisible()

  // Back to how it was.
  await page.getByLabel("Name", { exact: true }).fill("Ada")
  await page.getByRole("button", { name: "Save account" }).click()
  await expect(page.getByText("Account saved.")).toBeVisible()
  await expect(page.getByRole("button", { name: "Account: Ada" })).toBeVisible()
})

test("where Meridian runs is saved", async ({ page }) => {
  await page.goto("/settings")
  await page.getByLabel("Place").fill("Singapore")
  await page.getByLabel("Latitude").fill("1.35")
  await page.getByLabel("Longitude").fill("103.82")
  await page.getByRole("button", { name: "Save", exact: true }).click()
  await expect(page.getByText("Settings saved.")).toBeVisible()

  await page.reload()
  await expect(page.getByLabel("Place")).toHaveValue("Singapore")
  await expect(page.getByLabel("Latitude")).toHaveValue("1.35")
  await expect(page.getByLabel("Longitude")).toHaveValue("103.82")
})

test("connections say how GitHub is reached and which Kamal reads configs", async ({
  page,
}) => {
  await page.goto("/settings")
  const rows = page.locator(".connection")
  await expect(rows.filter({ hasText: "GitHub" }).locator(".badge")).toHaveText(
    "Token",
  )
  await expect(rows.filter({ hasText: "Kamal" }).locator(".badge")).toHaveText(
    "2.12.0",
  )
})

test("the old settings address still works", async ({ page }) => {
  await page.goto("/settings/account")
  await expect(page).toHaveURL(/\/settings$/)
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible()
})
