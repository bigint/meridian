import type { APIRequestContext } from "@playwright/test"
import { expect, test } from "./fixtures"
import { userState } from "./state"

test.use({ storageState: userState })

const origin = "http://127.0.0.1:3100"

// buildFirstQueued plays a builder: it joins with a builder's one-time
// token, claims the oldest queued deployment and finishes it with an image,
// as kaji build would. The suite runs no BuildKit. Returns the deployment's
// id.
async function buildFirstQueued(request: APIRequestContext): Promise<number> {
  const made = await request.post("/api/join-tokens", {
    headers: { Origin: origin },
    data: { roles: ["builder"] },
  })
  expect(made.status()).toBe(201)
  const { command } = (await made.json()) as { command: string }
  const token = /--token (\S+)/.exec(command)?.[1]
  expect(token).toBeTruthy()

  const joined = await request.post("/agent/join", {
    data: {
      token,
      hostname: "e2e-builder",
      machine_id: `e2e-${Date.now()}`,
      public_ip: "192.0.2.10",
      wg_public_key: "e2eKeyAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
    },
  })
  expect(joined.status()).toBe(200)
  const { agent_token } = (await joined.json()) as { agent_token: string }
  const auth = { Authorization: `Bearer ${agent_token}` }

  const claimed = await request.post("/agent/builds/claim", { headers: auth })
  expect(claimed.status()).toBe(200)
  const job = (await claimed.json()) as { id: number; repo: string }
  expect(job.repo).toBe("acme/hello")

  const finished = await request.post(`/agent/builds/${job.id}/finish`, {
    headers: auth,
    data: { digest: `sha256:${"ab".repeat(32)}` },
  })
  expect(finished.ok()).toBe(true)
  return job.id
}

// A service from the fake GitHub's acme/hello: it queues a build, a staged
// health check path deploys with Deploy, and a rollback turns auto-deploy
// off.
test("a repo service: queued, a staged change, a rollback", async ({
  page,
}) => {
  const name = `shop-${Date.now().toString(36)}`
  await page.goto("/projects")
  await page.getByLabel("Name").fill(name)
  await page.getByRole("button", { name: "New project" }).click()
  await expect(page.getByRole("heading", { name })).toBeVisible()

  await page.getByRole("link", { name: "Add service" }).click()
  await page.getByRole("link", { name: "GitHub repo" }).click()
  await expect(page.getByLabel("Repository")).toHaveValue(/acme\/hello$/)
  await expect(page.getByLabel("Name")).toHaveValue("hello")
  await page.getByRole("button", { name: "Create service" }).click()

  await expect(page).toHaveURL(/\/services\/\d+$/)
  const serviceURL = page.url()
  await expect(
    page.getByRole("cell", { name: "… Queued" }).getByTestId("badge"),
  ).toBeVisible()

  const built = await buildFirstQueued(page.request)
  await page.reload()
  const firstRow = page.getByRole("row").filter({
    has: page.getByRole("link", { name: `Deploy ${built}`, exact: true }),
  })
  await expect(firstRow.getByText("↑ Deploying")).toBeVisible()

  await page
    .getByRole("navigation", { name: "Service" })
    .getByRole("link", { name: "Settings" })
    .click()
  await page.getByLabel("Health check path").fill("/up")
  await page.getByRole("button", { name: "Save deploy" }).click()
  await expect(page.getByText("1 change", { exact: true })).toBeVisible()
  await page.getByRole("button", { name: "Deploy", exact: true }).click()
  await expect(page).toHaveURL(/\/deployments\/\d+$/)

  await page.goto(serviceURL)
  page.once("dialog", (dialog) => dialog.accept())
  await firstRow.getByRole("button", { name: "Rollback" }).click()
  // Rollback opens the new deployment; the service page says why pushes
  // stop deploying.
  await expect(page).toHaveURL(/\/deployments\/\d+$/)
  await page.goto(serviceURL)
  await expect(
    page.getByText(/Auto-deploy is off since the rollback on/),
  ).toBeVisible()
})
