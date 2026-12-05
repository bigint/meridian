// Puts the theme the "theme" cookie chose on <html data-theme> before the
// page paints, so it never flashes the system's first. Without a choice the
// attribute stays off and the system's theme applies. A file, not an inline
// script: the Content Security Policy allows scripts from this origin only.
(() => {
  const theme = document.cookie.match(/(?:^|; )theme=(light|dark)(?:;|$)/);
  if (theme) document.documentElement.dataset.theme = theme[1];
})();
