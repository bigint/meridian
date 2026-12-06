import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// The web app builds to dist/: index.html, hashed files in assets/, and what
// is in public/. The Rust server serves that folder (MERIDIAN_WEB_DIR). In
// development this dev server serves the app and sends what is the Rust
// server's to it on :3001, Host as the browser sent it, which the server
// checks against MERIDIAN_URL. The router plugin writes routeTree.gen.ts
// from routes/ and splits each route into its own chunk; it has to come
// before react().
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
