// SkipLink is the first stop on every page for the keyboard: it jumps past
// the top bar and the sidebar to the page itself (main#main). It shows only
// while it has focus.
export const SkipLink = () => {
  return (
    <a
      href="#main"
      className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-canvas focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-ink focus:shadow-lg"
    >
      Skip to content
    </a>
  );
};
