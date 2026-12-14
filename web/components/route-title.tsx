import { useMatches } from "@tanstack/react-router";
import { useLayoutEffect } from "react";

// A layout effect, so a view's useDocumentTitle (a plain effect) has the last word.
export const RouteTitle = () => {
  const title = useMatches({
    select: (matches) =>
      matches.findLast((match) => match.staticData.title)?.staticData.title
  });
  useLayoutEffect(() => {
    document.title = title ?? "Meridian";
  }, [title]);
  return null;
};
