// Icons, the provider marks and the Relay mark, drawn exactly as in the approved design.
import { useId } from "react";

const paths = {
  alert: "M12 3a9 9 0 1 0 .01 0M12 7v6m0 3v.1",
  settings: "M3 6h4m4 0h10M3 12h10m4 0h4M3 18h4m4 0h10M7 6a2 2 0 1 0 4 0 2 2 0 1 0-4 0M13 12a2 2 0 1 0 4 0 2 2 0 1 0-4 0M7 18a2 2 0 1 0 4 0 2 2 0 1 0-4 0",
  pulse: "M2 12h5l3-8 4 16 3-8h5",
  compose: "M15 5H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-9M10 11l9-9 3 3-9 9-4 1z",
  folderPlus: "M3 7a2 2 0 0 1 2-2h5l2 2h8a1 1 0 0 1 1 1v11H3zM12 10v6m-3-3h6",
  back: "M20 12H4m6-6-6 6 6 6",
  pause: "M8 5v14m8-14v14",
  switch: "M8 9l4-4 4 4m-8 6 4 4 4-4",
  pencil: "M4 16 16 4l4 4L8 20l-5 1zM14 6l4 4",
  eye: "M2 12Q12-4 22 12Q12 28 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0",
  folder: "M3 6a2 2 0 0 1 2-2h5l2 3h8a1 1 0 0 1 1 1v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z",
  down: "m6 9 6 6 6-6",
  above: "m6 15 6-6 6 6",
  right: "m9 6 6 6-6 6",
  arrow: "M4 12h16m-6-6 6 6-6 6",
  up: "M12 19V5m-6 6 6-6 6 6",
  plus: "M12 4v16M4 12h16",
  x: "m6 6 12 12M6 18 18 6",
  check: "m4 12 5 5L20 6",
  copy: "M9 9h12v12H9zM15 9V3H3v12h6",
  panel: "M3 4h18v16H3zM9 4v16",
  inspector: "M3 4h18v16H3zM15 4v16",
  focus: "M3 8V4h5m8 0h5v4m0 8v4h-5M8 20H3v-4M8 12h8",
  split: "M3 4h7v16H3zM14 4h7v16h-7z",
  search: "M18 10a7.5 7.5 0 1 1-15 0 7.5 7.5 0 0 1 15 0Zm-2 6 5 5",
  workspace: "M3 4h18v16H3zM7 9l3 3-3 3m6 0h4",
  home: "M3 11 12 3l9 8M5 9.5V21h5v-6h4v6h5V9.5",
  inbox: "M3 13l4-9h10l4 9v6H3zM3 13h5l2 3h4l2-3h5",
  usage: "M4 20V10m5 10V4m6 16v-7m5 7V7",
  auto: "M4 12a8 8 0 0 1 13.7-5.6M20 12a8 8 0 0 1-13.7 5.6M18 2v5h-5M6 22v-5h5",
  warn: "M12 8v5m0 3v.1M12 3 2 20h20z",
  branch: "M6 4v11m0 6a3 3 0 1 0 0-6 3 3 0 1 0 0 6ZM18 9a3 3 0 1 0 0-6 3 3 0 1 0 0 6Zm0 0c0 7-6 3-10 7",
  sun: "M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0ZM12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1",
  moon: "M20 15A9 9 0 0 1 9 3a9 9 0 1 0 11 12Z",
  attach: "m9 13 7-7a3 3 0 0 1 4 4L10 20a5 5 0 0 1-7-7l10-10m-7 13 9-9",
  outside: "M14 4h6v6M20 4l-9 9M10 5H4v15h15v-6",
  file: "M5 3h9l5 5v13H5zM14 3v6h5M9 13h6m-6 4h4",
  delegate: "M3 12h6m0 0c5 0 2-7 8-7h4m-3-3 3 3-3 3M9 12c5 0 2 7 8 7h4m-3-3 3 3-3 3",
  handoff: "M3 7h18l-4-4M21 17H3l4 4",
  restart: "M3 5v6h6M4 11a8 8 0 1 1 2 7",
  clock: "M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM12 7v5l3 2",
  circle: "M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0Zm-13 0 3 3 5-6",
  history: "M4 5v5h5m-5 0a8 8 0 1 1 2 7M12 8v4l3 2",
  mic: "M12 3a3 3 0 0 0-3 3v6a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3ZM5 11a7 7 0 0 0 14 0M12 18v3m-4 0h8",
  pin: "M8 3h8l-1.5 7 4 4.5h-13l4-4.5zM12 14.5V21",
  camera: "M4 8a2 2 0 0 1 2-2h2l1.5-2h5L16 6h2a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2ZM12 16a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7Z",
} as const;

export type IconName = keyof typeof paths;

type SvgProps = { d: string; className?: string; width?: number };

function Svg({ d, className = "icon", width = 1.7 }: SvgProps) {
  return (
    <svg className={className} viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth={width} strokeLinecap="round" strokeLinejoin="round">
      <path d={d} />
    </svg>
  );
}

export function Icon({ name, className, width }: { name: IconName; className?: string; width?: number }) {
  return <Svg d={paths[name]} className={className} width={width} />;
}

// Each provider has its own mark and colour class, in the order the design lists them.
const agents: Record<string, { d: string; className: string; width: number }> = {
  claude: { d: "M12 2v20M2 12h20M7 3.3l10 17.4M3.3 7l17.4 10M3.3 17 20.7 7M7 20.7 17 3.3", className: "agent a", width: 2.4 },
  codex: { d: "M4 3h16l2 3v12l-2 3H4l-2-3V6zM7 8l4 4-4 4m6 0h4", className: "agent b", width: 2 },
  antigravity: { d: "M2 19c6-3 7-15 10-15s4 12 10 15M7 17c3-1 7-1 10 0", className: "agent c", width: 2.5 },
};

export function Agent({ provider }: { provider: string }) {
  const mark = agents[provider];
  return mark ? <Svg d={mark.d} className={mark.className} width={mark.width} /> : <Icon name="workspace" className="agent b" />;
}

// The Relay mark: one ribbon that runs in, loops over itself and runs on.
export function RelayMark() {
  const id = useId();
  return (
    <svg className="mark" viewBox="0 0 64 64" aria-hidden="true">
      <defs>
        <linearGradient id={id} gradientUnits="userSpaceOnUse" x1="6" y1="0" x2="58" y2="0">
          <stop offset="0" stopColor="#ff9a3d" />
          <stop offset=".34" stopColor="#ff4f6d" />
          <stop offset=".68" stopColor="#b45cff" />
          <stop offset="1" stopColor="#4f9dff" />
        </linearGradient>
      </defs>
      <g fill="none" strokeLinecap="round" strokeWidth="10" stroke={`url(#${id})`}>
        <path d="M6 48C20 50 34 46 41 33 48 19 35 6 26 18" />
        <path d="M26 18C17 31 36 50 58 42" />
      </g>
    </svg>
  );
}
