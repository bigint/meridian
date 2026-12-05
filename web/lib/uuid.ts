// Meridian's ids are UUIDs (v7): the pattern of one, for names that embed
// one, such as a service's svc-<id>.
export const UUID_SOURCE =
  "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";

const UUID = new RegExp(`^${UUID_SOURCE}$`, "i");
const NIL = "00000000-0000-0000-0000-000000000000";

// asId is `v` as an id when it reads as a UUID, lowercased; else undefined.
// The nil UUID, which a stored row holds for no id, is none.
export const asId = (v: string | null | undefined): string | undefined => {
  if (!v || !UUID.test(v)) return undefined;
  const id = v.toLowerCase();
  return id === NIL ? undefined : id;
};

// shortId is how a page names an id in passing: its last 8 hex digits. A v7
// id leads with its time, so its head is shared by ids made close together;
// its tail is random.
export const shortId = (id: string): string => id.slice(-8);
