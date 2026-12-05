"use client";

import { useEffect, useState } from "react";
import { avatarTone, soft, type Tone } from "@/components/ui/tone";
import { crc32 } from "@/lib/crc32";
import { cx } from "@/lib/cx";

// initials returns the first letters of a name's first two words, or the first
// two letters of a single word.
const initials = (name: string): string => {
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
};

// tone picks one of five tints; the same name always gets the same one.
const tone = (name: string): number => {
  return crc32(name) % 5;
};

// avatarClass is a round tint: a person's, or a drift state's when the avatar
// stands for a problem. A number picks a person's tint, a tone a state's.
const avatarClass = (tint: number | Tone, small = false): string => {
  return cx(
    "relative inline-grid shrink-0 place-items-center overflow-hidden rounded-full text-xs font-semibold",
    typeof tint === "number" ? avatarTone[tint] : soft[tint],
    small ? "size-6 icons:size-3.5" : "size-8"
  );
};

// gravatarUrl is the Gravatar image for an email address: the SHA-256 of the
// trimmed, lowercased address. d=404 makes an address with no Gravatar fail,
// so the initials stay. crypto.subtle exists only in a secure context; without
// it there is no URL and the initials stay too.
const gravatarUrl = async (email: string): Promise<string | null> => {
  if (!globalThis.crypto?.subtle) return null;
  const bytes = new TextEncoder().encode(email.trim().toLowerCase());
  const digest = await crypto.subtle.digest("SHA-256", bytes);
  const hash = Array.from(new Uint8Array(digest), (b) =>
    b.toString(16).padStart(2, "0")
  ).join("");
  return `https://gravatar.com/avatar/${hash}?s=80&d=404`;
};

// useGravatar is the Gravatar URL for an email, once hashed, or null.
const useGravatar = (email?: string): string | null => {
  const [url, setUrl] = useState<string | null>(null);
  useEffect(() => {
    setUrl(null);
    if (!email) return;
    let live = true;
    gravatarUrl(email).then((next) => {
      if (live) setUrl(next);
    });
    return () => {
      live = false;
    };
  }, [email]);
  return url;
};

// Avatar shows a person's initials on their tint, and their Gravatar over the
// initials when an email is given and it has one. It is decoration: the name
// is always written beside it.
export const Avatar = ({
  name,
  email,
  small
}: {
  name: string;
  email?: string;
  small?: boolean;
}) => {
  const url = useGravatar(email);
  const [failed, setFailed] = useState<string | null>(null);
  return (
    <span className={avatarClass(tone(name), small)} aria-hidden="true">
      {initials(name)}
      {url && failed !== url && (
        // biome-ignore lint/performance/noImgElement: a 32px picture from Gravatar needs no optimizer round trip
        // biome-ignore lint/a11y/noNoninteractiveElementInteractions: onError drops a missing Gravatar, it is not an interaction
        <img
          src={url}
          alt=""
          referrerPolicy="no-referrer"
          className="absolute inset-0 size-full object-cover"
          onError={() => setFailed(url)}
        />
      )}
    </span>
  );
};
