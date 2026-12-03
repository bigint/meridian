// What a session's User-Agent says about where it signed in: the kind of
// device, and the browser with its major version and the system it runs on.
export type Device = {
  kind: "phone" | "tablet" | "computer" | "other";
  device: string;
  browser: string;
};

const browsers: [RegExp, string][] = [
  [/Edg(?:e|A|iOS)?\/(\d+)/, "Edge"],
  [/OPR\/(\d+)/, "Opera"],
  [/Firefox\/(\d+)/, "Firefox"],
  [/FxiOS\/(\d+)/, "Firefox"],
  [/CriOS\/(\d+)/, "Chrome"],
  [/Chrome\/(\d+)/, "Chrome"],
  [/Version\/(\d+)[\d.]* (?:Mobile\/\S+ )?Safari\//, "Safari"],
  [/^curl\/(\d+)/, "curl"]
];

function browserOf(agent: string): string | null {
  for (const [pattern, name] of browsers) {
    const match = agent.match(pattern);
    if (match) return `${name} ${match[1]}`;
  }
  return null;
}

// systemOf names the operating system and the device it implies.
function systemOf(agent: string): {
  system: string | null;
  device: string;
  kind: Device["kind"];
} {
  if (/iPhone/.test(agent)) {
    const v = agent.match(/OS (\d+)_/);
    return {
      system: v ? `iOS ${v[1]}` : "iOS",
      device: "iPhone",
      kind: "phone"
    };
  }
  if (/iPad/.test(agent)) {
    const v = agent.match(/OS (\d+)_/);
    return {
      system: v ? `iPadOS ${v[1]}` : "iPadOS",
      device: "iPad",
      kind: "tablet"
    };
  }
  if (/Android/.test(agent)) {
    const v = agent.match(/Android (\d+)/);
    const phone = /Mobile/.test(agent);
    return {
      system: v ? `Android ${v[1]}` : "Android",
      device: phone ? "Android phone" : "Android tablet",
      kind: phone ? "phone" : "tablet"
    };
  }
  if (/CrOS/.test(agent)) {
    return { system: "ChromeOS", device: "Chromebook", kind: "computer" };
  }
  if (/Macintosh|Mac OS X/.test(agent)) {
    return { system: "macOS", device: "Mac", kind: "computer" };
  }
  if (/Windows/.test(agent)) {
    return { system: "Windows", device: "Windows PC", kind: "computer" };
  }
  if (/Linux|X11/.test(agent)) {
    return { system: "Linux", device: "Linux PC", kind: "computer" };
  }
  return { system: null, device: "", kind: "other" };
}

// deviceOf reads a User-Agent. With none, or one it can't read, it says so
// rather than guessing.
export function deviceOf(agent: string | null): Device {
  if (!agent) {
    return {
      kind: "other",
      device: "Unknown device",
      browser: "No browser recorded"
    };
  }
  const browser = browserOf(agent);
  const { system, device, kind } = systemOf(agent);
  const parts = [browser, system].filter(Boolean);
  if (parts.length === 0) {
    // Not a browser: show what it called itself, cut short.
    const name = agent.split(/[\s/]/)[0] || agent;
    return {
      kind: "other",
      device: name.slice(0, 40),
      browser: agent.slice(0, 80)
    };
  }
  return {
    kind,
    device: device || browser || "Unknown device",
    browser: parts.join(" · ")
  };
}
