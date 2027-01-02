package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// readyProvider starts idle immediately, echoes every line it is sent, and
// exits cleanly on "quit" so tests can verify both live and stopped sessions.
const readyProvider = `#!/bin/sh
say() { printf '\033]7501;state=%s\033\\' "$1"; }
say idle
while read line; do
  [ "$line" = "quit" ] && exit 0
  say working
  echo "heard $line"
  say idle
done
`

func TestSidebarAndFolderContextMenus(t *testing.T) {
	if os.Getenv("RELAY_PROOF_WAILS") == "" {
		t.Skip("set RELAY_PROOF_WAILS=1 to run the window test")
	}
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "relay-menu-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	program, reporter := build(t, ctx)

	providers := filepath.Join(dir, "providers")
	if err := os.MkdirAll(providers, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(providers, "claude"), []byte(readyProvider), 0o755); err != nil {
		t.Fatal(err)
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	env := append(os.Environ(),
		"RELAY_SMOKE_SUPPORT="+filepath.Join(dir, "support"),
		"RELAY_SMOKE_SOCKET="+core.Socket,
		"RELAY_SMOKE_PROVIDERS="+providers,
		"RELAY_SMOKE_HOST="+standIn(t, ctx),
		"RELAY_SMOKE_CHATS="+chats(t),
		"RELAY_SMOKE_HOME="+home,
		"RELAY_REPORTER="+reporter,
	)
	p, quit := launch(t, ctx, program, env, true)
	defer quit()

	// Create and trust one workspace.
	p.until("first screen", `document.querySelector("h1")?.textContent === "Open a workspace"`)
	p.do(`smoke.click("New workspace")`)
	p.until("workspace dialog", `document.querySelector("dialog[open] #workspaceForm")`)
	p.do(`smoke.fill("Create in", "~/Developer"); smoke.fill("Workspace name", "Orbit")`)
	p.until("create enabled", `!smoke.button("Create workspace").disabled`)
	p.do(`smoke.click("Create workspace")`)
	p.until("workspace in sidebar", `smoke.text(".group .folder").includes("Orbit") && !document.querySelector("dialog[open]")`)
	p.trust()

	// Start first session and verify instant message echo without duplicates.
	p.do(`smoke.fill("What should Claude Code work on?", "first live task"); smoke.submit(smoke.field("What should Claude Code work on?"))`)
	p.until("first session ready", `smoke.screen().includes("heard first live task")`)
	p.do(`smoke.fill("Message Claude Code in first live task", "ping once"); smoke.submit(smoke.field("Message Claude Code in first live task"))`)
	p.until("follow-up echoed", `smoke.screen().includes("heard ping once")`)
	if bubbles := p.read(`[...document.querySelectorAll(".pane .chat .item.user .bubble")].filter((el) => el.textContent.trim() === "ping once").length`); bubbles != "1" {
		t.Errorf("expected 1 user bubble for 'ping once', got %s", bubbles)
	}

	// Start a second session so split view and stopped-session actions can be tested.
	p.do(`smoke.command("new-session")`)
	p.until("blank form", `document.querySelector("h1")?.textContent === "New session in Orbit"`)
	p.do(`smoke.fill("What should Claude Code work on?", "second live task"); smoke.submit(smoke.field("What should Claude Code work on?"))`)
	p.until("second session ready", `smoke.screen().includes("heard second live task")`)

	// Helper to right-click any selector.
	rightClick := func(selector string) {
		t.Helper()
		p.do(`(() => {
			const el = ` + selector + `;
			if (!el) throw new Error("missing target for contextmenu");
			const r = el.getBoundingClientRect();
			el.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: r.left + 20, clientY: r.top + 10 }));
		})()`)
		p.until("context menu open", `document.querySelector('.contextmenu[role="menu"]')`)
	}
	menuLabels := func() string {
		return p.read(`[...document.querySelectorAll('.contextmenu [role="menuitem"]')].map((b) => b.textContent.trim()).join("|")`)
	}
	clickMenu := func(label string) {
		t.Helper()
		p.do(`(() => {
			const b = [...document.querySelectorAll('.contextmenu [role="menuitem"]')].find((el) => el.textContent.trim() === ` + "`" + label + "`" + `);
			if (!b) throw new Error("no context menu item: " + ` + "`" + label + "`" + `);
			b.click();
		})()`)
	}

	// 1. Right-click inactive sidebar session ("first live task"): verify Pin, Split View, and keyboard Escape.
	firstRow := `[...document.querySelectorAll(".group .session")].find((b) => b.querySelector("b")?.textContent.trim() === "first live task")`
	rightClick(firstRow)
	labels := menuLabels()
	for _, want := range []string{"Open", "Open in split view", "Rename…", "Pin to top", "Reveal in Finder", "End session…"} {
		if !strings.Contains(labels, want) {
			t.Errorf("session context menu = %s, missing %q", labels, want)
		}
	}
	// Verify sidebar chrome disables WebKit right-click word selection and leaves selection empty.
	if selectable := p.read(`(() => {
		const row = ` + firstRow + `;
		const cs = getComputedStyle(row);
		return (cs.webkitUserSelect === "none" || cs.userSelect === "none") && (window.getSelection()?.toString() ?? "") === "";
	})()`); selectable != "true" {
		t.Error("sidebar row allowed text selection on right-click")
	}
	// Verify menu stays clamped inside viewport bounds.
	if clamped := p.read(`(() => {
		const r = document.querySelector(".contextmenu").getBoundingClientRect();
		return r.left >= 0 && r.top >= 0 && r.right <= window.innerWidth && r.bottom <= window.innerHeight;
	})()`); clamped != "true" {
		t.Error("context menu overflowed viewport bounds")
	}
	// Keyboard navigation + Escape dismissal.
	p.do(`document.querySelector(".contextmenu").dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }))`)
	p.until("first item focused", `document.activeElement?.getAttribute("role") === "menuitem"`)
	p.do(`document.activeElement.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }))`)
	p.until("context menu dismissed by Escape", `!document.querySelector(".contextmenu")`)

	// Pin via context menu.
	rightClick(firstRow)
	clickMenu("Pin to top")
	p.until("session pinned", firstRow+`?.classList.contains("pinned")`)

	// Open in split view via context menu.
	rightClick(firstRow)
	clickMenu("Open in split view")
	p.until("split view opened with two panes", `document.querySelectorAll(".panes .pane").length === 2`)

	// 2. Right-click workspace folder header: Collapse, Expand, New session.
	folderBtn := `document.querySelector(".group .folder")`
	rightClick(folderBtn)
	folderLabels := menuLabels()
	for _, want := range []string{"New session", "Collapse", "Reveal in Finder", "Remove workspace…"} {
		if !strings.Contains(folderLabels, want) {
			t.Errorf("folder context menu = %s, missing %q", folderLabels, want)
		}
	}
	clickMenu("Collapse")
	p.until("workspace collapsed", folderBtn+`?.getAttribute("aria-expanded") === "false"`)
	rightClick(folderBtn)
	clickMenu("Expand")
	p.until("workspace expanded", folderBtn+`?.getAttribute("aria-expanded") === "true"`)

	// 3. Focus view strip session right-click opens the same session context menu.
	p.do(`smoke.click("Focus view")`)
	p.until("focus strip shown", `document.querySelectorAll(".strip .spotgroup .spot").length === 2`)
	rightClick(`document.querySelector(".strip .spotgroup .spot")`)
	p.until("spotname hidden while menu open", `!document.querySelector(".spotname")`)
	p.do(`document.querySelector(".contextmenu").dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }))`)
	p.until("menu closed in focus view", `!document.querySelector(".contextmenu")`)
	p.do(`smoke.click("Leave Focus")`)
	p.until("sidebar back", `!!document.querySelector(".rail")`)

	// 4. Right-click a LIVE session -> "End session…" opens EndDialog confirmation modal.
	rightClick(firstRow)
	clickMenu("End session…")
	p.until("live end dialog opened", `document.querySelector("dialog[open] h2")?.textContent === "End this session?"`)
	p.do(`[...document.querySelectorAll("dialog[open] button")].find((b) => b.textContent.trim() === "End session").click()`)
	p.until("first live task ended", `smoke.text(".session b").length === 1`)

	// 5. Stop the second session (without ending it), then right-click -> "End session" ends in ONE click with no confirmation modal.
	p.do(`document.querySelector(".group .session").click()`)
	p.until("second session active", `!!document.querySelector(".pane .composer textarea")`)
	p.do(`smoke.fill("Message Claude Code in second live task", "quit"); smoke.submit(smoke.field("Message Claude Code in second live task"))`)
	p.until("second session exited", `smoke.text(".session .mark em").includes("Exited")`)
	secondRow := `document.querySelector(".group .session")`
	rightClick(secondRow)
	stoppedLabels := menuLabels()
	if !strings.Contains(stoppedLabels, "|End session") || strings.Contains(stoppedLabels, "End session…") {
		t.Errorf("stopped session menu = %s, want one-click 'End session' without ellipsis", stoppedLabels)
	}
	clickMenu("End session")
	p.until("stopped session ended in one click without dialog", `smoke.text(".session b").length === 0 && !document.querySelector("dialog[open]")`)
}
