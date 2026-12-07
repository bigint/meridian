import {
  useLocation,
  useParams,
  useRouter as useTanStackRouter
} from "@tanstack/react-router";
import { useMemo } from "react";

type Move = { scroll?: boolean };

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

// Lowercased as the API writes ids.
export const useIdParam = (): string => {
  const { id = "" } = useParams({ strict: false });
  return id.toLowerCase();
};
