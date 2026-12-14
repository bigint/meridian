import {
  useLocation,
  useParams,
  useRouter as useTanStackRouter
} from "@tanstack/react-router";
import { useMemo } from "react";

type Move = {
  scroll?: boolean;
};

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

export const usePathname = (): string => {
  return useLocation({ select: (location) => location.pathname });
};

export const useSearchParams = (): URLSearchParams => {
  const search = useLocation({ select: (location) => location.searchStr });
  return useMemo(() => new URLSearchParams(search), [search]);
};

// Edits the query in place, outside the router; TanStack's history hears it.
export const writeSearch = (
  edit: (params: URLSearchParams) => void,
  push = false
): void => {
  const params = new URLSearchParams(window.location.search);
  edit(params);
  const search = params.toString();
  const url = `${window.location.pathname}${search ? `?${search}` : ""}${window.location.hash}`;
  if (push) window.history.pushState(null, "", url);
  else window.history.replaceState(null, "", url);
};

// Lowercased as the API writes ids.
export const useIdParam = (): string => {
  const { id = "" } = useParams({ strict: false });
  return id.toLowerCase();
};

// A project's Services tab, the canvas, which takes the rest of the window:
// the project's tabs move into the top bar.
export const isCanvasPath = (pathname: string): boolean =>
  /^\/projects\/(?!new\/?$)[^/]+\/?$/i.test(pathname);
