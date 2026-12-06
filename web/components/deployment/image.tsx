import { cx } from "@/lib/cx";

// The first hex digits of a digest that are shown, as Docker shows an id.
const SHORT_DIGEST = 12;

// A pinned image, repo:tag@sha256:<64 hex>, as people read it: repo:tag
// and the digest's first hex digits. Any other reference is shown whole.
export const shortImage = (image: string) => {
  const at = image.lastIndexOf("@");
  const digest = image.slice(at + 1);
  if (at < 0 || !/^sha256:[0-9a-f]{64}$/.test(digest)) return image;
  const hex = digest.slice("sha256:".length, "sha256:".length + SHORT_DIGEST);
  return `${image.slice(0, at)}@sha256:${hex}`;
};

// PinnedImage is a deployment's image, short (see shortImage), cut to its
// box, with the whole reference as its tooltip; it takes focus so the
// keyboard gets the tooltip too.
export const PinnedImage = ({
  image,
  className
}: {
  image: string;
  // Layout and size only.
  className?: string;
}) => {
  return (
    <span
      className={cx("block min-w-0 truncate font-mono", className)}
      data-tooltip={image}
      // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the whole reference
      tabIndex={0}
    >
      {shortImage(image)}
    </span>
  );
};
