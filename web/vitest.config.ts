import { defineConfig } from "vitest/config"

// Playwright runs e2e/; vitest runs the rest.
export default defineConfig({
  test: { exclude: ["e2e/**", "node_modules/**", ".next/**"] },
})
