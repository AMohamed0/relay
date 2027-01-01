// The demo's command screens: what a provider's own program would show for a
// command only it has, and what comes of a click on it.
type Span = { text: string; tone?: string; strong?: boolean; dim?: boolean; at?: boolean };
type Choice = { label: string; note?: string; at?: boolean; current?: boolean; check?: string; number?: number; letter?: string; group?: string };
type Page = {
  id: string; title?: string; lead?: Span[][]; text?: Span[][]; tabs?: { label: string; on?: boolean }[]; options?: Choice[];
  above?: boolean; below?: boolean; search?: string; query?: string; input?: { label?: string; value?: string }; keys?: { name: string; label: string }[]; plain?: boolean;
};
export type Panel = { command: string; waiting?: boolean; note?: string; page?: Page };
export type Press = { kind: string; page: string; name?: string; text?: string; enter?: boolean };
// A screen's answer to a click: the next page, or what it says as it closes.
export type Turn = { page?: Page; said?: string };
export type Screen = { first: Page; press: (page: Page, press: Press) => Turn };

const select = [{ name: "enter", label: "Select" }, { name: "esc", label: "Back" }];
const dim = (text: string): Span[] => [{ text, dim: true }];

const settings: Record<string, Choice[]> = {
  Appearance: [
    { label: "Theme", note: "Automatic · Choose a syntax color palette with a live preview", at: true },
    { label: "Effects", note: "Configure · Configure animations and composer effects" },
    { label: "Tips", note: "Show helpful shortcuts and suggestions", check: "on" },
    { label: "Status line colors", note: "Use theme colors for the model, branch, and other status line details", check: "on" },
    { label: "Status line display", note: "Configure · Choose and reorder the information below the composer" },
  ],
  Notifications: [
    { label: "Desktop notifications", note: "Tell when a turn ends or something needs approval", check: "on", at: true },
    { label: "Sound", note: "Play a sound with each notification", check: "off" },
  ],
  Input: [
    { label: "Vim mode", note: "Start the composer in Vim's normal mode", check: "off", at: true },
    { label: "Paste preview", note: "Fold a long paste into one line", check: "on" },
  ],
};

function config(tab: string, query: string | null, options = settings[tab]): Page {
  const all = query ? Object.values(settings).flat().filter((one) => one.label.toLowerCase().includes(query.toLowerCase())) : options;
  return {
    id: "config:" + tab + ":" + query + ":" + all.map((one) => one.label + one.check).join(), title: "Configuration", lead: [dim("Changes save automatically")],
    tabs: Object.keys(settings).map((label) => ({ label, on: label === tab })), options: all.map((one, i) => ({ ...one, at: query ? i === 0 : one.at })),
    ...(query !== null && { search: "Type to search settings", query }),
    ...(query && !all.length && { text: [dim("No matching settings")] }),
    keys: [...(query === null ? [{ name: "/", label: "Search" }] : []), { name: "enter", label: "Open" }, { name: "esc", label: query === null ? "Close" : "Clear search" }],
  };
}

const themes = ["base16-ocean-dark", "catppuccin-mocha", "dracula", "github", "nord", "one-half-dark"];
function theme(at: number): Page {
  const code: Span[][] = [
    [{ text: "31   ", dim: true }, { text: "fn ", tone: "blue" }, { text: "summarize(users: &[User]) -> " }, { text: "String", tone: "yellow" }, { text: " {" }],
    [{ text: "32 - ", tone: "red" }, { text: "    let active = users.iter().filter(|u| u.is_active);", tone: "red" }],
    [{ text: "32 + ", tone: "green" }, { text: "    let active = users.iter().filter(|u| u.is_active).count();", tone: "green" }],
    [{ text: "33   ", dim: true }, { text: "    let names", tone: "blue" }, { text: ": Vec<&str> = users.iter().map(User::name).collect();" }],
    [{ text: "34 + ", tone: "green" }, { text: "    format!(\"{active} active users\")", tone: "green" }],
    [{ text: "35   ", dim: true }, { text: "}" }],
  ];
  return {
    id: "theme", title: "Select Syntax Theme", plain: true, search: "Type to filter themes...",
    text: [dim("Move up/down to live preview themes"), [{ text: "" }], ...themes.map((name, i) => [{ text: ((i === at ? "› " : "  ") + name).padEnd(30), at: i === at, strong: i === at }, ...code[i]])],
    keys: [{ name: "up", label: "Up" }, { name: "down", label: "Down" }, ...select],
  };
}

export const screens: Record<string, Screen> = {
  permissions: {
    first: {
      id: "permissions", title: "Update Model Permissions", keys: select, options: [
        { label: "Ask for approval", note: "Codex can read and edit files in the current workspace, and run commands. Approval is required to access the internet or edit other files.", current: true, at: true },
        { label: "Approve for me", note: "Same workspace access, and only asks for actions detected as potentially unsafe." },
        { label: "Full Access", note: "Codex can edit files outside this workspace and access the internet without asking for approval." },
      ],
    },
    press: (_page, press) => ({ said: press.kind === "pick" ? "Permissions updated to " + press.name : "" }),
  },
  hooks: {
    first: {
      id: "hooks", title: "Hooks", lead: [dim("4 hooks configured")], keys: select, options: [
        { label: "PreToolUse", note: "Before tool execution", group: "Around a tool", number: 1, at: true },
        { label: "PostToolUse", note: "After tool execution", group: "Around a tool", number: 2 },
        { label: "SessionStart", note: "When a new session is started", group: "Around a session", number: 3 },
        { label: "SessionEnd", note: "When a session is ending", group: "Around a session", number: 4 },
        { label: "Reload hooks", letter: "r", group: "All hooks" },
      ],
    },
    press: (page, press) => (press.kind === "pick" ? { said: "/hooks: " + press.name } : press.name === "esc" ? {} : { page }),
  },
  config: {
    first: config("Appearance", null),
    press: (page, press) => {
      const tab = page.tabs!.find((one) => one.on)!.label;
      if (press.kind === "tab") return { page: config(press.name!, null) };
      if (press.kind === "write") return { page: config(tab, press.text ?? "") };
      if (press.name === "/") return { page: config(tab, "") };
      if (press.kind === "pick") {
        const one = Object.values(settings).flat().find((setting) => setting.label === press.name)!;
        if (one.check) one.check = one.check === "on" ? "off" : "on";
        for (const other of settings[tab]) other.at = other === one;
        return { page: config(tab, page.search ? page.query ?? "" : null) };
      }
      return page.search ? { page: config(tab, null) } : {};
    },
  },
  theme: {
    first: theme(1),
    press: (page, press) => {
      const at = page.text!.findIndex((line) => line[0].at) - 2;
      if (press.name === "up" || press.name === "down") return { page: theme((at + (press.name === "up" ? -1 : 1) + themes.length) % themes.length) };
      if (press.kind === "write") return { page: { ...theme(Math.max(0, themes.findIndex((name) => name.includes(press.text!)))), query: press.text } };
      return { said: press.name === "enter" ? "Theme set to " + themes[at] : "" };
    },
  },
  rename: {
    first: { id: "rename", title: "Rename conversation", input: { label: "New name", value: "Fix session recovery" }, keys: select },
    press: (_page, press) => ({ said: press.enter ? "Conversation renamed to: " + press.text : "" }),
  },
};
