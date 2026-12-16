// Each provider's modes as the preview's stand-in tells them, in the
// providers' own words: the list a session can be started in, and what a
// running session offers.
type Confirm = { title: string; body: string; accept: string; cancel: string };
export type Mode = { id: string; label: string; description?: string; hint?: string; open?: boolean; confirm?: Confirm };
export type Modes = { current: string; options: Mode[]; cycle?: string[]; key?: string; at?: string; atLabel?: string; flag?: string; title?: string };

const claude: Mode[] = [
  { id: "default", label: "Manual", hint: "⏸ manual mode on", description: "Ask before edits and commands" },
  { id: "acceptEdits", label: "Accept edits", hint: "⏵⏵ accept edits on", description: "Edit files in the working folder without asking" },
  { id: "plan", label: "Plan", hint: "⏸ plan mode on", description: "Read and plan, and change nothing" },
  { id: "bypassPermissions", label: "Bypass permissions", hint: "⏵⏵ bypass permissions on", description: "Run everything without asking", open: true, confirm: {
    title: "WARNING: Claude Code running in Bypass Permissions mode",
    body: "In Bypass Permissions mode, Claude Code will not ask for your approval before running potentially dangerous commands.\n\nThis mode should only be used in a sandboxed container/VM that has restricted internet access and can easily be restored if damaged.\n\nBy proceeding, you accept all responsibility for actions taken while running in Bypass Permissions mode.",
    accept: "Yes, I accept", cancel: "No, exit" } },
  { id: "auto", label: "Auto", hint: "⏵⏵ auto mode on", description: "Let Claude Code judge what is safe to run" },
  { id: "dontAsk", label: "Don't ask", hint: "⏵⏵ don't ask on", description: "Refuse whatever is not already allowed" },
];

const codex: Mode[] = [
  { id: "workspace-write", label: "Ask for approval", description: "Read and edit workspace files and run commands, with approval required for internet access or edits outside the workspace" },
  { id: "auto-review", label: "Approve for me", description: "Only ask for actions detected as potentially unsafe" },
  { id: "danger-full-access", label: "Full Access", description: "Use with caution: Codex can edit files outside this workspace and access the internet without approval", open: true, confirm: {
    title: "Enable full access?",
    body: "When Codex runs with full access, it can edit any file on your computer and run commands with network, without your approval. Exercise caution when enabling full access. This significantly increases the risk of data loss, leaks, or unexpected behavior.",
    accept: "Yes, continue anyway", cancel: "Cancel" } },
  { id: "read-only", label: "Read Only", description: "Read workspace files, with approval required for edits or internet access" },
];

const antigravity: Mode[] = [
  { id: "default", label: "Default", description: "Ask before edits and commands, per your permission settings." },
  { id: "accept-edits", label: "Accept edits", description: "Approve file edits in the workspace without asking.", hint: "Accept-edits mode: file edits auto-approved (shift+tab to cycle)" },
  { id: "auto", label: "Auto", description: "Approve edits and safe commands; ask before irreversible actions.", hint: "Auto mode: edits & safe commands auto-approved (shift+tab to cycle)" },
  { id: "plan", label: "Plan", description: "Plan carefully before executing a task.", hint: "Plan mode: research & plan only (shift+tab to cycle)" },
];

const skip: Mode = { id: "always-proceed", label: "Skip permissions", description: "Auto-approve all tool permission requests", open: true, confirm: {
  title: "Skip permissions?",
  body: "This starts Antigravity with --dangerously-skip-permissions, which approves all tool calls, including file writes and command execution. Prefer scoped permission rules unless you fully trust the prompt and environment.",
  accept: "Start without permission checks", cancel: "Cancel" } };

const pick = (list: Mode[], ids: string[]) => ids.map((id) => list.find((m) => m.id === id)!);

// launch lists the modes a session can be started in, as the app's catalogue does.
export const launch: Record<string, Mode[]> = {
  claude: claude.map((m) => (m.id === "default" ? { ...m, id: "manual" } : m)),
  codex: pick(codex, ["read-only", "workspace-write", "danger-full-access"]),
  antigravity: [...antigravity, skip],
};

// running tells what a session started in a mode offers while it runs.
export function running(provider: string, started: string): Modes {
  if (provider === "codex") return { current: started, options: codex, cycle: ["default", "plan"], key: "(⇧tab to cycle)", at: "default", title: "Update Model Permissions" };
  if (provider === "antigravity") {
    const open = started === skip.id;
    return { current: open ? "auto" : started, options: antigravity, cycle: antigravity.map((m) => m.id), flag: open ? "always-proceed (turbo)" : undefined };
  }
  const current = started === "manual" ? "default" : started;
  const options = claude.filter((m) => (m.id === "bypassPermissions" ? started === m.id : m.id !== "dontAsk" || current === m.id));
  return { current, options, cycle: options.filter((m) => m.id !== "dontAsk").map((m) => m.id), key: "(shift+tab to cycle)" };
}
