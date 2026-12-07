import { cx } from "@/lib/cx";

const SHORT_DIGEST = 12;

export const shortImage = (image: string) => {
  const at = image.lastIndexOf("@");
  const digest = image.slice(at + 1);
  if (at < 0 || !/^sha256:[0-9a-f]{64}$/.test(digest)) return image;
  const hex = digest.slice("sha256:".length, "sha256:".length + SHORT_DIGEST);
  return `${image.slice(0, at)}@sha256:${hex}`;
};

// Takes focus so the keyboard gets the tooltip too.
export const PinnedImage = ({
  image,
  className
}: {
  image: string;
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
