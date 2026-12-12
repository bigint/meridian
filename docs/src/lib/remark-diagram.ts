import { drawDiagram } from "./diagram";

interface Node {
  type: string;
  lang?: string | null;
  value?: string;
  children?: Node[];
  [key: string]: unknown;
}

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
