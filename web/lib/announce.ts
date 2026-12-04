// The page's live regions (components/announcer.tsx, in the root layout):
// what is written into one is read once by screen readers, the polite one
// when the reader is free, the urgent one at once. Regions that are already
// in the page are announced reliably; one that mounts with its text often
// isn't, which is why a change says what it did through here.
const POLITE = "announcer";
const URGENT = "announcer-urgent";

// The words each region is about to take: a second announce before the
// first lands replaces it rather than racing it.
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
