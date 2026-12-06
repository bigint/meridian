import { useMatches } from "@tanstack/react-router";
import { useLayoutEffect } from "react";

// RouteTitle names the tab after the page's route (its staticData.title),
// the most specific route that has one. A layout effect: those all run before
// any plain effect, so a view's useDocumentTitle still has the last word once
// it has read its record, and puts this title back when it goes.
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
