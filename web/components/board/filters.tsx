import { useEffect, useEffectEvent, useState } from "react";
import { usePathname, useRouter } from "@/lib/navigation";

// Built as a string, so a query can never pick the link's host.
const pathWith = (
  path: string,
  query: Record<string, string | undefined>,
  changes: Record<string, string | undefined>
): string => {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries({ ...query, ...changes })) {
    if (value !== undefined && value !== "") params.set(key, value);
  }
  const search = params.toString();
  return `${path}${search ? `?${search}` : ""}`;
};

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
