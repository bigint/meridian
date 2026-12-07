import { useEffect, useEffectEvent, useState } from "react";
import { pathWith } from "@/lib/drift";
import { usePathname, useRouter } from "@/lib/navigation";

// Replace, not push, and keep the scroll so focus stays on the control.
export const useFilter = (query: Record<string, string | undefined>) => {
  const router = useRouter();
  const path = usePathname();
  return (changes: Record<string, string | undefined>) => {
    router.replace(pathWith(path, query, changes), { scroll: false });
  };
};

export const useTypedFilter = (
  value: string,
  onChange: (value: string) => void
) => {
  const [text, setText] = useState(value);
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
