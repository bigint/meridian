import {
  Activity,
  ArrowDown,
  ArrowLeftRight,
  ArrowUp,
  ArrowUpRight,
  Bell,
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
  Database,
  ExternalLink,
  Eye,
  EyeOff,
  FolderGit2,
  FolderPlus,
  Funnel,
  GitBranch,
  Globe,
  HardDrive,
  History,
  Info,
  LayoutGrid,
  Link2,
  LoaderCircle,
  LogOut,
  type LucideIcon,
  Mail,
  Map as MapIcon,
  MapPin,
  Menu,
  Minus,
  Monitor,
  Moon,
  Pause,
  Pencil,
  Play,
  Plus,
  QuestionMark,
  RadioOff,
  Rocket,
  ScrollText,
  Search,
  Server,
  Settings,
  Sun,
  Trash2,
  TriangleAlert,
  Users,
  Wrench,
  X,
  ZoomIn,
  ZoomOut
} from "lucide-react";

const ICONS = {
  board: LayoutGrid,
  map: MapIcon,
  pin: MapPin,
  mail: Mail,
  bell: Bell,
  apps: Box,
  deployments: Rocket,
  servers: Server,
  activity: Activity,
  projects: FolderGit2,
  settings: Settings,
  user: CircleUser,
  users: Users,
  audit: History,
  search: Search,
  filter: Funnel,
  plus: Plus,
  menu: Menu,
  chevron: ChevronDown,
  switch: ChevronsUpDown,
  previous: ChevronLeft,
  next: ChevronRight,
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
  disk: HardDrive,
  download: ArrowDown,
  upload: ArrowUp,
  git_host: FolderGit2,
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
  trash: Trash2,
  check: Check,
  off: CircleMinus,
  show: Eye,
  hide: EyeOff,
  "zoom-in": ZoomIn,
  "zoom-out": ZoomOut,
  external: ExternalLink,
  pencil: Pencil
} satisfies Record<string, LucideIcon>;

export type IconName = keyof typeof ICONS | "logo";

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
