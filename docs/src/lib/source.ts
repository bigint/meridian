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
