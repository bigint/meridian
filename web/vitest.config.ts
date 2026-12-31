import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";

// Not vite.config.ts: its router plugin writes routeTree.gen.ts.
export default defineConfig({
  resolve: {
    alias: { "@": fileURLToPath(new URL(".", import.meta.url)) }
  }
});
