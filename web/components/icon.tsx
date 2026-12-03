import {
  Activity,
  ArrowDown,
  ArrowLeftRight,
  ArrowUp,
  ArrowUpRight,
  Box,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CircleX,
  Container,
  Copy,
  Cpu,
  FolderGit2,
  FolderPlus,
  Gauge,
  GitBranch,
  GitCompareArrows,
  HardDrive,
  Info,
  KeyRound,
  LayoutGrid,
  LogOut,
  type LucideIcon,
  Map as MapIcon,
  MemoryStick,
  Menu,
  Minus,
  Monitor,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Plus,
  QuestionMark,
  RadioOff,
  RadioTower,
  ScrollText,
  Search,
  Server,
  Settings,
  Ship,
  Sun,
  TriangleAlert,
  Waypoints,
  X
} from "lucide-react";

// Icons are Lucide's. Pages name them by meaning; this maps meaning to Lucide.
const ICONS = {
  board: LayoutGrid,
  map: MapIcon,
  apps: Box,
  servers: Server,
  activity: Activity,
  agents: RadioTower,
  tunnels: Waypoints,
  secrets: KeyRound,
  projects: FolderGit2,
  settings: Settings,
  search: Search,
  plus: Plus,
  menu: Menu,
  chevron: ChevronDown,
  previous: ChevronLeft,
  next: ChevronRight,
  collapse: PanelLeftClose,
  expand: PanelLeftOpen,
  sign_out: LogOut,
  copy: Copy,
  copied: Check,
  info: Info,
  warn: TriangleAlert,
  bad: CircleX,
  system: Monitor,
  light: Sun,
  dark: Moon,
  cpu: Cpu,
  memory: MemoryStick,
  load: Gauge,
  disk: HardDrive,
  download: ArrowDown,
  upload: ArrowUp,
  git_host: FolderGit2,
  kaji: Ship,
  logs: ScrollText,
  traffic: ArrowLeftRight,
  // Drift states, and a deploy going out.
  in_sync: Check,
  drifted: GitCompareArrows,
  missing: X,
  stray: QuestionMark,
  stale: RadioOff,
  unknown: Minus,
  deploying: ArrowUpRight,
  // Where a new service comes from.
  repo: GitBranch,
  image: Container,
  empty: FolderPlus,
  // A project Meridian can't read from its Git host.
  unsynced: FolderGit2
} satisfies Record<string, LucideIcon>;

export type IconName = keyof typeof ICONS | "logo";

// Lucide's own defaults: 24px viewBox, currentColor, round caps and joins.
// 16px unless the surrounding CSS sizes it or a size is given.
export function Icon({
  name,
  className,
  size = 16
}: {
  name: IconName;
  className?: string;
  size?: number;
}) {
  if (name === "logo") return <Logo className={className} size={size} />;
  const Glyph = ICONS[name];
  return (
    <Glyph
      className={className}
      width={size}
      height={size}
      strokeWidth={1.75}
      aria-hidden="true"
    />
  );
}

// Meridian's own mark: a globe with one meridian drawn on it.
function Logo({ className, size }: { className?: string; size: number }) {
  return (
    <svg
      className={className}
      viewBox="0 0 24 24"
      width={size}
      height={size}
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="8.5" />
      <ellipse cx="12" cy="12" rx="3.6" ry="8.5" />
    </svg>
  );
}
