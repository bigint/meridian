import { expect, test } from "./fixtures"
import { userState } from "./state"

test.use({ storageState: userState })

// Ada invites Grace; Grace opens the link signed out, joins, and lands
// signed in as herself. The link then no longer works, and Ada removes her.
test("an invite brings in a teammate, once", async ({ page, browser }) => {
  await page.goto("/settings/people")
  await expect(
    page.getByRole("heading", { name: "People" }).first(),
  ).toBeVisible()
  await page.getByLabel("Email").fill("grace@example.com")
  await page.getByRole("button", { name: "Create invite link" }).click()
  const link = page.locator("pre, code").filter({ hasText: "/invite/" }).first()
  await expect(link).toBeVisible()
  const url = new URL((await link.textContent())!.trim())

  const guest = await browser.newContext()
  const grace = await guest.newPage()
  await grace.goto(url.pathname)
  await expect(
    grace.getByRole("heading", { name: "Join Meridian" }),
  ).toBeVisible()
  await grace.getByLabel("Name").fill("Grace")
  await grace.getByLabel("Password").fill("grace's long password")
  await grace.getByRole("button", { name: "Join" }).click()
  await expect(
    grace.getByRole("button", { name: "Account: Grace" }),
  ).toBeVisible()

  const again = await (await browser.newContext()).newPage()
  await again.goto(url.pathname)
  await again.getByLabel("Name").fill("Mallory")
  await again.getByLabel("Password").fill("mallory's long password")
  await again.getByRole("button", { name: "Join" }).click()
  await expect(again.getByText(/used, withdrawn or has expired/)).toBeVisible()

  await page.goto("/settings/people")
  const row = page.getByRole("row").filter({ hasText: "grace@example.com" })
  page.once("dialog", (dialog) => dialog.accept())
  await row.getByRole("button", { name: "Remove" }).click()
  await expect(
    page.getByText("Removed. They are signed out everywhere."),
  ).toBeVisible()
  await grace.goto("/settings")
  await expect(grace).toHaveURL(/\/session\/new/)
  await guest.close()
})
