import { useId, useRef, useState } from "react";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { AttachVolumeModal } from "@/components/service/attach-volume-modal";
import { Button } from "@/components/ui/button";
import { usePopover } from "@/lib/use-popover";

const GUTTER = 8;
const GAP = 6;

const item =
  "flex w-full cursor-pointer items-center gap-2 rounded-md border-0 bg-transparent px-2 py-1.5 text-start text-sm text-ink no-underline hover:bg-raised icons:size-4 icons:text-ink-muted";

export const AddMenu = ({ projectId }: { projectId: string }) => {
  const id = useId();
  const opener = useRef<HTMLButtonElement>(null);
  const menu = usePopover<HTMLDivElement>("menu", opener);
  const [attaching, setAttaching] = useState(false);

  // Under the button, its right edge on the button's, kept on screen.
  const place = () => {
    const el = menu.ref.current;
    const at = opener.current?.getBoundingClientRect();
    if (!el || !at) return;
    const width = el.offsetWidth || 208;
    const left = Math.min(
      Math.max(at.right - width, GUTTER),
      window.innerWidth - GUTTER - width
    );
    el.style.setProperty("left", `${Math.round(left)}px`);
    el.style.setProperty("top", `${Math.round(at.bottom + GAP)}px`);
  };

  return (
    <>
      <Button
        ref={opener}
        type="button"
        variant="primary"
        aria-expanded={menu.open}
        aria-controls={id}
        onClick={() => {
          place();
          menu.toggle();
        }}
      >
        <Icon name="plus" /> Add
        <Icon name="chevron" className="size-3.5" />
      </Button>
      <div
        ref={menu.ref}
        id={id}
        popover="manual"
        className="fixed m-0 w-52 origin-top-right overflow-hidden rounded-lg border border-line bg-canvas p-1 shadow-lg"
      >
        <Link
          href={`/projects/${projectId}/new`}
          className={item}
          onClick={() => menu.close()}
        >
          <Icon name="apps" /> Service
        </Link>
        <button
          type="button"
          className={item}
          onClick={() => {
            menu.close();
            setAttaching(true);
          }}
        >
          <Icon name="disk" /> Volume
        </button>
      </div>
      <AttachVolumeModal
        open={attaching}
        onClose={() => setAttaching(false)}
        projectId={projectId}
      />
    </>
  );
};
