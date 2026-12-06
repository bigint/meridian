import { notFound, useParams } from "@/lib/navigation";
import { asId } from "@/lib/uuid";

// idParam reads a route's $id: a page whose ID is not a UUID is not found,
// without asking the API.
const idParam = (raw: string | string[] | undefined): string => {
  const id = asId(Array.isArray(raw) ? raw[0] : raw);
  if (id === undefined) return notFound();
  return id;
};

// useIdParam is the page's $id, as idParam reads it.
export const useIdParam = (): string => {
  return idParam(useParams<{ id: string }>().id);
};
