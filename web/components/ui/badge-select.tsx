"use client";

import { useEffect, useId, useRef, useState } from "react";
import { Icon } from "@/components/icon";
import { badgeClass } from "@/components/ui/badge";
import { cx } from "@/lib/cx";

export type BadgeOption = { value: string; label: string };

// BadgeSelect is a dropdown that wears the mono badge: its button shows the
// current choice, and its options are badges too. It is a button that opens a
// listbox: arrow keys move, Enter or Space chooses, Escape closes, and focus
// returns to the button. id lets a <label htmlFor> point at it; label, the
// same words, names it with the current choice ("Kind: All"), since a label
// alone would hide the choice from a screen reader.
export const BadgeSelect = ({
  id,
  label,
  value,
  options,
  onChange
}: {
  id?: string;
  label?: string;
  value: string;
  options: BadgeOption[];
  onChange: (value: string) => void;
}) => {
  const listId = useId();
  const root = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const selected = Math.max(
    0,
    options.findIndex((o) => o.value === value)
  );

  useEffect(() => {
    if (!open) return;
    list.current?.focus();
    const away = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", away);
    return () => document.removeEventListener("pointerdown", away);
  }, [open]);

  const show = () => {
    setActive(selected);
    setOpen(true);
  };

  const close = () => {
    setOpen(false);
    button.current?.focus();
  };

  const choose = (index: number) => {
    const option = options[index];
    close();
    if (option && option.value !== value) onChange(option.value);
  };

  const onListKey = (event: React.KeyboardEvent) => {
    const last = options.length - 1;
    switch (event.key) {
      case "ArrowDown":
        setActive((i) => Math.min(i + 1, last));
        break;
      case "ArrowUp":
        setActive((i) => Math.max(i - 1, 0));
        break;
      case "Home":
        setActive(0);
        break;
      case "End":
        setActive(last);
        break;
      case "Enter":
      case " ":
        choose(active);
        break;
      case "Escape":
        close();
        break;
      case "Tab":
        setOpen(false);
        return;
      default:
        return;
    }
    event.preventDefault();
  };

  return (
    <div ref={root} className="relative">
      <button
        ref={button}
        id={id}
        type="button"
        aria-label={
          label ? `${label}: ${options[selected]?.label ?? ""}` : undefined
        }
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        onClick={() => (open ? close() : show())}
        onKeyDown={(event) => {
          if (event.key === "ArrowDown" || event.key === "ArrowUp") {
            event.preventDefault();
            show();
          }
        }}
        className={cx(
          badgeClass("mute", true),
          "cursor-pointer border-0 py-1 hover:text-ink aria-expanded:text-ink"
        )}
      >
        {options[selected]?.label}
        <Icon name="chevron" className="size-3 text-ink-faint" />
      </button>
      {open && (
        <div
          ref={list}
          id={listId}
          role="listbox"
          tabIndex={-1}
          aria-activedescendant={`${listId}-${active}`}
          onKeyDown={onListKey}
          className="absolute start-0 top-full z-20 mt-1 flex min-w-full flex-col items-stretch gap-1 rounded-lg border border-line bg-canvas p-1.5 shadow-lg outline-none"
        >
          {options.map((option, index) => (
            // biome-ignore lint/a11y/useKeyWithClickEvents: keys are handled on the listbox, which holds focus
            <div
              key={option.value}
              id={`${listId}-${index}`}
              role="option"
              tabIndex={-1}
              aria-selected={index === selected}
              onClick={() => choose(index)}
              onPointerMove={() => setActive(index)}
              className={cx(
                badgeClass("mute", true),
                "cursor-pointer",
                index === active && "text-ink ring-1 ring-line ring-inset",
                index === selected && "font-medium text-ink"
              )}
            >
              {option.label}
            </div>
          ))}
        </div>
      )}
    </div>
  );
};
