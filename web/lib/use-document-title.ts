"use client";

import { useEffect } from "react";

// titleOf is a tab's title from the most specific part out, Meridian last:
// titleOf("api", "Service") is "api · Service · Meridian". Missing parts are
// left out.
export const titleOf = (...parts: (string | null | undefined)[]): string => {
  return [...parts.filter(Boolean), "Meridian"].join(" · ");
};

// useDocumentTitle names the tab after what the page shows once the browser
// has read it ("api · Service · Meridian"); until then the page's metadata
// title stands. Page metadata can't name a record: the server never reads
// the API. Leaving, it puts the metadata title back, unless the next page
// has already set its own.
export const useDocumentTitle = (title: string | null | undefined): void => {
  useEffect(() => {
    if (!title) return;
    const before = document.title;
    document.title = title;
    return () => {
      if (document.title === title) document.title = before;
    };
  }, [title]);
};
