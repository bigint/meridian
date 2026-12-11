// A region already in the page is announced reliably; one mounting with its text often isn't.
export const ANNOUNCER = "announcer";

// A second announce before the first lands replaces it rather than racing it.
let waiting: ReturnType<typeof setTimeout> | undefined;

export const announce = (text: string): void => {
  const region = document.getElementById(ANNOUNCER);
  if (!region) return;
  clearTimeout(waiting);
  // Emptied first, so the same words twice in a row are news again.
  region.textContent = "";
  waiting = setTimeout(() => {
    waiting = undefined;
    region.textContent = text;
  }, 60);
};
