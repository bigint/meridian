import { createFileRoute, notFound } from "@tanstack/react-router";
import { createServerFn } from "@tanstack/react-start";
import {
  DocsBody,
  DocsDescription,
  DocsPage,
  DocsTitle,
  EditOnGitHub
} from "fumadocs-ui/layouts/docs/page";
import { Suspense, use } from "react";
import { useMDXComponents } from "@/components/mdx";
import { repoUrl } from "@/lib/layout.shared";
import { docsClient, source } from "@/lib/source";

const loadPage = createServerFn({ method: "GET" })
  .validator((slugs: string[]) => slugs)
  .handler(async ({ data: slugs }) => {
    const page = source.getPage(slugs);
    if (!page) throw notFound();

    return {
      path: page.path,
      title: page.data.title,
      description: page.data.description
    };
  });

type PageData = Awaited<ReturnType<typeof loadPage>>;

const Content = ({ path, title, description }: PageData) => {
  const page = docsClient.getPage(path);
  if (!page) throw new Error(`unknown page: ${path}`);

  const { toc } = use(page.load());
  const MDX = page.body;

  return (
    <DocsPage toc={toc}>
      <DocsTitle>{title}</DocsTitle>
      <DocsDescription>{description}</DocsDescription>
      <DocsBody>
        <MDX components={useMDXComponents()} />
      </DocsBody>
      <EditOnGitHub href={`${repoUrl}/blob/main/docs/content/${path}`} />
    </DocsPage>
  );
};

const Page = () => {
  const data = Route.useLoaderData();

  return (
    <Suspense>
      <Content {...data} />
    </Suspense>
  );
};

export const Route = createFileRoute("/docs/$")({
  component: Page,
  loader: async ({ params }) => {
    const slugs = params._splat ? params._splat.split("/") : [];
    const data = await loadPage({ data: slugs });
    await docsClient.getPage(data.path)?.preload();
    return data;
  },
  head: ({ loaderData }) => ({
    meta: loaderData
      ? [
          { title: `${loaderData.title} · Meridian Docs` },
          { name: "description", content: loaderData.description ?? "" },
          { property: "og:title", content: loaderData.title },
          {
            property: "og:description",
            content: loaderData.description ?? ""
          }
        ]
      : []
  })
});
