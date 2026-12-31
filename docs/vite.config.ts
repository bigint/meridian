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
      prerender: { enabled: true, filter: ({ path }) => !path.includes("#") }
    }),
    react(),
    nitro()
  ],
  resolve: {
    tsconfigPaths: true,
    alias: { tslib: "tslib/tslib.es6.js" }
  }
});
