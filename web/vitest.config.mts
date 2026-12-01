import { fileURLToPath } from "node:url"
import { defineConfig } from "vitest/config"

// Playwright runs e2e/; vitest runs the rest.
export default defineConfig({
  resolve: { alias: { "@": fileURLToPath(new URL(".", import.meta.url)) } },
  test: { exclude: ["e2e/**", "node_modules/**", ".next/**"] },
})
