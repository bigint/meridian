import { notFound, useParams } from "next/navigation";

// idParam reads a route's [id]: a page whose ID is not all digits is not
// found, without asking the API.
const idParam = (raw: string | string[] | undefined): number => {
  const text = Array.isArray(raw) ? raw[0] : raw;
  const id = text !== undefined && /^\d+$/.test(text) ? Number(text) : NaN;
  if (!Number.isSafeInteger(id)) notFound();
  return id;
};

// useIdParam is the page's [id], as idParam reads it.
export const useIdParam = (): number => {
  return idParam(useParams<{ id: string }>().id);
};
