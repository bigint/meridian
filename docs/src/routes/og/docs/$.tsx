import { createFileRoute } from "@tanstack/react-router";
import { render } from "takumi-js";
import { H, regions, W, x, y } from "@/components/world";
import { sectionOf, source } from "@/lib/source";
import world from "../../../../public/world.svg?raw";

// The link preview card of a docs page, 1200x630, in the look of /og.png:
// the page's title and description over the top of the world map.
// /og/docs/deploy/volumes.png is /docs/deploy/volumes, and
// /og/docs/index.png is /docs.

const land = world.match(/ d="([^"]+)"/)?.[1] ?? "";

const dots = regions
  .map(
    (r) =>
      `<circle cx="${x(r.lng)}" cy="${y(r.lat)}" r="8.5" fill="#16a34a" opacity="0.18"/>` +
      `<circle cx="${x(r.lng)}" cy="${y(r.lat)}" r="4" fill="#16a34a"/>`
  )
  .join("");

// The meridian, dashed, at longitude 0.
const meridian = `<line x1="${x(0)}" y1="0" x2="${x(0)}" y2="${H}" stroke="#71717a" stroke-width="1.5" stroke-dasharray="6 5"/>`;

const map = `data:image/svg+xml;utf8,${encodeURIComponent(
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}"><path fill="#d4d4d8" d="${land}"/>${meridian}${dots}</svg>`
)}`;

const Logo = () => (
  <svg width="36" height="36" viewBox="0 0 32 32" aria-hidden="true">
    <g fill="none" stroke="#18181b" strokeWidth="2.5">
      <circle cx="16" cy="16" r="13" />
      <ellipse cx="16" cy="16" rx="5.5" ry="13" />
    </g>
  </svg>
);

type CardProps = { title: string; description: string; section?: string };

const Card = ({ title, description, section }: CardProps) => (
  <div
    style={{
      display: "flex",
      flexDirection: "column",
      position: "relative",
      width: "100%",
      height: "100%",
      padding: "64px 72px",
      backgroundColor: "#ffffff",
      color: "#18181b"
    }}
  >
    <img
      src={map}
      alt=""
      width={W}
      height={H}
      style={{ position: "absolute", left: 100, top: 440 }}
    />
    <div
      style={{
        display: "flex",
        alignItems: "center",
        justifyContent: "space-between"
      }}
    >
      <div style={{ display: "flex", alignItems: "center", gap: 14 }}>
        <Logo />
        <span style={{ fontSize: 30, fontWeight: 600 }}>Meridian</span>
      </div>
      <span style={{ fontSize: 24, color: "#71717a" }}>
        {section ? `Docs · ${section}` : "Docs"}
      </span>
    </div>
    <div
      style={{
        marginTop: 64,
        fontSize: 76,
        fontWeight: 700,
        letterSpacing: "-0.04em",
        lineHeight: 1.05
      }}
    >
      {title}
    </div>
    <div
      style={{
        marginTop: 22,
        maxWidth: 1000,
        fontSize: 30,
        lineHeight: 1.35,
        color: "#52525b",
        lineClamp: 2
      }}
    >
      {description}
    </div>
  </div>
);

export const Route = createFileRoute("/og/docs/$")({
  server: {
    handlers: {
      GET: async ({ params }) => {
        const path = params._splat?.replace(/\.png$/, "") ?? "";
        const slugs = path === "index" ? [] : path.split("/");
        const page = params._splat?.endsWith(".png")
          ? source.getPage(slugs)
          : undefined;
        if (!page) return new Response("Not found", { status: 404 });

        // Rendered whole, not streamed, so a HEAD request has nothing to cut.
        const png = await render(
          <Card
            title={page.data.title}
            description={page.data.description ?? ""}
            section={sectionOf(page.url)}
          />,
          { width: 1200, height: 630, format: "png", emoji: false }
        );
        return new Response(png, {
          headers: {
            "Content-Type": "image/png",
            "Cache-Control": "public, max-age=86400"
          }
        });
      }
    }
  }
});
