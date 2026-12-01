import {
  test as base,
  expect,
  type Browser,
  type BrowserContext,
  type Page,
} from "@playwright/test"

// Every spec imports test and expect from here, so every test fails if any
// page it opened broke the Content Security Policy: a securitypolicyviolation
// event, or a console error that mentions the policy. That covers the
// browser contexts a test makes itself, too.
export const test = base.extend<{ contentSecurityPolicy: void }>({
  contentSecurityPolicy: [
    async ({ browser, context }, runTest) => {
      const problems: string[] = []
      const watched = new WeakSet<BrowserContext>()

      const watchPage = (page: Page) => {
        page.on("console", (message) => {
          if (
            message.type() === "error" &&
            /Content Security Policy/i.test(message.text())
          ) {
            problems.push(`${page.url()}: ${message.text()}`)
          }
        })
      }
      const watch = async (ctx: BrowserContext) => {
        if (watched.has(ctx)) return
        watched.add(ctx)
        await ctx.addInitScript(() => {
          document.addEventListener("securitypolicyviolation", (event) => {
            console.error(
              `Content Security Policy violation: ${event.violatedDirective} (${event.blockedURI || "inline"})`,
            )
          })
        })
        ctx.pages().forEach(watchPage)
        ctx.on("page", watchPage)
      }

      await watch(context)
      const newContext = browser.newContext.bind(browser)
      const patched: Browser["newContext"] = async (options) => {
        const ctx = await newContext(options)
        await watch(ctx)
        return ctx
      }
      browser.newContext = patched
      try {
        await runTest()
      } finally {
        browser.newContext = newContext
      }
      expect(problems, "Content Security Policy violations").toEqual([])
    },
    { auto: true },
  ],
})

export { expect }
