"use client";

import Link from "next/link";
import { cx } from "@/lib/cx";
import { type Mark, type Tag, tagText } from "./draw";
import { percent, useVars } from "./vars";

const tagAlign = {
  start: "-translate-x-1.5",
  middle: "-translate-x-1/2",
  end: "ms-1.5 -translate-x-full"
};
const listAlign = {
  start: "left-0",
  middle: "left-1/2 -translate-x-1/2",
  end: "right-0"
};

const tagClass =
  "inline-flex items-center rounded-sm bg-accent-soft px-1.25 text-2xs font-medium whitespace-nowrap text-accent-strong";

// One deploy's tag: a link to the deployment when there is one.
const TagLabel = ({ mark, className }: { mark: Mark; className?: string }) => {
  return mark.href ? (
    <Link href={mark.href} className={cx(tagClass, className)}>
      {mark.label}
    </Link>
  ) : (
    <span className={cx(tagClass, className)}>{mark.label}</span>
  );
};

// A deploy's tag above the plot (or a row lower, inside it, when it would
// crowd the one before), centred on its line, or kept inside the plot's
// edges. Deploys too close to tag apart share one, "2 deploys", that lists
// each on hover or focus.
export const DeployTag = ({ tag }: { tag: Tag }) => {
  const ref = useVars<HTMLDivElement>({ "--at": percent(tag.at) });
  const [one] = tag.marks;
  const names = tag.marks.map((m) => m.label).join(", ");
  return (
    <div
      ref={ref}
      className={cx(
        "group absolute left-(--at) z-20 flex",
        tag.lifted ? "top-2.5" : "-top-2.5",
        tagAlign[tag.align]
      )}
    >
      {tag.marks.length === 1 && one ? (
        <TagLabel mark={one} />
      ) : (
        <>
          <button
            type="button"
            className={cx(tagClass, "cursor-default border-0")}
            aria-label={`${tag.marks.length} deploys: ${names}`}
          >
            {tagText(tag.marks)}
          </button>
          <div
            className={cx(
              "absolute top-full hidden pt-1 group-focus-within:flex group-hover:flex",
              listAlign[tag.align]
            )}
          >
            <div className="flex flex-col gap-1 rounded-md border border-line bg-canvas p-1.5 shadow-md">
              {tag.marks.map((m) => (
                <TagLabel key={m.key} mark={m} />
              ))}
            </div>
          </div>
        </>
      )}
    </div>
  );
};
