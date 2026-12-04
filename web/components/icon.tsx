import {
  Activity,
  ArrowDown,
  ArrowLeftRight,
  ArrowUp,
  ArrowUpRight,
  Box,
  ChartColumn,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CircleMinus,
  CircleSlash,
  CircleUser,
  CircleX,
  Clock3,
  Container,
  Copy,
  Cpu,
  Database,
  ExternalLink,
  FolderGit2,
  FolderPlus,
  Funnel,
  Gauge,
  GitBranch,
  GitCompareArrows,
  Globe,
  HardDrive,
  Info,
  KeyRound,
  LayoutGrid,
  Link2,
  LoaderCircle,
  LogOut,
  type LucideIcon,
  Map as MapIcon,
  MapPin,
  MemoryStick,
  Menu,
  Minus,
  Monitor,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Pause,
  Play,
  Plus,
  QuestionMark,
  RadioOff,
  RadioTower,
  ScrollText,
  Search,
  Server,
  Settings,
  ShieldCheck,
  Ship,
  SquareTerminal,
  Sun,
  TableProperties,
  Trash2,
  TriangleAlert,
  Wrench,
  X
} from "lucide-react";

// Icons are Lucide's. Pages name them by meaning; this maps meaning to Lucide.
const ICONS = {
  board: LayoutGrid,
  map: MapIcon,
  pin: MapPin,
  apps: Box,
  servers: Server,
  activity: Activity,
  agents: RadioTower,
  secrets: KeyRound,
  projects: FolderGit2,
  settings: Settings,
  user: CircleUser,
  search: Search,
  filter: Funnel,
  plus: Plus,
  menu: Menu,
  chevron: ChevronDown,
  previous: ChevronLeft,
  next: ChevronRight,
  collapse: PanelLeftClose,
  expand: PanelLeftOpen,
  sign_out: LogOut,
  spinner: LoaderCircle,
  copy: Copy,
  copied: Check,
  close: X,
  external: ExternalLink,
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
  integration: Ship,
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
  // Deployment states beyond the drift ones (lib/states.ts).
  queued: Clock3,
  cancelled: CircleSlash,
  // Where a new service comes from.
  repo: GitBranch,
  image: Container,
  empty: FolderPlus,
  // The explorer's.
  terminal: SquareTerminal,
  play: Play,
  pause: Pause,
  link: Link2,
  build: Wrench,
  globe: Globe,
  database: Database,
  chart: ChartColumn,
  table: TableProperties,
  shield: ShieldCheck,
  // Settings states.
  trash: Trash2,
  check: Check,
  off: CircleMinus
} satisfies Record<string, LucideIcon>;

export type IconName = keyof typeof ICONS | "logo";

// isIconName says whether a string from elsewhere (an API state, say) names
// an icon, so it can be used as one without a cast.
const isIconName = (name: string): name is IconName => {
  return name === "logo" || Object.hasOwn(ICONS, name);
};

// iconOf is the icon a string names, or fallback when it names none: a state
// the API added before the app knew it still draws.
export const iconOf = (
  name: string | null | undefined,
  fallback: IconName = "unknown"
): IconName => {
  return name && isIconName(name) ? name : fallback;
};

// Lucide's own defaults: 24px viewBox, currentColor, round caps and joins.
// 16px unless the surrounding CSS sizes it or a size is given. A name it
// doesn't know draws nothing rather than throwing.
export const Icon = ({
  name,
  className,
  size = 16
}: {
  name: IconName;
  className?: string;
  size?: number;
}) => {
  if (name === "logo") return <Logo className={className} size={size} />;
  const Glyph: LucideIcon | undefined = ICONS[name];
  if (!Glyph) return null;
  return (
    <Glyph
      className={className}
      width={size}
      height={size}
      strokeWidth={1.75}
      aria-hidden="true"
    />
  );
};

// Meridian's own mark: a globe with one meridian drawn on it.
const Logo = ({ className, size }: { className?: string; size: number }) => {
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
};
