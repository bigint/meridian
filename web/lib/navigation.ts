import {
  useLocation,
  useParams,
  useRouter as useTanStackRouter
} from "@tanstack/react-router";
import { useMemo } from "react";

// The few navigation hooks the views use.
// An href is a path with its query, as a link's: the router takes it whole.

// scroll: false keeps the page where it is, as a filter that changes the
// query wants; by default a move starts at the top.
type Move = { scroll?: boolean };

// useRouter moves to another page of the app without a page load.
export const useRouter = () => {
  const router = useTanStackRouter();
  return useMemo(
    () => ({
      push: (href: string, move?: Move) => {
        void router.navigate({ href, resetScroll: move?.scroll ?? true });
      },
      replace: (href: string, move?: Move) => {
        void router.navigate({
          href,
          replace: true,
          resetScroll: move?.scroll ?? true
        });
      }
    }),
    [router]
  );
};

// usePathname is the path of the page on screen, without its query.
export const usePathname = (): string => {
  return useLocation({ select: (location) => location.pathname });
};

// useSearchParams is the page's query, as the browser would parse it.
export const useSearchParams = (): URLSearchParams => {
  const search = useLocation({ select: (location) => location.searchStr });
  return useMemo(() => new URLSearchParams(search), [search]);
};

// useIdParam is the page's $id, lowercased as the API writes ids.
export const useIdParam = (): string => {
  const { id = "" } = useParams({ strict: false });
  return id.toLowerCase();
};
