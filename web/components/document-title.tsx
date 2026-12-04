"use client";

import { useDocumentTitle } from "@/lib/use-document-title";

// DocumentTitle names the tab from a server component that has no metadata
// of its own (a not-found page). Views call useDocumentTitle instead.
export const DocumentTitle = ({ title }: { title: string }) => {
  useDocumentTitle(title);
  return null;
};
