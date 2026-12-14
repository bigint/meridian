import { createFileRoute, Link } from "@tanstack/react-router";
import { HomeLayout } from "fumadocs-ui/layouts/home";
import { ArrowRight, Check, Copy } from "lucide-react";
import { useState } from "react";
import { World } from "@/components/world";
import { jsonLd } from "@/lib/json-ld";
import { baseOptions, repoUrl, siteUrl } from "@/lib/layout.shared";

const install =
  "curl -fsSL https://github.com/bigint/meridian/releases/latest/download/install.sh | sh -s -- control --url https://meridian.example.com";

const audiences = [
  {
    title: "For the people who ship",
    body: "Push to a branch and it deploys. Staged changes go out together, and a rollback runs exactly what ran before.",
    link: "Deploy from GitHub",
    page: "deploy/github"
  },
  {
    title: "For the people who run it",
    body: "One install line, then add servers from the app. Every server dials out; nothing needs an open port.",
    link: "Self-host",
    page: "self-host/install"
  },
  {
    title: "For the people who check",
    body: "Projects are kept apart by firewall rules on every node. Variables are sealed with AES-256-GCM.",
    link: "Security model",
    page: "security/overview"
  }
];

// The install line, cut to one line, with a button that copies it whole.
const InstallLine = () => {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    await navigator.clipboard.writeText(install);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };
  return (
    <div className="flex min-w-0 items-center gap-3 rounded-[10px] border bg-fd-card px-4 py-3.5 font-mono text-[13px]">
      <span className="text-(--color-chart-1)" aria-hidden="true">
        $
      </span>
      <code className="min-w-0 flex-1 truncate">{install}</code>
      <button
        type="button"
        onClick={copy}
        aria-label={copied ? "Copied" : "Copy the install command"}
        className="grid size-[30px] shrink-0 place-items-center rounded-md border text-fd-muted-foreground transition-colors hover:text-fd-foreground"
      >
        {copied ? (
          <Check className="size-3.5" aria-hidden="true" />
        ) : (
          <Copy className="size-3.5" aria-hidden="true" />
        )}
      </button>
    </div>
  );
};

const Home = () => (
  <HomeLayout
    {...baseOptions()}
    links={[{ text: "Docs", url: "/docs", active: "nested-url" }]}
  >
    <main className="w-full">
      <section className="mx-auto flex max-w-6xl flex-col items-center gap-5 px-6 pt-18 text-center">
        <p className="font-mono text-xs text-fd-muted-foreground">
          Open source · MIT licence
        </p>
        <h1 className="text-5xl font-semibold tracking-[-0.04em] text-balance md:text-7xl md:leading-none">
          Your own Railway.
        </h1>
        <p className="max-w-[34em] text-lg leading-relaxed text-fd-muted-foreground text-pretty md:text-[19px]">
          Meridian builds every push from GitHub and runs it on servers you own,
          on one machine or across regions, with domains, variables, live logs
          and exact rollback.
        </p>
        <div className="mt-1 flex flex-wrap justify-center gap-2.5">
          <Link
            to="/docs/$"
            params={{ _splat: "quickstart" }}
            className="inline-flex h-[42px] items-center rounded-md bg-fd-primary px-[18px] text-sm font-medium text-fd-primary-foreground hover:opacity-90"
          >
            Read the quickstart
          </Link>
          <a
            href={repoUrl}
            className="inline-flex h-[42px] items-center rounded-md border px-[18px] text-sm font-medium hover:bg-fd-accent"
          >
            View on GitHub
          </a>
        </div>
      </section>

      <section className="mx-auto max-w-6xl px-6 pt-12">
        <World />
        <p className="mt-10 text-center text-[13px] text-fd-muted-foreground">
          One server, or a fleet in any of 13 built-in regions. Your own servers
          serve your domains, each with one CNAME.
        </p>
      </section>

      <section className="mx-auto max-w-3xl px-6 pt-14">
        <InstallLine />
        <p className="mt-3 text-center text-[13px] text-fd-muted-foreground">
          On a fresh Ubuntu or Debian server, as root. Postgres and ClickHouse
          come with it.
        </p>
      </section>

      <section className="mx-auto grid max-w-6xl gap-10 px-6 py-22 md:grid-cols-3">
        {audiences.map((a) => (
          <div key={a.title} className="flex flex-col gap-2.5 border-t pt-5.5">
            <h2 className="text-[17px] font-semibold">{a.title}</h2>
            <p className="text-sm leading-relaxed text-fd-muted-foreground">
              {a.body}
            </p>
            <Link
              to="/docs/$"
              params={{ _splat: a.page }}
              className="mt-1 inline-flex items-center gap-1.5 text-sm font-medium underline-offset-4 hover:underline"
            >
              {a.link}
              <ArrowRight className="size-4" aria-hidden="true" />
            </Link>
          </div>
        ))}
      </section>
    </main>

    <footer className="border-t">
      <div className="mx-auto flex max-w-6xl flex-wrap items-center justify-between gap-4 px-6 py-6 text-[13px] text-fd-muted-foreground">
        <span>Meridian · MIT licence</span>
        <nav className="flex gap-5" aria-label="Footer">
          <a href="/docs" className="hover:text-fd-foreground">
            Docs
          </a>
          <a href={repoUrl} className="hover:text-fd-foreground">
            GitHub
          </a>
        </nav>
      </div>
    </footer>
  </HomeLayout>
);

const description =
  "Meridian is an open-source, self-hosted platform like Railway. It builds every push and runs it on your own servers.";

export const Route = createFileRoute("/")({
  component: Home,
  head: () => ({
    meta: [
      { title: "Meridian · Your own Railway" },
      { name: "description", content: description },
      { property: "og:title", content: "Meridian · Your own Railway" },
      {
        property: "og:description",
        content:
          "Build every push from GitHub and run it on servers you own, on one machine or across regions."
      },
      { property: "og:url", content: `${siteUrl}/` }
    ],
    links: [{ rel: "canonical", href: `${siteUrl}/` }],
    scripts: [
      jsonLd({
        "@graph": [
          { "@type": "WebSite", name: "Meridian", url: `${siteUrl}/` },
          {
            "@type": "SoftwareApplication",
            name: "Meridian",
            description,
            url: `${siteUrl}/`,
            applicationCategory: "DeveloperApplication",
            operatingSystem: "Linux",
            license: "https://opensource.org/licenses/MIT",
            offers: { "@type": "Offer", price: "0", priceCurrency: "USD" }
          }
        ]
      })
    ]
  })
});
