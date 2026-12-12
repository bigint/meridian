import { renderMermaidSVG } from "beautiful-mermaid";

// Its SVG asks Google Fonts for Inter; the docs use their own font
// (styles/app.css) and load nothing from Google.
const fontImport = /@import url\([^)]*\);/g;

// Draws Mermaid as SVG with Craft's beautiful-mermaid. It runs at build
// time only, so browsers get the SVG and never the renderer. Every colour
// comes from the page's background and text, so it follows light and dark.
export const drawDiagram = (chart: string): string =>
  renderMermaidSVG(chart, {
    bg: "var(--color-fd-background)",
    fg: "var(--color-fd-foreground)",
    font: "Inter",
    padding: 16,
    transparent: true
  }).replace(fontImport, "");
