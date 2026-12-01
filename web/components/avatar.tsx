import { crc32 } from "node:zlib"

// initials returns the first letters of a name's first two words, or the first
// two letters of a single word.
export function initials(name: string): string {
  const words = name.match(/[\p{L}\p{N}]+/gu) ?? []
  const letters =
    words.length > 1
      ? words
          .slice(0, 2)
          .map((word) => Array.from(word)[0])
          .join("")
      : Array.from(words[0] ?? "")
          .slice(0, 2)
          .join("")
  return letters.toUpperCase() || "?"
}

// tone picks one of five tints; the same name always gets the same one.
export function tone(name: string): number {
  return crc32(name) % 5
}

// Avatar shows a person's initials on their tint. It is decoration: the name
// is always written beside it.
export function Avatar({ name, small }: { name: string; small?: boolean }) {
  return (
    <span
      className={small ? "avatar avatar--small" : "avatar"}
      data-tone={tone(name)}
      aria-hidden="true"
    >
      {initials(name)}
    </span>
  )
}
