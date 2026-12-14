import { createFileRoute } from "@tanstack/react-router";
import { llms } from "fumadocs-core/source";
import { siteUrl } from "@/lib/layout.shared";
import { source } from "@/lib/source";

// An index of the docs for AI tools: each page's title, link and
// description, grouped as in the sidebar.
const index = llms(source, { renderUrl: (item) => `${siteUrl}${item.url}` });

const header = `# Meridian

> Meridian is an open-source, self-hosted platform like Railway. It builds every push from GitHub and runs it on your own servers.
`;

// Fumadocs names the page tree "Docs"; the file starts with the project.
const body = () => index.index().replace(/^# .*\n/, header);

export const Route = createFileRoute("/llms.txt")({
  server: {
    handlers: {
      GET: () =>
        new Response(body(), {
          headers: { "Content-Type": "text/plain; charset=utf-8" }
        })
    }
  }
});
