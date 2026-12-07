// A region already in the page is announced reliably; one mounting with its text often isn't.
const POLITE = "announcer";
const URGENT = "announcer-urgent";

// A second announce before the first lands replaces it rather than racing it.
const waiting = new Map<string, ReturnType<typeof setTimeout>>();

export const announce = (text: string, { urgent = false } = {}): void => {
  const id = urgent ? URGENT : POLITE;
  const region = document.getElementById(id);
  if (!region) return;
  clearTimeout(waiting.get(id));
  // Emptied first, so the same words twice in a row are news again.
  region.textContent = "";
  waiting.set(
    id,
    setTimeout(() => {
      waiting.delete(id);
      region.textContent = text;
    }, 60)
  );
};

export const announcerIds = { polite: POLITE, urgent: URGENT } as const;
