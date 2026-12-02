import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import type { Page } from "@playwright/test"
import { expect, test } from "./fixtures"
import { userState } from "./state"

// Starts signed in from the session auth.spec.ts saved: zero sign-ins. These
// tests never change the password, which shell.spec.ts signs in with.
test.use({ storageState: userState })
test.describe.configure({ mode: "serial" })

// kamalVersion is the Kamal version parser/Gemfile.lock pins, which the
// server reports from the parser it runs.
function kamalVersion(): string {
  const lock = readFileSync(
    resolve(__dirname, "..", "..", "parser", "Gemfile.lock"),
    "utf8",
  )
  const version = /^ {4}kamal \(([^)]+)\)$/m.exec(lock)?.[1]
  if (!version) throw new Error("parser/Gemfile.lock pins no kamal version")
  return version
}

// save clicks a form's submit button and waits for the Server Action's answer,
// so a test never ends with a save still in flight.
async function save(page: Page, name: string, exact = false) {
  await Promise.all([
    page.waitForResponse((r) => r.request().method() === "POST"),
    page.getByRole("button", { name, exact }).click(),
  ])
}

test("the account name changes", async ({ page }) => {
  await page.goto("/settings")
  await expect(page).toHaveTitle("Settings · Meridian")

  try {
    await page.getByLabel("Name", { exact: true }).fill("Ada King")
    await save(page, "Save account")
    await expect(page.getByText("Account saved.")).toBeVisible()
    await expect(
      page.getByRole("button", { name: "Account: Ada King", exact: true }),
    ).toBeVisible()
  } finally {
    // Back to how it was, even when an assertion above failed.
    await page.goto("/settings")
    await page.getByLabel("Name", { exact: true }).fill("Ada")
    await save(page, "Save account")
    await page.goto("/settings")
    await expect(
      page.getByRole("button", { name: "Account: Ada", exact: true }),
    ).toBeVisible()
  }
})

test("where Meridian runs is saved", async ({ page }) => {
  await page.goto("/settings")
  const place = page.getByLabel("Place")
  const latitude = page.getByLabel("Latitude")
  const longitude = page.getByLabel("Longitude")
  const before = {
    place: await place.inputValue(),
    latitude: await latitude.inputValue(),
    longitude: await longitude.inputValue(),
  }

  try {
    await place.fill("Singapore")
    await latitude.fill("1.35")
    await longitude.fill("103.82")
    await save(page, "Save", true)
    await expect(page.getByText("Settings saved.")).toBeVisible()

    await page.reload()
    await expect(place).toHaveValue("Singapore")
    await expect(latitude).toHaveValue("1.35")
    await expect(longitude).toHaveValue("103.82")
  } finally {
    // Leave the location as it was found: blank fields clear it.
    await page.goto("/settings")
    await place.fill(before.place)
    await latitude.fill(before.latitude)
    await longitude.fill(before.longitude)
    await save(page, "Save", true)
    await page.goto("/settings")
    await expect(place).toHaveValue(before.place)
    await expect(latitude).toHaveValue(before.latitude)
    await expect(longitude).toHaveValue(before.longitude)
  }
})

test("connections say how GitHub is reached and which Kamal reads configs", async ({
  page,
}) => {
  await page.goto("/settings")
  const rows = page.getByTestId("connection")
  await expect(
    rows.filter({ hasText: "GitHub" }).getByTestId("badge"),
  ).toHaveText("Token")
  await expect(
    rows.filter({ hasText: "Kamal" }).getByTestId("badge"),
  ).toHaveText(kamalVersion())
})

test("the old settings address still works", async ({ page }) => {
  await page.goto("/settings/account")
  await expect(page).toHaveURL(/\/settings$/)
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible()
})
