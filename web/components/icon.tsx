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
  ChevronsUpDown,
  CircleMinus,
  CircleSlash,
  CircleUser,
  CircleX,
  Clock3,
  Container,
  Copy,
  Cpu,
  Database,
  Eye,
  EyeOff,
  FolderGit2,
  FolderPlus,
  Funnel,
  Gauge,
  GitBranch,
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
  Rocket,
  ScrollText,
  Search,
  Server,
  Settings,
  Ship,
  Sun,
  TableProperties,
  Trash2,
  TriangleAlert,
  Wrench,
  X
} from "lucide-react";

const ICONS = {
  board: LayoutGrid,
  map: MapIcon,
  pin: MapPin,
  apps: Box,
  deployments: Rocket,
  servers: Server,
  activity: Activity,
  secrets: KeyRound,
  projects: FolderGit2,
  settings: Settings,
  user: CircleUser,
  search: Search,
  filter: Funnel,
  plus: Plus,
  menu: Menu,
  chevron: ChevronDown,
  switch: ChevronsUpDown,
  previous: ChevronLeft,
  next: ChevronRight,
  collapse: PanelLeftClose,
  expand: PanelLeftOpen,
  sign_out: LogOut,
  spinner: LoaderCircle,
  copy: Copy,
  copied: Check,
  close: X,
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
  in_sync: Check,
  missing: X,
  stray: QuestionMark,
  stale: RadioOff,
  unknown: Minus,
  deploying: ArrowUpRight,
  queued: Clock3,
  cancelled: CircleSlash,
  repo: GitBranch,
  image: Container,
  empty: FolderPlus,
  play: Play,
  pause: Pause,
  link: Link2,
  build: Wrench,
  globe: Globe,
  database: Database,
  chart: ChartColumn,
  table: TableProperties,
  trash: Trash2,
  check: Check,
  off: CircleMinus,
  show: Eye,
  hide: EyeOff
} satisfies Record<string, LucideIcon>;

export type IconName = keyof typeof ICONS | "logo";

const isIconName = (name: string): name is IconName => {
  return name === "logo" || Object.hasOwn(ICONS, name);
};

// Unknown names draw "unknown", so new API states still render.
export const iconOf = (name: string | null | undefined): IconName => {
  return name && isIconName(name) ? name : "unknown";
};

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
