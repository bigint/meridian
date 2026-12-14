import { loader } from "fumadocs-core/source";
import { defineDocs } from "fumadocs-mdx/macro";

// Every page is an .mdx file under content/, served under /docs:
// content/deploy/volumes.mdx is /docs/deploy/volumes.
const docs = defineDocs({ dir: "content" });

export const docsClient = docs.client();

export const source = loader({
  source: docs.toFumadocsSource(),
  baseUrl: "/docs"
});

type Node = ReturnType<typeof source.getPageTree>["children"][number];

const holds = (node: Node, url: string): boolean => {
  if (node.type === "page") return node.url === url;
  if (node.type === "folder")
    return node.index?.url === url || node.children.some((n) => holds(n, url));
  return false;
};

// The sidebar section a page is listed under, from the separators in
// content/meta.json: "Deploy" for /docs/deploy/volumes.
export const sectionOf = (url: string) => {
  let section: string | undefined;
  for (const node of source.getPageTree().children) {
    if (node.type === "separator")
      section = typeof node.name === "string" ? node.name : undefined;
    else if (holds(node, url)) return section;
  }
};

// Where a page's link preview image is served: /og/docs/deploy/volumes.png,
// and /og/docs/index.png for /docs.
export const ogImagePath = (url: string) =>
  `/og${url === "/docs" ? "/docs/index" : url}.png`;
