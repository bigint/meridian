import { loader } from "fumadocs-core/source";
import { defineDocs } from "fumadocs-mdx/macro";

// Every page is an .mdx file under content/, served at its path from the
// root: content/install.mdx is /install.
const docs = defineDocs({ dir: "content" });

export const docsClient = docs.client();

export const source = loader({
  source: docs.toFumadocsSource(),
  baseUrl: "/"
});
