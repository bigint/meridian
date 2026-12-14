import { renderMermaidSVG } from "beautiful-mermaid";

// Its SVG asks Google Fonts for Inter; the docs use their own font
// (styles/app.css) and load nothing from Google.
const fontImport = /@import url\([^)]*\);/g;

// Draws Mermaid as SVG with Craft's beautiful-mermaid. It runs at build
// time only, so browsers get the SVG and never the renderer. Every colour
// comes from the page's background and text, so it follows light and dark.
const drawDiagram = (chart: string): string =>
  renderMermaidSVG(chart, {
    bg: "var(--color-fd-background)",
    fg: "var(--color-fd-foreground)",
    font: "Inter",
    padding: 16,
    transparent: true
  }).replace(fontImport, "");

type Node = {
  type: string;
  lang?: string | null;
  value?: string;
  children?: Node[];
  [key: string]: unknown;
};

// Turns each ```mermaid block into <Mermaid svg="…" />, drawn here, so a
// page's code holds the SVG and not the renderer.
export const remarkDiagram = () => (tree: Node) => {
  const walk = (node: Node) => {
    node.children?.forEach((child, i, siblings) => {
      if (child.type === "code" && child.lang === "mermaid") {
        siblings[i] = {
          type: "mdxJsxFlowElement",
          name: "Mermaid",
          attributes: [
            {
              type: "mdxJsxAttribute",
              name: "svg",
              value: drawDiagram(child.value ?? "")
            }
          ],
          children: []
        };
      } else {
        walk(child);
      }
    });
  };
  walk(tree);
};
