import { countryName } from "@/lib/country";
import { cx } from "@/lib/cx";

// Flagpack's flags (flagpack-core), one per ISO 3166-1 alpha-2 code, in
// their medium cut, drawn small. Each is a file of its own in assets/, never
// inlined: the bundle holds only their names, and a page fetches the flags
// it shows.
const DIR = "/node_modules/flagpack-core/lib/flags/m/";
const FILES = import.meta.glob<string>(
  [
    "/node_modules/flagpack-core/lib/flags/m/[A-Z][A-Z].svg",
    "/node_modules/flagpack-core/lib/flags/m/GB-UKM.svg"
  ],
  { eager: true, query: "?no-inline", import: "default" }
);

// Codes Flagpack files under another name: the United Kingdom's is GB-UKM.
const FILE_OF: Record<string, string> = { GB: "GB-UKM", UK: "GB-UKM" };

// A country's flag, as Flagpack draws it: 4:3, rounded, with a fine edge
// and a light from the top. Nothing for a code with no flag (Cloudflare's
// "XX" and "T1"). Its name is a tooltip; the words beside it say the rest,
// so screen readers skip it unless label says otherwise.
export const Flag = ({
  code,
  label = false,
  className
}: {
  code: string;
  // Read the country's name out: for a flag with no words beside it.
  label?: boolean;
  className?: string;
}) => {
  const upper = code.toUpperCase();
  const src = FILES[`${DIR}${FILE_OF[upper] ?? upper}.svg`];
  if (!src) return null;
  const name = countryName(upper === "UK" ? "GB" : upper);
  return (
    <span
      title={name}
      className={cx(
        "relative inline-block h-3 w-4 shrink-0 overflow-hidden rounded-[2px] align-[-0.125em]",
        "after:pointer-events-none after:absolute after:inset-0 after:rounded-[inherit] after:bg-linear-to-b after:from-white/60 after:to-black/30 after:mix-blend-overlay after:ring-1 after:ring-black/50 after:ring-inset",
        className
      )}
    >
      {/* biome-ignore lint/performance/noImgElement: a 16px SVG from assets/ needs no optimizer */}
      <img
        src={src}
        alt={label ? name : ""}
        className="block size-full"
        decoding="async"
        loading="lazy"
      />
    </span>
  );
};
