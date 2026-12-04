"use client";

import { usePathname, useRouter } from "next/navigation";
import { useEffect, useEffectEvent, useState } from "react";
import { Field } from "@/components/ui/field";
import { pathWith } from "@/lib/drift";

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

// A text filter with its label, applied as you type (useTypedFilter).
export const TextFilter = ({
  id,
  label,
  value,
  placeholder,
  onChange
}: {
  id: string;
  label: string;
  value: string;
  placeholder?: string;
  onChange: (value: string) => void;
}) => {
  const [text, setText] = useTypedFilter(value, onChange);
  return (
    <Field label={label} name={id}>
      <input
        type="search"
        id={id}
        name={id}
        value={text}
        onChange={(e) => setText(e.currentTarget.value)}
        placeholder={placeholder}
      />
    </Field>
  );
};

// A select filter that applies as soon as it changes.
export const SelectFilter = ({
  id,
  label,
  value,
  all = "All",
  options,
  onChange
}: {
  id: string;
  label: string;
  value: string;
  // The first option, for no filter.
  all?: string;
  options: { value: string; label: string }[];
  onChange: (value: string) => void;
}) => {
  return (
    <Field label={label} name={id}>
      <select
        id={id}
        name={id}
        value={value}
        onChange={(e) => onChange(e.currentTarget.value)}
      >
        <option value="">{all}</option>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </Field>
  );
};
