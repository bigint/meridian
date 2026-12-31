import tailwindcss from "@tailwindcss/vite";
import { tanstackStart } from "@tanstack/react-start/plugin/vite";
import react from "@vitejs/plugin-react";
import { fumadocsMdx } from "fumadocs-mdx/vite";
import { nitro } from "nitro/vite";
import { defineConfig } from "vite";
import { remarkDiagram } from "./src/lib/remark-diagram";

// Every page is rendered to HTML at build time. The Node server in .output
// serves those pages and the search, sitemap, llms.txt and og image routes;
// it listens on PORT.
//
// meridian.yoginth.com is a Cloudflare Worker (wrangler.jsonc): `pnpm run
// deploy` builds the same pages as static assets, and a worker for the rest.

const noTransform = { headers: { "cache-control": "no-transform" } };

export default defineConfig({
  plugins: [
    // ```mermaid blocks become SVG at build time, beside Fumadocs' own
    // plugins.
    fumadocsMdx({
      globalOptions: {
        mdxOptions: {
          remarkPlugins: (plugins) => [...plugins, remarkDiagram]
        }
      }
    }),
    tailwindcss(),
    // A link to a page's section is the page again: rendered as well, the two
    // write one file at the same time and can leave it cut short.
    tanstackStart({
      prerender: {
        enabled: true,
        filter: ({ path }) => !path.includes("#")
      }
    }),
    react(),
    // The pages with an email address in a command or an example: Cloudflare
    // otherwise rewrites it into a link to its own decoder. It doesn't
    // compress a no-transform page either, so only these.
    nitro({
      routeRules: {
        "/docs/security/overview": noTransform,
        "/docs/self-host/notifications": noTransform
      }
    })
  ],
  resolve: {
    tsconfigPaths: true,
    alias: { tslib: "tslib/tslib.es6.js" }
  }
});
