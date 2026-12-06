import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// The web app builds to dist/: index.html, hashed files in assets/, and what
// is in public/. The Rust server serves that folder (MERIDIAN_WEB_DIR) and,
// in development, proxies to this dev server instead. The router plugin
// writes routeTree.gen.ts from routes/ and splits each route into its own
// chunk; it has to come before react().
export default defineConfig({
  plugins: [
    tanstackRouter({
      target: "react",
      routesDirectory: "./routes",
      generatedRouteTree: "./routeTree.gen.ts",
      autoCodeSplitting: true
    }),
    react(),
    tailwindcss()
  ],
  resolve: {
    alias: { "@": fileURLToPath(new URL(".", import.meta.url)) }
  },
  build: { outDir: "dist" }
});
