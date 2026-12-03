"use client";

import { type QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { makeQueryClient } from "@/lib/api/query-client";

let browserClient: QueryClient | undefined;

// The browser keeps one query client for the life of the tab, so a page
// opened again shows what it had while it asks for news. A server render
// gets its own, which fetches nothing: every read happens in the browser.
const queryClient = (): QueryClient => {
  if (typeof window === "undefined") return makeQueryClient();
  browserClient ??= makeQueryClient();
  return browserClient;
};

export const Providers = ({ children }: { children: React.ReactNode }) => {
  return (
    <QueryClientProvider client={queryClient()}>{children}</QueryClientProvider>
  );
};
