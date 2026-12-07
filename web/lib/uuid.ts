export const UUID_SOURCE =
  "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";

const UUID = new RegExp(`^${UUID_SOURCE}$`, "i");
const NIL = "00000000-0000-0000-0000-000000000000";

// The nil UUID, which stored rows hold for no id, is none.
export const asId = (v: string | null | undefined): string | undefined => {
  if (!v || !UUID.test(v)) return undefined;
  const id = v.toLowerCase();
  return id === NIL ? undefined : id;
};

// Last 8 hex digits: a v7 id's head is its time, its tail random.
export const shortId = (id: string): string => id.slice(-8);
