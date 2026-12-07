import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// changeOrigin false: the Rust server checks Host against MERIDIAN_URL.
const server = { target: "http://127.0.0.1:3001", changeOrigin: false };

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
  server: {
    proxy: {
      "/api/": server,
      "/live": { ...server, ws: true },
      "/hooks/": server,
      "/agent/": server,
      "/up": server
    }
  },
  build: { outDir: "dist" }
});
