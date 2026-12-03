import { avatarTone, soft, type Tone } from "@/components/ui/tone";
import { crc32 } from "@/lib/crc32";
import { cx } from "@/lib/cx";

// initials returns the first letters of a name's first two words, or the first
// two letters of a single word.
export function initials(name: string): string {
  const words = name.match(/[\p{L}\p{N}]+/gu) ?? [];
  const letters =
    words.length > 1
      ? words
          .slice(0, 2)
          .map((word) => Array.from(word)[0])
          .join("")
      : Array.from(words[0] ?? "")
          .slice(0, 2)
          .join("");
  return letters.toUpperCase() || "?";
}

// tone picks one of five tints; the same name always gets the same one.
export function tone(name: string): number {
  return crc32(name) % 5;
}

// avatarClass is a round tint: a person's, or a drift state's when the avatar
// stands for a problem. A number picks a person's tint, a tone a state's.
export function avatarClass(tint: number | Tone, small = false): string {
  return cx(
    "inline-grid shrink-0 place-items-center rounded-full text-xs font-semibold",
    typeof tint === "number" ? avatarTone[tint] : soft[tint],
    small ? "size-6 icons:size-3.5" : "size-8"
  );
}

// Avatar shows a person's initials on their tint. It is decoration: the name
// is always written beside it.
export function Avatar({ name, small }: { name: string; small?: boolean }) {
  return (
    <span className={avatarClass(tone(name), small)} aria-hidden="true">
      {initials(name)}
    </span>
  );
}
