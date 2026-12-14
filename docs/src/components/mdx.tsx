import { Step, Steps } from "fumadocs-ui/components/steps";
import defaultMdxComponents from "fumadocs-ui/mdx";
import type { MDXComponents } from "mdx/types";
import { Mermaid } from "@/components/mermaid";

// Every page can use these without importing them.
export const getMDXComponents = (components?: MDXComponents) =>
  ({
    ...defaultMdxComponents,
    Mermaid,
    Step,
    Steps,
    ...components
  }) satisfies MDXComponents;

export const useMDXComponents = getMDXComponents;

declare global {
  type MDXProvidedComponents = ReturnType<typeof getMDXComponents>;
}
