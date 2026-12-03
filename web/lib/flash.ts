import { truncate } from "@/lib/text";

// The longest a notice or an alert is kept, in characters.
const flashLength = 500;

// A notice or an alert for one page: path is the pathname that shows it.
// seen turns true once that page is on screen, so leaving it drops the
// notice and coming back doesn't show it again.
type Flash = {
  id: string;
  notice?: string;
  alert?: string;
  path: string;
  seen: boolean;
};

let current: Flash | null = null;
const listeners = new Set<() => void>();

const change = (next: Flash | null) => {
  current = next;
  for (const listener of listeners) listener();
};

// setFlash leaves a notice or an alert for the page at path, or for this one.
// Call it before router.push to show it on the page the push opens.
export const setFlash = (
  message: { notice?: string; alert?: string },
  path?: string
): void => {
  const notice = message.notice && truncate(message.notice, flashLength);
  const alert = message.alert && truncate(message.alert, flashLength);
  if (!notice && !alert) return;
  const here = location.pathname;
  const target = path ?? here;
  change({
    id: crypto.randomUUID(),
    notice: notice || undefined,
    alert: alert || undefined,
    path: target,
    seen: target === here
  });
};

export const subscribeFlash = (listener: () => void): (() => void) => {
  listeners.add(listener);
  return () => listeners.delete(listener);
};

export const currentFlash = (): Flash | null => {
  return current;
};

// flashArrived is called each time a page is on screen at pathname. A notice
// for it is now seen; one already seen elsewhere is dropped.
export const flashArrived = (pathname: string): void => {
  if (!current) return;
  if (current.path === pathname) {
    if (!current.seen) change({ ...current, seen: true });
  } else if (current.seen) {
    change(null);
  }
};
