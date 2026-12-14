import { Step, Steps } from "fumadocs-ui/components/steps";
import defaultMdxComponents from "fumadocs-ui/mdx";
import type { MDXComponents } from "mdx/types";
import { Mermaid } from "@/components/mermaid";

// Every page can use these without importing them.
export const useMDXComponents = () =>
  ({
    ...defaultMdxComponents,
    Mermaid,
    Step,
    Steps
  }) satisfies MDXComponents;

declare global {
  type MDXProvidedComponents = ReturnType<typeof useMDXComponents>;
}
