"use client";

import { useLayoutEffect, useRef, useState } from "react";
import { W } from "./draw";

// useWidth is an element's width in px, kept up to date as it resizes: 600
// (the viewBox's) until it has been measured.
export const useWidth = <T extends HTMLElement>() => {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(W);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const read = () => {
      if (el.clientWidth > 0) setWidth(el.clientWidth);
    };
    read();
    const observer = new ResizeObserver(read);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  return [ref, width] as const;
};
