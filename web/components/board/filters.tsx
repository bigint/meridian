import { useEffect, useEffectEvent, useState } from "react";
import { pathWith } from "@/lib/drift";
import { usePathname, useRouter } from "@/lib/navigation";

// useFilter changes the page's query the way every filter bar does: it
// replaces the URL (no history entry per keystroke or pick) and keeps the
// scroll, so focus stays on the control. A filter change goes back to the
// first page.
export const useFilter = (query: Record<string, string | undefined>) => {
  const router = useRouter();
  const path = usePathname();
  return (changes: Record<string, string | undefined>) => {
    router.replace(pathWith(path, query, { ...changes, page: undefined }), {
      scroll: false
    });
  };
};

// useTypedFilter is a filter box's text, applied as you type: a moment
// after the last key, so the URL isn't replaced on every letter. A change
// from elsewhere (Clear, a link, Back) shows in the box; the box's own
// change landing in the URL leaves what was typed since alone.
export const useTypedFilter = (
  value: string,
  onChange: (value: string) => void
) => {
  const [text, setText] = useState(value);
  // The value last seen, and the last one the box applied itself.
  const [seen, setSeen] = useState(value);
  const [applied, setApplied] = useState(value);
  if (value !== seen) {
    setSeen(value);
    if (value !== applied) {
      setApplied(value);
      setText(value);
    }
  }
  const apply = useEffectEvent((wanted: string) => {
    setApplied(wanted);
    onChange(wanted);
  });
  useEffect(() => {
    const wanted = text.trim();
    if (wanted === value.trim()) return;
    const timer = setTimeout(() => apply(wanted), 200);
    return () => clearTimeout(timer);
  }, [text, value]);
  return [text, setText] as const;
};
