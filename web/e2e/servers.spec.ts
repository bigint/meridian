import { expect, test } from "./fixtures"
import { userState } from "./state"

test.use({ storageState: userState })

// Add server makes a one-time join line for the roles ticked.
test("add server shows the join line once", async ({ page }) => {
  await page.goto("/servers")
  await page.getByRole("link", { name: "Add server" }).click()
  await expect(page.getByRole("heading", { name: "Add server" })).toBeVisible()
  await page.getByLabel(/Builder/).check()
  await page.getByRole("button", { name: "Make join command" }).click()
  const line = page
    .locator("pre, code")
    .filter({ hasText: "install.sh" })
    .first()
  await expect(line).toBeVisible()
  await expect(line).toContainText("--role node,builder")
  await expect(line).toContainText("--token meridian_join_")
})
