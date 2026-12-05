import { useRouter } from "@tanstack/react-router";

type LinkProps = Omit<React.ComponentProps<"a">, "href"> & { href: string };

// Link is a link to a page of the app, a path with its query. A plain click
// moves there without a page load; a click with a modifier key, or on a link
// to another site, a new tab or a download, is the browser's, as is a click
// something else already handled (UnsavedGuard asking first).
export const Link = ({ href, onClick, ...props }: LinkProps) => {
  const router = useRouter();
  return (
    <a
      {...props}
      href={href}
      onClick={(event) => {
        onClick?.(event);
        if (
          event.defaultPrevented ||
          event.button !== 0 ||
          event.metaKey ||
          event.ctrlKey ||
          event.shiftKey ||
          event.altKey ||
          (props.target && props.target !== "_self") ||
          props.download !== undefined
        )
          return;
        const url = new URL(href, window.location.href);
        if (url.origin !== window.location.origin) return;
        event.preventDefault();
        void router.navigate({ href: url.pathname + url.search + url.hash });
      }}
    />
  );
};
