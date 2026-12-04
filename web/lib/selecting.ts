// Whether the reader is selecting text: a click that ends a selection is a
// copy, not a request to open the line.
export const selecting = (): boolean =>
  (window.getSelection()?.toString() ?? "") !== "";
