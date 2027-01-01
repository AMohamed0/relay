package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/crash"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/notify"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
	"github.com/AMohamed0/relay/internal/usage"
)

// provider is a stand-in for a coding tool. It reports its status to the core
// as the real ones do, opens on a prompt of its own, and then answers each
// line it is sent. No subscription is used.
const provider = `#!/bin/sh
say() { printf '\033]7501;state=%s\033\\' "$1"; }
echo "Trust this folder?"
say blocked:kind=permission
read answer
say idle
while read line; do
  say working
  echo "heard $line"
  [ "$line" = "edit the notes" ] && echo "changed by the provider" >> notes.txt
  say idle
done
`

// helpers is put on the page once. It finds things the way a person would:
// by the words on them.
const helpers = `
// A hidden window is given no animation frames, and the conversation may
// draw on them. A timer stands in, so it can be read like a visible one.
window.requestAnimationFrame = (draw) => setTimeout(() => draw(performance.now()), 16);
window.cancelAnimationFrame = (timer) => clearTimeout(timer);
window.smoke = {
  // The menu bar owns the shortcuts and sends each choice to the page as a command. This is that command arriving.
  command(name) {
    window._wails.dispatchWailsEvent({ name: "relay:command", data: name });
  },
  button(name) {
    return [...document.querySelectorAll("button")].find((b) => (b.getAttribute("aria-label") || "").trim() === name || b.textContent.trim() === name);
  },
  click(name) {
    const b = smoke.button(name);
    if (!b) throw new Error("no button named " + name);
    if (b.disabled) throw new Error("the button " + name + " is disabled");
    b.click();
  },
  field(label) {
    const byLabel = [...document.querySelectorAll("label")].find((l) => l.textContent.trim().startsWith(label));
    const el = byLabel ? byLabel.querySelector("input,textarea,select") : document.querySelector('[aria-label="' + label + '"]');
    if (!el) throw new Error("no field labelled " + label);
    return el;
  },
  fill(label, value) {
    const el = smoke.field(label);
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value").set.call(el, value);
    el.dispatchEvent(new Event(el.tagName === "SELECT" ? "change" : "input", { bubbles: true }));
  },
  submit(el) {
    el.closest("form").requestSubmit();
  },
  text(selector) {
    return [...document.querySelectorAll(selector)].map((e) => e.textContent.trim());
  },
  // The conversation on screen, as its words.
  screen() {
    return document.querySelector(".pane .chat")?.innerText ?? "";
  },
  // The person answers what the provider asks with a button in the conversation.
  answer(option) {
    const b = [...document.querySelectorAll('.pane .chat button[data-option="' + option + '"]')].find((one) => !one.disabled);
    if (!b) throw new Error("the conversation offers no " + option + " to click");
    b.click();
  },
  // The person says they trust the folder a first session is about to start in.
  trust() {
    smoke.click("Trust this folder");
  },
};
return true;
`

// page is the hidden window, driven with JavaScript.
type page struct {
	t       *testing.T
	scripts io.Writer
	reports chan report
	sent    int
}

type report struct {
	ID    int             `json:"id"`
	Value json.RawMessage `json:"value"`
	Error string          `json:"error"`
}

// run evaluates the body of an async function in the page. It reports false
// when the page did not answer in time, which is normal while it still loads.
func (p *page) run(body string, wait time.Duration) (json.RawMessage, bool) {
	p.t.Helper()
	p.sent++
	id := p.sent
	script := fmt.Sprintf(`(async () => {
  const post = (b) => fetch("/__smoke", { method: "POST", body: JSON.stringify(b) });
  try {
    const value = await (async () => { %s })();
    await post({ id: %d, value: value === undefined ? null : value });
  } catch (e) {
    await post({ id: %d, error: String((e && e.message) || e) });
  }
})()`, body, id, id)
	line, err := json.Marshal(script)
	if err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.scripts.Write(append(line, '\n')); err != nil {
		p.t.Fatalf("the app is gone: %v", err)
	}
	timeout := time.After(wait)
	for {
		select {
		case r, open := <-p.reports:
			if !open {
				p.t.Fatal("the app stopped")
			}
			if r.ID != id {
				continue
			}
			if r.Error != "" {
				p.t.Fatalf("in the page: %s\nwhile running: %s", r.Error, body)
			}
			return r.Value, true
		case <-timeout:
			return nil, false
		}
	}
}

// size gives the window a size and waits for the page to be laid out in it.
func (p *page) size(width, height int) {
	p.t.Helper()
	p.do(fmt.Sprintf(`await fetch("/__smoke/size?width=%d&height=%d")`, width, height))
	deadline := time.Now().Add(10 * time.Second)
	for {
		// The page may come out a point larger than was asked for.
		got := p.read(fmt.Sprintf(`Math.abs(window.innerWidth - %d) < 2 && Math.abs(window.innerHeight - %d) < 2 || window.innerWidth + "x" + window.innerHeight`, width, height))
		if got == "true" {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("the page is %s, want %dx%d", got, width, height)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// clearOfTheLights is an expression that says whether the strip at the top of
// the window, named by its selector, keeps out from under the system's window
// buttons. With the title bar Relay uses, macOS centres them 26 points from
// the top and they end 71 points from the left.
func clearOfTheLights(strip string) string {
	return fmt.Sprintf(`(() => {
  const strip = document.querySelector(%q);
  const box = strip.getBoundingClientRect();
  const first = [...strip.children].find((child) => !child.classList.contains("lights")).getBoundingClientRect();
  if (first.left < 71) return "it starts " + Math.round(first.left) + " from the left, under the buttons";
  if (Math.abs(box.top + box.height / 2 - 26) > 1) return "its middle is " + Math.round(box.top + box.height / 2) + " from the top, and the buttons' is 26";
  if (strip.scrollWidth > strip.clientWidth) return "it holds " + strip.scrollWidth + " and is " + strip.clientWidth + " wide";
  return "clear";
})()`, strip)
}

// level says whether every heading in a list of "height/top" pairs, as read
// from the page, has the same height and top.
func level(headings string) bool {
	each := strings.Fields(strings.Trim(headings, `"`))
	return len(each) == 2 && each[0] == each[1]
}

// do runs a step that must succeed.
func (p *page) do(body string) {
	p.t.Helper()
	if _, ok := p.run(body, 10*time.Second); !ok {
		p.t.Fatalf("the page never answered: %s", body)
	}
}

// read returns what an expression evaluates to, as text.
func (p *page) read(expression string) string {
	p.t.Helper()
	value, ok := p.run("return "+expression, 10*time.Second)
	if !ok {
		p.t.Fatalf("the page never answered: %s", expression)
	}
	return string(value)
}

// until waits for the page to come to a state, described by an expression.
func (p *page) until(what, expression string) {
	p.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if value, ok := p.run("return !!("+expression+")", 3*time.Second); ok && string(value) == "true" {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("the window never showed %s.\nSidebar: %s\nMain: %s", what,
				p.read(`document.querySelector(".rail")?.innerText ?? ""`), p.read(`document.querySelector(".workspace")?.innerText ?? ""`))
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// launch starts the app with the given environment and waits for its page. It
// returns the page and a way to quit the app, as closing the window would.
// A fresh launch forgets the layout an earlier run left in the webview.
func launch(t *testing.T, ctx context.Context, program string, env []string, fresh bool) (*page, func()) {
	t.Helper()
	alone(t)
	app := exec.CommandContext(ctx, program)
	app.Env = env
	app.Stderr = os.Stderr
	stdin, err := app.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := app.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	quit := func() {
		stdin.Close()
		done := make(chan struct{})
		go func() { app.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			app.Process.Kill()
			<-done
		}
	}
	t.Cleanup(func() { app.Process.Kill() })
	p := &page{t: t, scripts: stdin, reports: make(chan report, 64)}
	go func() {
		defer close(p.reports)
		lines := bufio.NewScanner(stdout)
		lines.Buffer(nil, 4<<20)
		seen := map[int]bool{}
		for lines.Scan() {
			var r report
			if json.Unmarshal(lines.Bytes(), &r) == nil && r.ID != 0 {
				if seen[r.ID] {
					t.Errorf("the page ran script %d twice", r.ID)
				}
				seen[r.ID] = true
				p.reports <- r
			}
		}
		if err := lines.Err(); err != nil {
			t.Logf("reading the app's reports: %v", err)
		}
	}()
	// The page takes a moment to load. Keep offering the helpers until it answers.
	offer := func() {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			if _, ok := p.run(helpers, 2*time.Second); ok {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the window's page never loaded")
			}
		}
	}
	offer()
	if fresh {
		// The page the reset leaves behind is marked, and the helpers are
		// offered again only to the page that takes its place. Offered to
		// the old page on a slow machine, they would be gone a moment later.
		p.run(`window.relaySmokeOld = true; location.replace("/__smoke/reset")`, time.Second)
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			if value, ok := p.run(`return typeof window.relaySmokeOld === "undefined" && location.pathname !== "/__smoke/reset" && document.readyState !== "loading"`, 2*time.Second); ok && string(value) == "true" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the window's page never came back from the reset")
			}
		}
		offer()
	}
	return p, quit
}

var held bool

// alone makes this the only window test running on the Mac. Every copy of the
// hidden app shares one webview store, so two runs side by side, such as from
// two checkouts, would overwrite each other's remembered layout.
func alone(t *testing.T) {
	t.Helper()
	if held {
		return
	}
	lock, err := os.OpenFile(filepath.Join(os.TempDir(), "relay-window-test.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	held = true
	t.Cleanup(func() {
		held = false
		lock.Close()
	})
}

var (
	builtOnce     sync.Once
	builtDir      string
	builtProgram  string
	builtReporter string
	builtErr      error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if builtDir != "" {
		_ = os.RemoveAll(builtDir)
	}
	os.Exit(code)
}

// build makes the hidden app and the relay reporter once per test run, from
// the pages as they are now. Every test still gets its own temp folders and core.
func build(t *testing.T, ctx context.Context) (program, reporter string) {
	t.Helper()
	builtOnce.Do(func() {
		dir, err := os.MkdirTemp("", "relay-appsmoke-*")
		if err != nil {
			builtErr = err
			return
		}
		builtDir = dir
		run := func(in, name string, args ...string) error {
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Dir = in
			cmd.Env = append(os.Environ(), "MACOSX_DEPLOYMENT_TARGET=13.0", "CGO_CFLAGS=-mmacosx-version-min=13.0", "CGO_LDFLAGS=-mmacosx-version-min=13.0")
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("%s %v: %w\n%s", name, args, err, out)
			}
			return nil
		}
		if os.Getenv("RELAY_PREBUILT_FRONTEND") == "" {
			if err := run("../..", "make", "frontend"); err != nil {
				builtErr = err
				return
			}
		}
		builtProgram, builtReporter = filepath.Join(dir, "appsmoke"), filepath.Join(dir, "relay")
		if err := run(".", "go", "build", "-tags", "appsmoke,production", "-trimpath", "-o", builtProgram, "."); err != nil {
			builtErr = err
			return
		}
		if err := run("../..", "go", "build", "-trimpath", "-o", builtReporter, "./cmd/relay"); err != nil {
			builtErr = err
			return
		}
		// The host that runs the tests' stand-in providers.
		if err := run(".", "go", "build", "-tags", "appsmoke", "-trimpath", "-o", filepath.Join(dir, "standin"), "./standin"); err != nil {
			builtErr = err
			return
		}
	})
	if builtErr != nil {
		t.Fatal(builtErr)
	}
	return builtProgram, builtReporter
}

// trust says, as the person would on the New session screen, that the
// workspace's folder is one they trust. Nothing starts in it before that.
func (p *page) trust() {
	p.t.Helper()
	p.do(`smoke.trust()`)
	p.until("the folder trusted", `!smoke.button("Trust this folder")`)
}

// chats is a folder for the sockets of the sessions a test starts. Its path
// is short: macOS takes a socket's path only up to about a hundred
// characters, and a test's own folder is longer than that.
func chats(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "relay-chats-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// standIn is the host that runs a stand-in provider for a session, in place
// of Relay's own, which runs a real one.
func standIn(t *testing.T, ctx context.Context) string {
	t.Helper()
	build(t, ctx)
	return filepath.Join(builtDir, "standin")
}

// TestTheWindowFromFirstLaunchToAFinishedSession drives the real window with
// its built pages, against a throwaway core and stand-in providers. The window
// stays hidden.
//
// It builds the pages with npm, so it runs only when RELAY_PROOF_WAILS is set.
func TestTheWindowFromFirstLaunchToAFinishedSession(t *testing.T) {
	if os.Getenv("RELAY_PROOF_WAILS") == "" {
		t.Skip("set RELAY_PROOF_WAILS=1 to run the window test")
	}
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	dir := t.TempDir()
	program, reporter := build(t, ctx)

	providers := filepath.Join(dir, "providers")
	if err := os.MkdirAll(providers, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(providers, name), []byte(provider), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Claude Code keeps what was typed into its own terminal in a file of its
	// own. One line of it is there already, typed in this folder's terminal.
	typed := filepath.Join(home, ".claude", "history.jsonl")
	if err := os.MkdirAll(filepath.Dir(typed), 0o700); err != nil {
		t.Fatal(err)
	}
	earlier := fmt.Sprintf(`{"display":"typed in the terminal","pastedContents":{},"timestamp":1,"project":%q,"sessionId":"t"}`+"\n", filepath.Join(home, "Developer", "Atlas"))
	if err := os.WriteFile(typed, []byte(earlier), 0o600); err != nil {
		t.Fatal(err)
	}

	env := append(os.Environ(), "RELAY_SMOKE_SUPPORT="+filepath.Join(dir, "support"), "RELAY_SMOKE_SOCKET="+core.Socket,
		"RELAY_SMOKE_PROVIDERS="+providers, "RELAY_SMOKE_HOST="+standIn(t, ctx), "RELAY_SMOKE_CHATS="+chats(t), "RELAY_SMOKE_HOME="+home, "RELAY_REPORTER="+reporter)
	p, quit := launch(t, ctx, program, env, true)

	// First launch: nothing exists yet, and the window says what to do.
	p.until("the first screen", `document.querySelector("h1")?.textContent === "Open a workspace"`)
	if nav := p.read(`smoke.text(".rail nav button").join("|")`); !strings.Contains(nav, "New session") || !strings.Contains(nav, "Search") {
		t.Errorf("the sidebar offers %s", nav)
	}

	// Helpers stay off on first launch and are independent after saving.
	p.do(`smoke.click("Settings")`)
	p.until("both helpers off", `document.querySelectorAll(".preferences section:not(.looks) input").length === 2 && !document.querySelector(".preferences section:not(.looks) input:checked") && smoke.field("Inspector access").value === "gh"`)
	p.do(`smoke.field("Smart checkpoint summaries").click(); smoke.fill("Helper provider","gemini")`)
	p.until("an explicit API key source", `smoke.button("Set key in Keychain") && !smoke.field("Use GEMINI_API_KEY").checked`)
	p.do(`smoke.click("Save settings")`)
	p.until("settings saved", `!document.querySelector("dialog[open]")`)
	p.do(`smoke.click("Settings")`)
	p.until("summary only", `document.querySelector(".preferences") && smoke.field("Smart checkpoint summaries").checked && !smoke.field("Auto-title sessions").checked && smoke.field("Helper provider").value === "gemini"`)
	p.do(`smoke.field("Smart checkpoint summaries").click(); smoke.click("Save settings")`)
	p.until("settings closed", `!document.querySelector("dialog[open]")`)

	// A new workspace: the form previews the folder, refuses a bad name, then creates it.
	p.do(`smoke.click("New workspace")`)
	p.until("the workspace form", `document.querySelector("dialog[open] #workspaceForm")`)
	p.do(`smoke.fill("Create in", "~/Developer"); smoke.fill("Workspace name", "a/b")`)
	p.until("the refusal of a name with a slash", `document.querySelector("#hint").textContent === "Use a name without slashes or colons."`)
	if disabled := p.read(`smoke.button("Create workspace").disabled`); disabled != "true" {
		t.Error("a workspace with a bad name could be created")
	}
	p.do(`smoke.fill("Workspace name", "Atlas")`)
	want := filepath.Join(home, "Developer", "Atlas")
	p.until("the folder preview", fmt.Sprintf(`document.querySelector(".pathBox output").textContent === %q`, want))
	p.do(`smoke.click("Create workspace")`)
	p.until("the new workspace in the sidebar", `smoke.text(".group .folder").includes("Atlas") && !document.querySelector("dialog[open]")`)
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("the workspace folder: %v, %v", info, err)
	}
	p.until("the New session form", `document.querySelector("h1")?.textContent === "New session in Atlas"`)

	// The provider that is not installed cannot be chosen.
	if state := p.read(`[smoke.button("Claude Code").disabled, smoke.button("Codex").disabled, smoke.button("Antigravity").disabled].join()`); state != `"false,false,true"` {
		t.Errorf("providers disabled = %s, want only Antigravity, which this test did not install", state)
	}

	// Start a session. The provider opens on a prompt of its own: the window
	// shows it as needing approval and types nothing into it.
	// Nothing starts in a folder until the person says they trust it.
	if start := p.read(`smoke.field("What should Claude Code work on?").closest("form").querySelector("[type=submit]").disabled`); start != "true" {
		t.Errorf("before the folder is trusted, the start button's disabled is %s", start)
	}
	p.do(`smoke.trust()`)
	p.until("the folder trusted", `!smoke.button("Trust this folder")`)
	// A menu clipped by the paperclip's wrapper still exists in the DOM.
	// Check that a click at the centre of each action actually reaches it.
	checkAttachments := func(scope string) {
		t.Helper()
		picker := scope + ` .composer button[aria-label="Add attachments"][aria-haspopup="menu"]:enabled`
		menu := scope + " .attachmenu"
		p.until("paperclip ready", `document.querySelector('`+picker+`')`)
		p.do(`document.querySelector('` + picker + `').click()`)
		p.until("attachment menu open", `document.querySelector('`+menu+`')`)
		got := p.read(`[...document.querySelectorAll('` + menu + ` button')].filter(b => {
			const r = b.getBoundingClientRect();
			return !b.disabled && b.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2));
		}).map(b => b.textContent.trim())`)
		if got != `["Choose files…","Take screenshot"]` {
			t.Fatalf("%s clickable attachment actions: %s", scope, got)
		}
		if edges := p.read(`new Set([...document.querySelectorAll('` + menu + ` button svg')].map(icon => Math.round(icon.getBoundingClientRect().left))).size`); edges != "1" {
			t.Errorf("%s attachment icons start at %s different places, want them in one column", scope, edges)
		}
		p.do(`window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }))`)
		p.until("attachment menu closed", `!document.querySelector('`+menu+`')`)
	}
	checkAttachments(".blank")
	p.do(`const field = smoke.field("What should Claude Code work on?"); field.focus();
		smoke.fill("What should Claude Code work on?", "keep this draft");
		field.dispatchEvent(new KeyboardEvent("keydown", {key:"π", code:"KeyP", altKey:true, bubbles:true}));`)
	p.until("the model picker over the intact draft", `document.querySelector('.blank [role=listbox][aria-label="/model"]') && smoke.field("What should Claude Code work on?").value === "keep this draft"`)
	p.do(`smoke.field("What should Claude Code work on?").dispatchEvent(new KeyboardEvent("keydown", {key:"Escape", bubbles:true}));`)
	p.until("the model picker dismissed", `!document.querySelector('.blank [role=listbox][aria-label="/model"]')`)
	p.do(`smoke.fill("What should Claude Code work on?", "check the reconnect test"); smoke.submit(smoke.field("What should Claude Code work on?"))`)
	p.until("the session in the sidebar", `smoke.text(".session b").includes("check the reconnect test")`)
	p.until("what the provider asks, in the conversation", `smoke.screen().includes("Trust this folder?") && document.querySelector('.pane .chat .item.ask button[data-option="allow"]')`)
	p.until("the approval mark", `smoke.text(".session .mark em").includes("Approval")`)
	// A message is never an answer: one sent now is refused, and the first
	// message still waits.
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "yes"); smoke.submit(smoke.field("Message Claude Code in check the reconnect test"))`)
	p.until("the message refused as an answer", `document.querySelector(".pane [role=alert]")?.textContent.includes("not one")`)
	if strings.Contains(p.read(`smoke.screen()`), "heard") {
		t.Fatal("something reached the provider while it waited for an answer")
	}

	// The person answers with the button in the conversation. Only then does the first message go in.
	p.do(`smoke.answer("allow")`)
	p.until("the answer shown where it was asked", `smoke.screen().includes("Allowed")`)
	p.until("the first message on the screen", `smoke.screen().includes("heard check the reconnect test")`)
	p.until("the session ready again", `!document.querySelector(".pane .composer textarea").disabled`)

	// A message from the box below the screen.
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "edit the notes"); smoke.submit(smoke.field("Message Claude Code in check the reconnect test"))`)
	p.until("the second message on the screen", `smoke.screen().includes("heard edit the notes")`)
	if count := strings.Count(p.read(`smoke.screen()`), "heard check the reconnect test"); count != 1 {
		t.Errorf("the first message was typed %d times, want once", count)
	}

	// A slash in the message box opens the commands: the provider's own, as its
	// host offers them, beside Relay's.
	box := `smoke.field("Message Claude Code in check the reconnect test")`
	p.do(box + `.focus(); smoke.fill("Message Claude Code in check the reconnect test", "/")`)
	p.until("the commands", `document.querySelectorAll(".pane .slash li").length > 3`)
	if menu := p.read(`[...document.querySelectorAll(".pane .slash li")].filter((row) => ["/echo", "/checkpoint"].includes(row.querySelector("b").textContent)).map((row) => row.querySelector("b").textContent + " by " + row.querySelector("small").textContent).join()`); menu != `"/echo by Claude Code,/checkpoint by Relay"` {
		t.Errorf("the commands offered are %s, want the provider's /echo and Relay's /checkpoint, each marked as whose it is", menu)
	}
	// The provider's command runs when it is picked, with what was written after it.
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "/echo twice over"); smoke.submit(` + box + `)`)
	p.until("the provider's command carried out", `smoke.screen().includes("heard command echo twice over")`)
	// A slash that names no command sends nothing, and says so.
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "/nonsense now"); smoke.submit(` + box + `)`)
	p.until("the unknown command turned down", `document.querySelector(".pane .composer [role=alert]")?.textContent.includes("No message was sent")`)
	if strings.Contains(p.read(`smoke.screen()`), "nonsense") {
		t.Error("a slash that names no command reached the provider")
	}
	// One of Relay's own commands acts in the window and sends the provider nothing.
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "/inspector"); smoke.submit(` + box + `)`)
	p.until("the inspector hidden by Relay's command", `!document.querySelector(".inspect")`)
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "/inspector"); smoke.submit(` + box + `)`)
	p.until("the inspector back", `document.querySelector(".inspect")`)
	if strings.Contains(p.read(`smoke.screen()`), "inspector") {
		t.Error("one of Relay's commands reached the provider")
	}

	// Around the box is what the provider's own terminal shows there: its
	// placeholder, its status line, its context meter and its hint.
	p.until("what the provider shows around its box", box+`.placeholder === "Ask the stand-in" && smoke.text(".pane .composer .between .around").join("|") === "stand-in 1|? for shortcuts|90% context left"`)
	// The meter opens what fills the context, and Escape closes it again.
	p.do(`document.querySelector(".pane .contextmeter button").click()`)
	p.until("what fills the context", `smoke.text(".pane .contextuse .top b, .pane .contextuse dl div").join("|") === "90% left|Messages15K7.5%|Instructions5K2.5%|Held for auto-compact30K15.0%|Free150K75.0%"`)
	p.do(box + `.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }))`)
	p.until("the context panel closed", `!document.querySelector(".pane .contextuse")`)

	// The provider's mode is shown under the message box in the provider's
	// own words. Shift+Tab steps through the provider's cycle.
	line := `document.querySelector(".pane .composer .modeline")`
	now := `document.querySelector(".pane .composer .modeline .now")`
	p.until("the provider's mode", now+`?.textContent === "careful mode on"`)
	p.do(box + `.focus(); ` + box + `.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", shiftKey: true, bubbles: true, cancelable: true }))`)
	p.until("the next mode of the cycle", now+`.textContent === "edits mode on" && smoke.screen().includes("heard mode edits")`)
	// A mode in which the provider asks for nothing is no part of the cycle.
	// Picked from the list, it waits for the answer to the provider's warning.
	p.do(line + `.click()`)
	p.until("the provider's modes", `smoke.text(".pane .slash.modes li b").join() === "Careful,Edits,Wide open"`)
	p.do(`[...document.querySelectorAll(".pane .slash.modes li")].find((row) => row.querySelector("b").textContent === "Wide open").click()`)
	p.until("the provider's warning", `document.querySelector(".pane .modewarn h3")?.textContent === "Run wide open?"`)
	if p.read(now+`.textContent`) != `"edits mode on"` || strings.Contains(p.read(`smoke.screen()`), "heard mode open") {
		t.Error("the mode changed before the person answered the warning")
	}
	p.do(`[...document.querySelectorAll(".pane .modewarn button")].find((button) => button.textContent === "Cancel").click()`)
	p.until("the warning gone", `!document.querySelector(".pane .modewarn")`)
	if p.read(now+`.textContent`) != `"edits mode on"` || strings.Contains(p.read(`smoke.screen()`), "heard mode open") {
		t.Error("cancelling the warning changed the mode")
	}
	p.do(line + `.click()`)
	p.until("the provider's modes again", `document.querySelectorAll(".pane .slash.modes li").length === 3`)
	p.do(`[...document.querySelectorAll(".pane .slash.modes li")].find((row) => row.querySelector("b").textContent === "Wide open").click()`)
	p.until("the provider's warning again", `!!document.querySelector(".pane .modewarn")`)
	p.do(`[...document.querySelectorAll(".pane .modewarn button")].find((button) => button.textContent === "Yes, wide open").click()`)
	p.until("the mode the person accepted", now+`.textContent === "wide open" && `+line+`.classList.contains("open") && smoke.screen().includes("heard mode open")`)

	// An at sign in the message box offers the workspace's files, and a picked one goes with the message.
	p.do(box + `.focus(); smoke.fill("Message Claude Code in check the reconnect test", "read @note")`)
	p.until("the workspace's files offered", `[...document.querySelectorAll(".pane .slash.references li")].some((row) => row.textContent.trim() === "notes.txt")`)
	p.do(`[...document.querySelectorAll(".pane .slash.references li")].find((row) => row.textContent.trim() === "notes.txt").click()`)
	p.until("the file attached to the draft", `smoke.text(".pane .draftfiles li span").join() === "notes.txt"`)
	// A pasted picture is attached too, showing a removable thumbnail preview and
	// keeping existing typed text even when the clipboard echoes the filename.
	p.do(`(() => {
  const data = new DataTransfer();
  data.items.add(new File([Uint8Array.from(atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="), (c) => c.charCodeAt(0))], "shot.png", { type: "image/png" }));
  data.setData("text/plain", "shot.png");
  ` + box + `.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }));
})()`)
	p.until("the picture attached to the draft with thumbnail", `smoke.text(".pane .draftfiles li span").join() === "notes.txt,shot.png" && !!document.querySelector(".pane .draftfiles img.thumb")`)
	if kept := p.read(box + `.value`); kept != `"read "` {
		t.Errorf("clipboard filename echo changed draft text to %s, want \"read \"", kept)
	}
	// Dropping an image attaches once and can be removed cleanly before sending.
	p.do(`(() => {
  const data = new DataTransfer();
  data.items.add(new File([Uint8Array.from(atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="), (c) => c.charCodeAt(0))], "drop.png", { type: "image/png" }));
  const form = document.querySelector(".pane .composer");
  form.dispatchEvent(new DragEvent("dragover", { dataTransfer: data, bubbles: true, cancelable: true }));
  form.dispatchEvent(new DragEvent("drop", { dataTransfer: data, bubbles: true, cancelable: true }));
})()`)
	p.until("dropped image attached with numbering", `smoke.text(".pane .draftfiles li span").join() === "notes.txt,shot.png,drop.png" && smoke.text(".pane .draftfiles .imgnum").join() === "#1,#2"`)
	// Dropping another image with the same filename differentiates it instead of colliding.
	p.do(`(() => {
  const data = new DataTransfer();
  data.items.add(new File([Uint8Array.from(atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="), (c) => c.charCodeAt(0))], "drop.png", { type: "image/png" }));
  const form = document.querySelector(".pane .composer");
  form.dispatchEvent(new DragEvent("drop", { dataTransfer: data, bubbles: true, cancelable: true }));
})()`)
	p.until("duplicate dropped image disambiguated and numbered", `smoke.text(".pane .draftfiles li span").join() === "notes.txt,shot.png,drop.png,drop-2.png" && smoke.text(".pane .draftfiles .imgnum").join() === "#1,#2,#3"`)
	p.do(`document.querySelector('.pane .draftfiles button[aria-label="Remove drop-2.png"]').click()`)
	p.do(`document.querySelector('.pane .draftfiles button[aria-label="Remove drop.png"]').click()`)
	p.until("dropped images removed", `smoke.text(".pane .draftfiles li span").join() === "notes.txt,shot.png" && !document.querySelector(".pane .draftfiles .imgnum")`)
	// Code goes as itself, a Word document as Markdown, and Relay keeps a copy
	// of a file that is no text.
	p.do(`(() => {
  const data = new DataTransfer();
  data.items.add(new File(["export {}"], "App.tsx"));
  data.items.add(new File([Uint8Array.from(atob("` + wordFile(t) + `"), (c) => c.charCodeAt(0))], "brief.docx"));
  data.items.add(new File([new Uint8Array([80, 75, 3, 4, 0])], "site.zip"));
  document.querySelector(".pane .composer").dispatchEvent(new DragEvent("drop", { dataTransfer: data, bubbles: true, cancelable: true }));
})()`)
	p.until("code, a document and a zip attached", `smoke.text(".pane .draftfiles li span").join() === "notes.txt,shot.png,App.tsx,brief.md,site.zip"`)
	checkAttachments(".pane")
	p.do(`smoke.submit(` + box + `)`)
	p.until("the message sent with all of them", `smoke.screen().includes("heard draft read +mention:notes.txt +image:shot.png +file:App.tsx +file:brief.md +copy:site.zip")`)
	// The provider can answer before the window hears that the message went.
	p.until("the sent draft cleared", `document.querySelectorAll(".pane .draftfiles li").length === 0 && `+box+`.value === ""`)

	// A line that starts with "!" is a shell command of the person's own. It
	// goes to the provider as a command, never as a message.
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "!")`)
	p.until("shell mode", `document.querySelector(".pane .composer .shellmode")?.textContent === "Shell mode" && document.querySelector(".pane .composer .send").disabled`)
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "!git status"); smoke.submit(` + box + `)`)
	p.until("the command carried out and shown", `smoke.screen().includes("heard shell git status") && smoke.screen().includes("ran git status")`)
	if strings.Contains(p.read(`smoke.screen()`), "heard !git status") {
		t.Error("a shell command reached the provider as a message")
	}
	p.until("the box empty again", box+`.value === "" && !document.querySelector(".pane .composer .shellmode")`)

	// The box takes the keys of Claude Code's terminal: Ctrl+J for a new
	// line, Ctrl+W for the word before the caret, and Esc twice to clear.
	key := func(key string, more string) {
		p.do(fmt.Sprintf(`(() => { const at = %s; at.focus(); at.setSelectionRange(at.value.length, at.value.length); at.dispatchEvent(new KeyboardEvent("keydown", { key: %q, bubbles: true, cancelable: true%s })); })()`, box, key, more))
	}
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "first line")`)
	key("j", ", ctrlKey: true")
	p.until("a new line", box+`.value === "first line\n"`)
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "first line\nsecond word")`)
	key("w", ", ctrlKey: true")
	p.until("the last word gone", box+`.value === "first line\nsecond "`)
	// The second Esc counts only within 700ms of the first, so both go in
	// one script: two round trips to a slow window can take longer than that.
	p.do(fmt.Sprintf(`(() => { const at = %s; at.focus(); const esc = () => at.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })); esc(); window.afterOneEsc = at.value; esc(); })()`, box))
	if kept := p.read(`window.afterOneEsc`); kept != `"first line\nsecond "` {
		t.Errorf("one Esc changed the draft to %s", kept)
	}
	p.until("the draft cleared by the second Esc", box+`.value === ""`)
	if strings.Contains(p.read(`smoke.screen()`), "heard first line") {
		t.Error("a key of the box sent the draft")
	}

	// Up in the empty box recalls what was sent before, and Ctrl+R searches it.
	press := func(key string, more string) {
		p.do(fmt.Sprintf(`(() => { const at = document.activeElement?.matches(".pane .slash.recall input") ? document.activeElement : %s; at.focus(); at.dispatchEvent(new KeyboardEvent("keydown", { key: %q, bubbles: true, cancelable: true%s })); })()`, box, key, more))
	}
	press("ArrowUp", "")
	p.until("the shell command recalled", box+`.value === "!git status"`)
	press("ArrowUp", "")
	// The file it mentioned and the copy come back with it. A pasted picture is kept for the newest message only.
	p.until("the message before it recalled, with the files that have a path", box+`.value.trim() === "read" && smoke.text(".pane .draftfiles li span").join() === "notes.txt,site.zip"`)
	press("ArrowDown", "")
	press("ArrowDown", "")
	p.until("the empty draft again", box+`.value === "" && !document.querySelector(".pane .draftfiles li")`)
	press("r", ", ctrlKey: true")
	p.until("the search of earlier prompts", `document.activeElement?.matches(".pane .slash.recall input") && document.querySelectorAll(".pane .slash.recall li").length > 1`)
	// What was typed in Claude Code's own terminal is among them.
	p.do(`smoke.fill("Search earlier prompts", "terminal")`)
	p.until("the one prompt that holds the word", `smoke.text(".pane .slash.recall li span").join("|") === "typed in the terminal"`)
	press("Enter", "")
	p.until("the prompt put in the box", box+`.value === "typed in the terminal" && !document.querySelector(".pane .slash.recall")`)
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "")`)

	// A long paste is held as Claude Code's terminal shows it, and sent whole.
	p.do(`smoke.fill("Message Claude Code in check the reconnect test", "")`)
	p.do(`(() => {
  const data = new DataTransfer();
  data.setData("text/plain", ["first pasted line", "second pasted line", "third pasted line", "fourth pasted line"].join("\n"));
  ` + box + `.focus();
  ` + box + `.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }));
})()`)
	p.until("the paste held as a placeholder", box+`.value === "[Pasted text #1 +3 lines]"`)
	// Undo takes the paste back out, by its key and from the menu bar.
	undo := func(again bool) {
		p.do(fmt.Sprintf(box+`.dispatchEvent(new KeyboardEvent("keydown", { key: "z", metaKey: true, shiftKey: %t, bubbles: true, cancelable: true }))`, again))
	}
	undo(false)
	p.until("the paste undone", box+`.value === ""`)
	undo(true)
	p.until("the paste back again", box+`.value === "[Pasted text #1 +3 lines]"`)
	p.do(box + `.focus(); ` + box + `.setSelectionRange(99, 99); document.execCommand("insertText", false, " too")`)
	p.until("words typed after it", box+`.value === "[Pasted text #1 +3 lines] too"`)
	p.do(`document.execCommand("undo")`)
	p.until("only the words undone", box+`.value === "[Pasted text #1 +3 lines]"`)
	p.do(`smoke.submit(` + box + `)`)
	p.until("the paste sent whole", `[...document.querySelectorAll(".pane .chat .item.user")].some((item) => item.innerText.includes("fourth pasted line"))`)

	// Small trackpad steps must accumulate even when they start at the very bottom.
	p.until("a scrollable conversation", `document.querySelector(".pane .chat").scrollTop > 10`)
	if moved := p.read(`(async () => {
  const chat = document.querySelector(".pane .chat");
  const start = chat.scrollTop;
  for (let i = 0; i < 3; i++) {
    chat.scrollBy(0, -2);
    await new Promise(resolve => setTimeout(resolve, 80));
  }
  const distance = start - chat.scrollTop;
  chat.scrollTop = chat.scrollHeight;
  return distance;
})()`); moved != "6" {
		t.Errorf("three small steps moved the conversation %s pixels, want 6", moved)
	}

	// Growing and shrinking the composer across new lines keeps a bottom-pinned
	// conversation scrolled to the end instead of hiding the latest reply behind it.
	if gap := p.read(`(async () => {
  const chat = document.querySelector(".pane .chat");
  const wait = () => new Promise(resolve => setTimeout(resolve, 60));
  chat.scrollTop = chat.scrollHeight;
  await wait();
  let worst = 0;
  let jumped = false;
  let value = "";
  for (let i = 1; i <= 8; i++) {
    value += (i === 1 ? "line 1" : "\nline " + i);
    smoke.fill("Message Claude Code in check the reconnect test", value);
    await wait();
    const left = Math.round(chat.scrollHeight - chat.scrollTop - chat.clientHeight);
    if (left > worst) worst = left;
    if (document.querySelector(".pane .latest")) jumped = true;
  }
  smoke.fill("Message Claude Code in check the reconnect test", "line 1\nline 2");
  await wait();
  smoke.fill("Message Claude Code in check the reconnect test", "line 1\nline 2\nline 3\nline 4\nline 5\nline 6\nline 7\nline 8");
  await wait();
  const afterShrink = Math.round(chat.scrollHeight - chat.scrollTop - chat.clientHeight);
  if (afterShrink > worst) worst = afterShrink;
  if (document.querySelector(".pane .latest")) jumped = true;
  smoke.fill("Message Claude Code in check the reconnect test", "");
  await wait();
  return worst + "/" + jumped;
})()`); gap != `"0/false"` && gap != `"1/false"` {
		t.Errorf("growing the composer left the conversation %s (px from bottom / Jump to latest shown), want 0/false", gap)
	}

	// What was sent from Relay is in Claude Code's own history, for its terminal to recall.
	if kept, err := os.ReadFile(typed); err != nil || !strings.Contains(string(kept), `"display":"check the reconnect test"`) || !strings.Contains(string(kept), `"display":"edit the notes"`) {
		t.Errorf("Claude Code's history holds %s, %v, want the messages sent from Relay", kept, err)
	}

	// The provider changed a file. The folder is not a repository, and the inspector says so.
	p.until("the note about Git", `smoke.text(".inspect p").some((line) => line.startsWith("This folder is not a Git repository"))`)

	// Rename from the inspector.
	p.do(`smoke.click("Rename")`)
	p.until("the rename form", `document.querySelector("dialog[open]")`)
	p.do(`smoke.fill("Title", "Reconnect test"); smoke.submit(smoke.field("Title"))`)
	p.until("the new title everywhere", `smoke.text(".session b").includes("Reconnect test") && document.querySelector(".crumb b").textContent === "Reconnect test" && !document.querySelector("dialog[open]")`)

	// A second session beside it, then both on screen in a split.
	p.do(`smoke.command("new-session")`)
	p.until("the New session form again", `document.querySelector("h1")?.textContent === "New session in Atlas"`)
	p.do(`smoke.click("Codex"); `)
	p.until("Codex chosen", `document.querySelector('[aria-label="What should Codex work on?"]')`)
	p.do(`smoke.fill("What should Codex work on?", "review the change"); smoke.submit(smoke.field("What should Codex work on?"))`)
	p.until("two sessions, newest updated at the top", `smoke.text(".session b").join() === "review the change,Reconnect test"`)
	// The split is offered once the second session is known to the open one.
	p.until("the split offered", `[...document.querySelectorAll("button")].some((b) => b.getAttribute("aria-label") === "Split view" || b.textContent.trim() === "Split view")`)
	p.do(`smoke.click("Split view")`)
	p.until("two panes", `document.querySelectorAll(".pane").length === 2 && !document.querySelector(".inspect")`)
	// Only the second pane has a Focus button, and the two headings are level all the same.
	if tops := p.read(`smoke.button("Focus") && [...document.querySelectorAll(".panehead")].map((h) => Math.round(h.getBoundingClientRect().height) + "/" + Math.round(h.querySelector("strong").getBoundingClientRect().top)).join(" ")`); !level(tops) {
		t.Errorf("the split's headings are not level: %s (height/top of each)", tops)
	}
	// A split has no Delegate button, and no divider is left standing where it was.
	if stray := p.read(`[...document.querySelectorAll(".toolbar .separator")].filter((line) => !line.previousElementSibling?.classList.contains("pill")).length`); stray != "0" {
		t.Errorf("%s dividers in the toolbar divide nothing", stray)
	}
	p.do(`smoke.click("Close split")`)
	p.until("one pane and the inspector back", `document.querySelectorAll(".pane").length === 1 && document.querySelector(".inspect")`)

	// The system draws the window's buttons over the top left corner, whatever
	// the width. In a narrow window the name still starts to their right, the
	// sidebar's top line still fits, and a split's headings stay on one line.
	p.size(900, 800)
	if got := p.read(clearOfTheLights(".wordmark")); got != `"clear"` {
		t.Errorf("the sidebar's top line in a narrow window: %s", got)
	}
	p.do(`smoke.click("Split view")`)
	p.until("two panes in a narrow window", `document.querySelectorAll(".pane").length === 2`)
	if tops := p.read(`[...document.querySelectorAll(".panehead")].map((h) => Math.round(h.getBoundingClientRect().height) + "/" + Math.round(h.querySelector("strong").getBoundingClientRect().top)).join(" ")`); !level(tops) {
		t.Errorf("the narrow split's headings are not level: %s (height/top of each)", tops)
	}
	// The message field says why it is held, and in a pane this narrow the line is cut with dots.
	// The page cannot ask for a placeholder's computed style, so the rule that styles this field's is read.
	if cut := p.read(`(() => {
  const box = document.querySelector(".pane .composer textarea");
  const rules = [...document.styleSheets].flatMap((sheet) => [...sheet.cssRules]).filter((rule) => rule.selectorText?.endsWith("::placeholder") && box.matches(rule.selectorText.slice(0, -"::placeholder".length)));
  return rules.map((rule) => rule.style.whiteSpace + "/" + rule.style.textOverflow).join(" ");
})()`); cut != `"nowrap/ellipsis"` {
		t.Errorf("a long line in the message field is cut with %s, want it on one line and cut with an ellipsis", cut)
	}
	p.do(`smoke.click("Close split")`)
	p.until("one pane again", `document.querySelectorAll(".pane").length === 1`)
	// With the sidebar hidden the buttons sit over the toolbar: what it holds
	// starts to their right, and its middle is on their line.
	for _, width := range []int{900, 1440} {
		p.size(width, 800)
		p.do(`smoke.click("Hide sidebar")`)
		p.until("the sidebar gone", `!document.querySelector(".rail") && smoke.button("Show sidebar")`)
		if got := p.read(clearOfTheLights(".toolbar")); got != `"clear"` {
			t.Errorf("the toolbar with the sidebar hidden, %d wide: %s", width, got)
		}
		p.do(`smoke.click("Show sidebar")`)
		p.until("the sidebar back", `document.querySelector(".rail")`)
	}
	p.size(1440, 900)

	// The Focus view swaps the sidebar for icons and the inspector for a line. The icons keep clear of the
	// window buttons, say whose they are, and open their sessions.
	p.do(`smoke.command("toggle-focus")`)
	p.until("the Focus view", `document.querySelectorAll(".strip .spots .spot").length === 2 && !document.querySelector(".rail") && !document.querySelector(".inspect")`)
	if got := p.read(`document.querySelector(".strip nav").getBoundingClientRect().top >= 45 && document.querySelector(".toolbar").getBoundingClientRect().left >= 71`); got != "true" {
		t.Error("the Focus view's icons or its toolbar are under the window buttons")
	}
	other := p.read(`document.querySelector(".crumb b").textContent === "Reconnect test" ? "review the change" : "Reconnect test"`)
	p.do(`document.querySelector('.strip [aria-label^=' + JSON.stringify(` + other + `) + ']').click()`)
	p.until("the other session, from its icon", `document.querySelector(".crumb b").textContent === `+other+` && document.querySelector('.strip .spots [aria-current]').getAttribute("aria-label").startsWith(`+other+`)`)
	// The inspector can still be called for, and leaving puts everything back.
	p.do(`smoke.command("toggle-inspector")`)
	p.until("the inspector in the Focus view", `document.querySelector(".inspect") && document.querySelector(".strip")`)
	p.do(`smoke.command("toggle-inspector")`)
	p.until("the line again", `!document.querySelector(".inspect")`)
	p.do(`smoke.command("toggle-focus")`)
	p.until("the sidebar and the inspector back", `document.querySelector(".rail") && document.querySelector(".inspect") && !document.querySelector(".strip")`)

	// Search finds a session by its words and opens it.
	p.do(`smoke.command("search")`)
	p.until("the search box", `document.querySelector('dialog[open] [aria-label="Search sessions"]')`)
	p.do(`smoke.fill("Search sessions", "reconnect")`)
	p.until("one match", `smoke.text(".searchResult").length === 1`)
	p.do(`document.querySelector(".searchResult").click()`)
	p.until("the found session on screen", `document.querySelector(".crumb b").textContent === "Reconnect test" && !document.querySelector("dialog[open]")`)
	// Coming back to a session repaints its screen from the core without reordering the sidebar.
	p.until("its screen again", `smoke.screen().includes("heard edit the notes")`)
	if order := p.read(`smoke.text(".session b").join()`); order != `"review the change,Reconnect test"` {
		t.Errorf("opening an older session reordered the sidebar to %s", order)
	}
	// Messaging the older session moves it to the top of the sidebar.
	p.do(`smoke.fill("Message Claude Code in Reconnect test", "bump older session"); smoke.submit(smoke.field("Message Claude Code in Reconnect test"))`)
	p.until("the messaged session moved to the top", `smoke.text(".session b").join() === "Reconnect test,review the change"`)
	p.until("the reply on screen", `smoke.screen().includes("heard bump older session")`)

	// The theme switches and is remembered.
	p.do(`smoke.click("Switch theme")`)
	p.do(pickTheme("Paper"))
	p.until("the Paper theme", `document.body.classList.contains("light") && smoke.button("Switch theme").textContent.includes("Paper")`)
	if saved := p.read(`JSON.parse(localStorage.getItem("relay.layout.v1")).theme`); saved != `"paper"` {
		t.Errorf("the remembered theme is %s", saved)
	}
	// The conversation changes with the window around it: nothing in it is
	// still painted in Midnight's page colour, which is #10121e.
	p.until("the conversation", `document.querySelector(".pane .chat .item")`)
	if chat := p.read(`(() => {
  const page = getComputedStyle(document.querySelector(".surface")).backgroundColor;
  const inside = [...document.querySelectorAll(".pane .chat, .pane .chat *")].map((part) => getComputedStyle(part).backgroundColor).filter((colour) => colour === "rgb(16, 18, 30)");
  return inside.length ? "it is painted " + inside[0] + " on a page that is " + page : "paper";
})()`); chat != `"paper"` {
		t.Errorf("the conversation after the switch to Paper: %s", chat)
	}

	// Ending a session asks first, then stops its program and takes it out of the sidebar.
	p.do(`smoke.click("End session")`)
	p.until("the question", `document.querySelector("dialog[open] h2")?.textContent === "End this session?"`)
	p.do(`[...document.querySelectorAll("dialog[open] button")].find((b) => b.textContent.trim() === "End session").click()`)
	p.until("one session left", `smoke.text(".session b").join() === "review the change" && !document.querySelector("dialog[open]")`)
	client := core.Dial(ctx, t)
	defer client.Close()
	live, err := client.List(ctx, nil)
	if err != nil || len(live) != 1 {
		t.Errorf("after ending one of two sessions the core runs %d programs, %v; want 1", len(live), err)
	}
	if notes, err := os.ReadFile(filepath.Join(want, "notes.txt")); err != nil || !strings.Contains(string(notes), "changed by the provider") {
		t.Errorf("the file the provider changed: %q, %v", notes, err)
	}

	// The remaining program dies on its own. The session stays, says so, and
	// can start again. It has nothing to resume: the stand-in never names a conversation.
	if err := syscall.Kill(live[0].PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	p.until("the stopped session", `document.querySelector(".gone .callout")?.textContent.includes("stopped by signal 9") && smoke.text(".session .mark em").includes("Stopped")`)
	if held := p.read(`document.querySelector(".pane .composer textarea").placeholder`); held != `"Not running"` {
		t.Errorf("with its program gone, the message box says %s", held)
	}
	p.do(`smoke.click("Start again")`)
	p.until("the session running again", `smoke.screen().includes("Trust this folder?") && !document.querySelector(".gone")`)
	again, err := client.List(ctx, nil)
	if err != nil || len(again) != 1 || again[0].PID == live[0].PID {
		t.Fatalf("after starting again the core runs %+v, %v; want one new program", again, err)
	}

	// An existing folder is opened in place. It is a Git repository with a change in it.
	project := filepath.Join(home, "old-project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", project, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "feat/import")
	if err := os.WriteFile(filepath.Join(project, "plan.md"), []byte("first line\nsecond line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "start")
	if err := os.WriteFile(filepath.Join(project, "plan.md"), []byte("first line\nsecond line, revised\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.do(`smoke.click("New workspace")`)
	p.until("the workspace form", `document.querySelector("dialog[open] #workspaceForm")`)
	p.do(`[...document.querySelectorAll('dialog[open] input[type=radio]')][1].click()`)
	p.until("the existing folder form", `smoke.button("Open workspace")`)
	p.do(fmt.Sprintf(`smoke.fill("Folder path", %q)`, filepath.Join(home, "nowhere")))
	p.until("the path preview", `document.querySelector(".pathBox output").textContent.endsWith("/nowhere")`)
	p.do(`smoke.click("Open workspace")`)
	p.until("the refusal of a folder that is not there", `document.querySelector("#hint").textContent === "That folder does not exist."`)
	p.do(fmt.Sprintf(`smoke.fill("Folder path", %q)`, project))
	p.until("the path preview", `document.querySelector(".pathBox output").textContent.endsWith("/old-project") && !smoke.button("Open workspace").disabled`)
	p.do(`smoke.click("Open workspace")`)
	p.until("the opened workspace", `smoke.text(".group .folder").includes("old-project") && document.querySelector("h1")?.textContent === "New session in old-project"`)
	if entries, err := os.ReadDir(project); err != nil || len(entries) != 2 {
		t.Errorf("opening a folder changed what is in it: %v, %v", entries, err)
	}
	p.do(`smoke.click("Claude Code")`)
	p.until("Claude Code chosen", `document.querySelector('[aria-label="What should Claude Code work on?"]')`)
	// Each workspace is trusted by itself: trusting Atlas said nothing about this folder.
	p.trust()
	// A session that may write gets a folder of its own unless the person
	// says otherwise. This one works in the checkout, beside the person's edit.
	p.until("its own folder offered and on", `document.querySelector(".start .ownfolder input")?.checked === true`)
	p.do(`document.querySelector(".start .ownfolder input").click()`)
	p.until("its own folder turned off", `document.querySelector(".start .ownfolder input")?.checked === false && smoke.text(".start .ownfolder small").some((line) => line.startsWith("Edits land in your checkout"))`)
	p.do(`smoke.fill("What should Claude Code work on?", "tidy the plan"); smoke.submit(smoke.field("What should Claude Code work on?"))`)
	p.until("the session with its branch", `smoke.text(".session.on small").some((line) => line.startsWith("feat/import ·"))`)
	p.until("the changed files folded away", `smoke.text(".inspect .fold").some((line) => line.includes("1 file")) && !document.querySelector(".inspect button.file")`)
	p.do(`document.querySelector(".inspect .fold").click()`)
	p.until("the changed file in the inspector", `smoke.text(".inspect button.file").some((line) => line.includes("plan.md") && line.includes("+1") && line.includes("−1"))`)
	p.do(`document.querySelector(".inspect button.file").click()`)
	p.until("the file's diff", `smoke.text("dialog[open] .diff .plus").some((line) => line.includes("second line, revised")) && smoke.text("dialog[open] .diff .minus").length === 1`)
	p.do(`smoke.click("Done")`)

	// Quit the app and open it again. The sessions kept running, the window
	// comes back to the session it was on, and its screen is repainted.
	// The person was away for twenty minutes by then, so Home comes first.
	p.do(`localStorage.setItem("relay.away.v1", JSON.stringify({here: Date.now() - 20 * 60000}))`)
	before, err := client.List(ctx, nil)
	if err != nil || len(before) != 2 {
		t.Fatalf("before quitting the core runs %d programs, %v; want 2", len(before), err)
	}
	quit()
	support := filepath.Join(dir, "support")
	if err := crash.Capture(support, "panic: private prompt\n\t/Users/sam/Relay/internal/app/app.go:43"); err != nil {
		t.Fatal(err)
	}
	p, quit = launch(t, ctx, program, env, false)
	defer quit()
	p.until("the crash banner", `smoke.button("Review report") && smoke.button("Open GitHub issue")`)
	p.do(`smoke.click("Review report")`)
	p.until("the scrubbed report", `document.querySelector("#crashReport:not([hidden]) pre")?.textContent.includes("internal/app/app.go:43")`)
	if got := p.read(`document.querySelector("#crashReport pre").textContent`); strings.Contains(got, "private") || strings.Contains(got, "/Users/") {
		t.Error("the report displayed private text")
	}
	p.do(`smoke.click("Dismiss")`)
	p.until("the banner to close", `!document.querySelector(".crashBanner")`)
	if crash.Latest(support) != nil {
		t.Error("a dismissed report is still pending")
	}
	p.until("the same sessions after reopening", `smoke.text(".session b").join() === "review the change,tidy the plan"`)
	p.until("what happened since the person left", `document.querySelector(".crumb b").textContent === "Home" && document.querySelector("h1").textContent === "2 need you" && [...document.querySelectorAll(".homerow")].filter((row) => row.querySelector(".fresh")).map((row) => row.querySelector("h3 button").textContent).sort().join() === "review the change,tidy the plan"`)
	p.until("the changed file named", `[...document.querySelectorAll(".homerow")].some((row) => row.querySelector("h3 button").textContent === "tidy the plan" && row.querySelector(".fresh").textContent === "New · 1 file" && row.querySelector(".fresh").title.endsWith("plan.md"))`)
	p.do(`smoke.click("Back to workspace")`)
	p.until("the session it was on", `document.querySelector(".crumb b").textContent === "tidy the plan" && document.querySelector(".pane .chat")`)
	// That screen opened before this test could stand in for the hidden
	// window's animation frames, so look at each session's screen afresh.
	p.do(`[...document.querySelectorAll(".session")][0].click()`)
	p.until("the other session's screen, repainted from the core", `document.querySelector(".crumb b").textContent === "review the change" && smoke.screen().includes("Trust this folder?")`)
	p.do(`[...document.querySelectorAll(".session")][1].click()`)
	p.until("the first session's screen, repainted from the core", `document.querySelector(".crumb b").textContent === "tidy the plan" && smoke.screen().includes("Trust this folder?")`)
	if theme := p.read(`document.body.classList.contains("light")`); theme != "true" {
		t.Error("the theme was not remembered across a restart")
	}
	after, err := client.List(ctx, nil)
	if err != nil || len(after) != 2 {
		t.Fatalf("after reopening the core runs %d programs, %v; want the same 2", len(after), err)
	}
	pids := func(list []terminal.Terminal) string {
		var out []string
		for _, one := range list {
			out = append(out, fmt.Sprint(one.PID))
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	if pids(before) != pids(after) {
		t.Errorf("reopening the window restarted a program: %s became %s", pids(before), pids(after))
	}

	// Home shows what each session asks, and an answer given there reaches the
	// provider that asked and no other.
	p.do(`document.querySelector(".rail nav button").click()`)
	card := `[...document.querySelectorAll(".homerow.asks")].find((one) => one.querySelector("h3 button").textContent === "tidy the plan")`
	p.until("both approvals on Home", `document.querySelectorAll('.homerow.asks button[data-option="allow"]:enabled').length === 2 && `+card)
	p.do(card + `.querySelector('button[data-option="allow"]').click()`)
	p.until("only the other one still waiting", `document.querySelector("h1").textContent === "1 needs you" && smoke.text(".home .sum")[0].startsWith("1 at rest") && smoke.text(".homerow.asks h3 button").join() === "review the change"`)
	p.do(`[...document.querySelectorAll(".homerow h3 button")].find((b) => b.textContent === "tidy the plan").click()`)
	p.until("the answered session, at work on its message", `document.querySelector(".crumb b").textContent === "tidy the plan" && smoke.screen().includes("Allowed") && smoke.screen().includes("heard tidy the plan")`)

	// A workspace with sessions cannot be removed: the form says to end them first.
	p.do(`document.querySelector(".folderline .forget").click()`)
	p.until("the form that refuses", `document.querySelector("dialog[open] h2")?.textContent === "Remove Atlas?" && smoke.button("Remove workspace").disabled && smoke.text("dialog[open] .problem").join().startsWith("End its session first.")`)
	p.do(`smoke.click("Keep workspace")`)
	p.until("the form closed", `!document.querySelector("dialog[open]")`)
	// One without sessions leaves the sidebar, and its folder stays as it is.
	notes := filepath.Join(home, "notes")
	if err := os.MkdirAll(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(notes, "todo.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.do(`document.querySelector(".rail .create").click()`)
	p.until("the workspace form", `document.querySelector("dialog[open] #workspaceForm")`)
	p.do(`[...document.querySelectorAll('dialog[open] input[type=radio]')][1].click()`)
	p.until("the existing folder form", `smoke.button("Open workspace")`)
	p.do(fmt.Sprintf(`smoke.fill("Folder path", %q)`, notes))
	p.until("the folder accepted", `!smoke.button("Open workspace").disabled`)
	p.do(`smoke.click("Open workspace")`)
	p.until("the second workspace", `smoke.text(".folderline .folder span").join() === "Atlas,old-project,notes"`)
	p.until("its New session form ready to type into", `document.querySelector("h1")?.textContent === "New session in notes" && document.activeElement?.id === "firstMessage"`)
	p.do(`[...document.querySelectorAll(".folderline .forget")][2].click()`)
	p.until("the form that asks", fmt.Sprintf(`document.querySelector("dialog[open] h2")?.textContent === "Remove notes?" && !smoke.button("Remove workspace").disabled && document.querySelector("dialog[open] code").textContent === %q`, notes))
	p.do(`smoke.click("Remove workspace")`)
	p.until("the workspace gone from the sidebar", `!document.querySelector("dialog[open]") && smoke.text(".folderline .folder span").join() === "Atlas,old-project"`)
	if kept, err := os.ReadFile(filepath.Join(notes, "todo.txt")); err != nil || string(kept) != "keep" {
		t.Errorf("the removed workspace's file: %q, %v; want it untouched", kept, err)
	}
}

// worker is a stand-in for a coding tool that may be given a task. It shows
// what Relay told it about itself, reports its status to the core as the real
// ones do, and after its first message a worker stays at work on its task.
// It never reports on the task itself: the test does, with the relay command
// the first message names.
const worker = `#!/bin/sh
say() { printf '\033]7501;state=%s\033\\' "$1"; }
echo "session=$RELAY_SESSION"
echo "task=$RELAY_TASK"
echo "attempt=$RELAY_ATTEMPT"
echo "db=${RELAY_DB##*/} notify=${RELAY_NOTIFY##*/}"
say idle
while IFS= read -r line; do
  say working
  if [ -z "$RELAY_TASK" ]; then echo "heard $line"; say idle; fi
done
`

// TestADelegationFromTheWindowToItsReportInTheInbox delegates a task from a
// session's toolbar and follows it through the real window: the worker under
// its parent, its one first message, its report through the relay command
// arriving in the Inbox without a reload, once however often it is sent, and
// a failed task that can be retried. The providers are stand-ins.
//
// It builds the pages with npm, so it runs only when RELAY_PROOF_WAILS is set.
func TestADelegationFromTheWindowToItsReportInTheInbox(t *testing.T) {
	if os.Getenv("RELAY_PROOF_WAILS") == "" {
		t.Skip("set RELAY_PROOF_WAILS=1 to run the window test")
	}
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	dir := t.TempDir()
	program, reporter := build(t, ctx)
	providers := filepath.Join(dir, "providers")
	if err := os.MkdirAll(providers, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(providers, name), []byte(worker), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The socket the reporter tells the app on lives here, so the path must be short.
	support, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(support) })
	env := append(os.Environ(), "RELAY_SMOKE_SUPPORT="+support, "RELAY_SMOKE_SOCKET="+core.Socket,
		"RELAY_SMOKE_PROVIDERS="+providers, "RELAY_SMOKE_HOST="+standIn(t, ctx), "RELAY_SMOKE_CHATS="+chats(t), "RELAY_SMOKE_HOME="+home, "RELAY_REPORTER="+reporter)
	p, quit := launch(t, ctx, program, env, true)
	defer quit()

	// said reads the session's screen for what the stand-in was told about itself.
	said := func(name string) string {
		t.Helper()
		var screen string
		if err := json.Unmarshal([]byte(p.read(`smoke.screen()`)), &screen); err != nil {
			t.Fatal(err)
		}
		found := regexp.MustCompile(`(?m)\b` + name + `=(\S*)`).FindStringSubmatch(screen)
		if found == nil {
			t.Fatalf("the stand-in never showed its %s; its screen:\n%s", name, screen)
		}
		return found[1]
	}
	// report runs the relay command as the worker on screen would from its
	// shell, with the environment Relay gave that worker.
	report := func(as []string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, reporter, args...)
		cmd.Env = append(os.Environ(), as...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("relay %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	// delegate fills in the Delegate form from the parent's toolbar and sends
	// it, then returns the environment the new worker shows it was given.
	delegate := func(task, title string) []string {
		t.Helper()
		p.do(`[...document.querySelectorAll(".session:not(.child)")][0].click()`)
		p.until("the Delegate button on the parent", `document.querySelector(".toolbar .pill")?.textContent.trim() === "Delegate"`)
		p.do(`document.querySelector(".toolbar .pill").click()`)
		p.until("the Delegate form", `document.querySelector("dialog[open] h2")?.textContent === "Delegate a task"`)
		p.do(fmt.Sprintf(`smoke.fill("Task and acceptance criteria", %q); smoke.submit(smoke.field("Task and acceptance criteria"))`, task))
		p.until("the worker on screen", fmt.Sprintf(`!document.querySelector("dialog[open]") && document.querySelector(".crumb b").textContent === %q`, title))
		p.until("what the worker was told about itself", `/\btask=\S/.test(smoke.screen()) && /\bnotify=\S/.test(smoke.screen())`)
		if files := said("db") + " " + said("notify"); files != "relay.db n.sock" {
			t.Errorf("the worker was pointed at %s, want Relay's database and the app's socket", files)
		}
		return []string{
			"RELAY_SESSION=" + said("session"), "RELAY_TASK=" + said("task"), "RELAY_ATTEMPT=" + said("attempt"),
			"RELAY_DB=" + filepath.Join(support, "relay.db"), "RELAY_NOTIFY=" + filepath.Join(support, "n.sock"),
		}
	}

	// The Inbox's button in the sidebar carries the unread count beside its name.
	const openInbox = `[...document.querySelectorAll(".rail nav button")].find((b) => b.textContent.startsWith("Inbox")).click()`

	// A workspace in a plain folder, and a session in it to delegate from.
	p.until("the first screen", `document.querySelector("h1")?.textContent === "Open a workspace"`)
	p.do(`smoke.click("New workspace")`)
	p.until("the workspace form", `document.querySelector("dialog[open] #workspaceForm")`)
	p.do(`smoke.fill("Create in", "~/Developer"); smoke.fill("Workspace name", "Atlas")`)
	p.until("the folder preview", `!smoke.button("Create workspace").disabled`)
	p.do(`smoke.click("Create workspace")`)
	p.until("the New session form", `document.querySelector("h1")?.textContent === "New session in Atlas"`)
	p.trust()
	p.do(`smoke.fill("What should Claude Code work on?", "plan the parser"); smoke.submit(smoke.field("What should Claude Code work on?"))`)
	p.until("the parent's first message on its screen", `smoke.screen().includes("heard plan the parser")`)

	// Nothing was delegated yet: the Inbox is there, empty, with no badge.
	if nav := p.read(`smoke.text(".rail nav button").join("|")`); !strings.Contains(nav, "Inbox") || p.read(`document.querySelector(".rail .badge")`) != "null" {
		t.Errorf("before any delegation the sidebar offers %s", nav)
	}
	p.do(openInbox)
	p.until("the empty Inbox", `document.querySelector(".page h1")?.textContent === "Inbox empty" && !document.querySelector(".event") && document.querySelector(".crumb b").textContent === "Inbox"`)
	p.do(`smoke.click("Back to workspace")`)

	// A task that writes needs a worktree, and this folder is no repository.
	// Go refuses, and the form says why and stays open.
	p.until("the Delegate button", `document.querySelector(".toolbar .pill")?.textContent.trim() === "Delegate"`)
	p.do(`document.querySelector(".toolbar .pill").click()`)
	p.until("the Delegate form", `document.querySelector("dialog[open] h2")?.textContent === "Delegate a task"`)
	if offered := p.read(`smoke.field("Provider").value + "|" + [...smoke.field("Provider").options].map((o) => o.disabled).join()`); offered != `"codex|false,false,true"` {
		t.Errorf("the form offers %s, want Codex first and Antigravity, which is not installed, out of reach", offered)
	}
	p.do(`document.querySelectorAll("dialog[open] input[type=radio]")[1].click()`)
	p.do(`smoke.fill("Task and acceptance criteria", "Fix the parser."); smoke.submit(smoke.field("Task and acceptance criteria"))`)
	p.until("the refusal under the form", `document.querySelector("dialog[open] .problem")?.textContent.startsWith("This workspace is not a Git repository")`)
	if sessions := p.read(`smoke.text(".session b").length`); sessions != "1" {
		t.Errorf("a refused delegation left %s sessions, want only the parent", sessions)
	}
	p.do(`smoke.click("Cancel")`)
	p.until("the form closed", `!document.querySelector("dialog[open]")`)

	// A task that only reads. Its worker appears under the parent and is on screen.
	first := delegate("Review the parser.\nReport what it misses.", "Review the parser.")
	p.until("the worker nested under its parent", `smoke.text(".session b").join() === "plan the parser,Review the parser." && [...document.querySelectorAll(".session")].map((row) => row.classList.contains("child")).join() === "false,true"`)
	if label := p.read(`document.querySelector(".session.child").getAttribute("aria-label")`); !strings.Contains(label, "Codex · Delegated by plan the parser") {
		t.Errorf("the worker's row is labelled %s", label)
	}
	p.until("who delegated, in the pane's head", `document.querySelector(".panehead .muted").textContent.endsWith("Delegated by plan the parser")`)
	if pill := p.read(`document.querySelector(".toolbar .pill")`); pill != "null" {
		t.Error("a worker is offered Delegate, and a delegation cannot delegate further")
	}
	// The first message is the task and how to report on it, typed once.
	p.until("the worker's first message", `smoke.screen().includes("Relay gave you this task") && smoke.screen().replace(/\s+/g, "").includes("taskcomplete")`)
	p.until("the worker at work, marked as a delegation", `document.querySelector(".session.child .mark.worker")`)
	p.until("the way back to the parent", `smoke.text(".inspect .owner").includes("Parent session") && smoke.button("Open plan the parser")`)
	p.do(`smoke.click("Open plan the parser")`)
	p.until("the task among the parent's delegations", `document.querySelector(".crumb b").textContent === "plan the parser" && smoke.button("Open Review the parser. · Working")`)

	// The worker reports as its first message told it to. The window is on
	// the parent's session and is not reloaded: the badge appears by itself.
	if out := report(first, "task", "complete", "The parser misses empty input."); !strings.HasPrefix(out, "Recorded the result for task ") {
		t.Errorf("relay task complete printed %q", out)
	}
	p.until("the unread badge", `document.querySelector(".rail .badge")?.textContent === "1"`)
	p.until("the finished task among the parent's delegations", `smoke.button("Open Review the parser. · Complete")`)
	p.do(openInbox)
	p.until("one item in the Inbox", `smoke.text(".event h3").join("|") === "Review the parser. · Complete" && document.querySelector(".page h1").textContent === "Inbox 1 unread"`)
	if item := p.read(`document.querySelector(".event p").textContent + "|" + document.querySelector(".event small").textContent`); !strings.HasPrefix(item, `"The parser misses empty input.|Atlas / plan the parser · Codex · `) || !strings.HasSuffix(item, `ago · Unread"`) {
		t.Errorf("the item reads %s", item)
	}
	if actions := p.read(`smoke.text(".event button").join("|")`); actions != `"Open delegation|Open parent|Mark read"` {
		t.Errorf("the item offers %s", actions)
	}

	// Unsure of its first report, the worker sends it again. Still one item.
	if out := report(first, "task", "complete", "The parser misses empty input."); !strings.Contains(out, "Nothing changed") {
		t.Errorf("a repeated report printed %q", out)
	}
	// Nothing announces a report that changed nothing, so look at the
	// database first and give the window a moment before looking at it.
	store, err := storage.Open(ctx, filepath.Join(support, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if stored, err := store.Inbox(ctx, ""); err != nil || len(stored) != 1 {
		t.Fatalf("the database holds %+v, %v; want one item", stored, err)
	}
	time.Sleep(time.Second)
	if shown := p.read(`document.querySelectorAll(".event").length + " items, badge " + document.querySelector(".rail .badge")?.textContent`); shown != `"1 items, badge 1"` {
		t.Errorf("after the same report twice the window shows %s", shown)
	}

	// Reading it takes the badge away. The item stays.
	p.do(`smoke.click("Mark read")`)
	p.until("the item read", `!document.querySelector(".rail .badge") && document.querySelector(".page h1").textContent === "Inbox all read" && smoke.button("All read").disabled && !smoke.button("Mark read")`)
	if meta := p.read(`document.querySelector(".event small").textContent`); strings.Contains(meta, "Unread") {
		t.Errorf("a read item still says %s", meta)
	}
	// The item leads to its parent and to its worker.
	p.do(`smoke.click("Open parent")`)
	p.until("the parent session", `document.querySelector(".crumb b").textContent === "plan the parser" && document.querySelector(".pane")`)

	// A second task fails. Its report arrives unread, and offers a retry.
	second := delegate("Profile the importer.", "Profile the importer.")
	if out := report(second, "task", "fail", "The fixture is missing."); !strings.HasPrefix(out, "Recorded the failure for task ") {
		t.Errorf("relay task fail printed %q", out)
	}
	p.until("the unread badge again", `document.querySelector(".rail .badge")?.textContent === "1"`)
	p.do(openInbox)
	p.until("the failure above the result", `smoke.text(".event h3").join("|") === "Profile the importer. · Failed|Review the parser. · Complete"`)
	if actions := p.read(`smoke.text(".event:first-child button").join("|")`); actions != `"Open delegation|Retry|Open parent|Mark read"` {
		t.Errorf("the failure offers %s", actions)
	}
	// The failed worker's program still runs, and a task never has two workers.
	p.do(`smoke.click("Retry")`)
	p.until("why it cannot be retried yet", `document.querySelector(".event .problem")?.textContent === "The task's worker is still running. End its session, then retry."`)
	p.do(`smoke.click("Open delegation")`)
	p.until("the failed worker on screen, its report read", `document.querySelector(".crumb b").textContent === "Profile the importer." && !document.querySelector(".rail .badge")`)
	p.do(`smoke.click("End session")`)
	p.until("the question", `document.querySelector("dialog[open] h2")?.textContent === "End this session?"`)
	p.do(`[...document.querySelectorAll("dialog[open] button")].find((b) => b.textContent.trim() === "End session").click()`)
	p.until("the failed worker gone from the sidebar", `smoke.text(".session b").join() === "plan the parser,Review the parser." && !document.querySelector("dialog[open]")`)
	p.do(openInbox)
	p.until("the failure without its ended worker", `smoke.text(".event:first-child button").join("|") === "Retry|Open parent"`)
	p.do(`smoke.click("Retry")`)
	p.until("a new worker on the same task", `smoke.text(".session b").join() === "plan the parser,Profile the importer.,Review the parser." && document.querySelectorAll(".session.child").length === 2`)
	p.until("the failure settled", `smoke.text(".event:first-child button").join("|") === "Open parent"`)
	failed, err := store.Task(ctx, strings.TrimPrefix(second[1], "RELAY_TASK="))
	if err != nil || failed.State != storage.TaskRunning || failed.Attempt == strings.TrimPrefix(second[2], "RELAY_ATTEMPT=") {
		t.Errorf("the retried task = %+v, %v; want it running on a new attempt", failed, err)
	}
	// The earlier attempt can no longer report, and nothing new reaches the Inbox.
	late := exec.CommandContext(ctx, reporter, "task", "complete", "Found the fixture after all.")
	late.Env = append(os.Environ(), second...)
	if out, err := late.CombinedOutput(); err == nil || !strings.Contains(string(out), "newer attempt") {
		t.Errorf("a late report from the first attempt: %v, %s; want it refused", err, out)
	}
	if stored, err := store.Inbox(ctx, ""); err != nil || len(stored) != 2 {
		t.Errorf("the database holds %+v, %v; want the result and the failure", stored, err)
	}
	// Relay typed nothing but each worker's first message.
	p.do(`[...document.querySelectorAll(".session.child")].find((row) => row.querySelector("b")?.textContent === "Review the parser.").click()`)
	p.until("the first worker's screen again", `document.querySelector(".crumb b").textContent === "Review the parser." && smoke.screen().includes("Relay gave you this task")`)
	var screen string
	if err := json.Unmarshal([]byte(p.read(`smoke.screen()`)), &screen); err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(screen, "Relay gave you this task"); count != 1 {
		t.Errorf("the worker was typed to %d times, want once; its screen:\n%s", count, screen)
	}

	// A session asks to delegate through the command line. This workspace asks
	// the person first, so nothing starts: the request waits in the Inbox.
	before, err := store.Sessions(ctx)
	if err != nil || len(before) == 0 || before[0].Title != "plan the parser" {
		t.Fatalf("sessions = %+v, %v; want the parent first", before, err)
	}
	asked := report([]string{
		"RELAY_SESSION=" + before[0].ID, "RELAY_SOCKET=" + core.Socket, "PATH=" + providers + ":/usr/bin:/bin",
		"RELAY_DB=" + filepath.Join(support, "relay.db"), "RELAY_NOTIFY=" + filepath.Join(support, "n.sock"),
	}, "task", "delegate", "--provider", "codex", "--mode", "read-only", "Check the importer's memory use.")
	if !strings.HasPrefix(asked, "Asked the person to approve this delegation.") {
		t.Fatalf("relay task delegate printed %q, want it to say the request waits", asked)
	}
	p.do(openInbox)
	p.until("the request in the Inbox", `smoke.text(".event h3")[0] === "Check the importer's memory use. · Needs approval" && document.querySelector(".rail .badge")?.textContent === "1"`)
	if waiting, err := store.Sessions(ctx); err != nil || len(waiting) != len(before) {
		t.Fatalf("before the yes there are %d sessions, %v; want the same %d", len(waiting), err, len(before))
	}
	// What the yes would start is all on the request: read only, and in the mode the session named.
	if meta := p.read(`document.querySelector(".event small").textContent`); !strings.Contains(meta, "Read only") || !strings.Contains(meta, "Mode: Read Only") {
		t.Errorf("the request says %s, want its access and the mode it asked for", meta)
	}
	// A request to read in a mode that edits never gets as far as the Inbox.
	refused := exec.CommandContext(ctx, reporter, "task", "delegate", "--provider", "claude", "--mode", "acceptEdits", "Look at the importer.")
	refused.Env = []string{
		"RELAY_SESSION=" + before[0].ID, "RELAY_SOCKET=" + core.Socket, "PATH=" + providers + ":/usr/bin:/bin",
		"RELAY_DB=" + filepath.Join(support, "relay.db"), "RELAY_NOTIFY=" + filepath.Join(support, "n.sock"),
	}
	if out, err := refused.CombinedOutput(); err == nil || !strings.Contains(string(out), "only reads") {
		t.Errorf("asking to read in a mode that edits gave %q, %v; want it refused with the reason", out, err)
	}
	if count := p.read(`smoke.text(".event h3").filter((title) => title.includes("Needs approval")).length`); count != "1" {
		t.Errorf("%s requests wait in the Inbox, want the one", count)
	}
	// Yes starts it, once, and shows the worker.
	p.do(`smoke.click("Approve")`)
	p.until("the approved worker on screen", `document.querySelector(".crumb b").textContent === "Check the importer's memory use." && document.querySelectorAll(".session.child").length === 3`)
	p.do(openInbox)
	p.until("the request answered", `!smoke.text(".event h3").some((title) => title.includes("Needs approval")) && !document.querySelector(".rail .badge")`)
	if after, err := store.Sessions(ctx); err != nil || len(after) != len(before)+1 {
		t.Errorf("after the yes there are %d sessions, %v; want one more than %d", len(after), err, len(before))
	}
}

// limitsHelpers reads the usage views the way a person would: each card and
// each row of the table as the words and colours on it.
const limitsHelpers = `
window.limits = {
  rows(root) {
    return [...root.querySelectorAll(".wrow")].map((row) =>
      [row.querySelector("span").textContent, row.querySelector("b").textContent, row.querySelector("small").textContent, row.className.replace("wrow", "").trim()].join("/"));
  },
  card(card) {
    const chip = card.querySelector(".chip")?.textContent ?? "";
    const title = card.querySelector("h3").textContent.replace(chip, "");
    return [title, chip, card.querySelector(".num")?.textContent ?? "", card.className.replace(/card|stat|quota/g, "").trim(),
      card.querySelector(".group")?.textContent ?? "", card.querySelector(".why")?.textContent ?? "", limits.rows(card).join(";")].join("|");
  },
  cards() {
    return [...document.querySelectorAll(".stats .card")].map(limits.card);
  },
  table() {
    return [...document.querySelectorAll("table.rows tbody tr")].map((tr) =>
      [...tr.cells].map((td) => td.textContent.trim()).join("|") + " #" + (tr.cells[2]?.className ?? "") + " #" + (tr.querySelector(".role")?.className ?? ""));
  },
  legend() {
    return [...document.querySelectorAll(".legend span")].map((entry) => entry.textContent.trim()).join("|");
  },
};
return true;
`

// codexLimits makes the Codex stand-in answer the one question Relay asks
// its app server, as Codex 0.177.4 answers it. It is given the two reset times.
const codexLimits = `if [ "$1" = app-server ]; then
  while read line; do
    case "$line" in
      *'"id":1,'*) echo '{"id":1,"result":{}}' ;;
      *'"id":2,'*) echo '{"id":2,"result":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":92,"windowDurationMins":300,"resetsAt":%d},"secondary":{"usedPercent":60,"windowDurationMins":10080,"resetsAt":%d}}}}' ;;
    esac
  done
  exit 0
fi
`

// TestTheWindowShowsWhatIsLeftOfEachProvider drives the real window over
// stored usage limits. Claude Code's are seeded as its status line would have
// stored them, with the week used up. Codex's are read by the app itself when
// it starts, from a stand-in that answers as Codex's app server does, beside
// a stored count that is no percentage. Antigravity's stand-in fails, and all
// Relay has of it is a stale reading. No real provider is ever run.
//
// It builds the pages with npm, so it runs only when RELAY_PROOF_WAILS is set.
func TestTheWindowShowsWhatIsLeftOfEachProvider(t *testing.T) {
	if os.Getenv("RELAY_PROOF_WAILS") == "" {
		t.Skip("set RELAY_PROOF_WAILS=1 to run the window test")
	}
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	dir := t.TempDir()
	program, reporter := build(t, ctx)
	// The reporter's note to the app goes through a socket under here, so the path must be short.
	support, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(support) })

	now := time.Now()
	providers := filepath.Join(dir, "providers")
	if err := os.MkdirAll(providers, 0o755); err != nil {
		t.Fatal(err)
	}
	codex := strings.Replace(provider, "#!/bin/sh\n", "#!/bin/sh\n"+fmt.Sprintf(codexLimits, now.Add(210*time.Minute).Unix(), now.Add(100*time.Hour+30*time.Minute).Unix()), 1)
	for name, script := range map[string]string{"claude": provider, "codex": codex, "agy": "#!/bin/sh\necho 'not signed in' >&2\nexit 1\n"} {
		if err := os.WriteFile(filepath.Join(providers, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	database := filepath.Join(support, "relay.db")
	store, err := storage.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	seeded := []usage.Reading{
		{Provider: "claude", Account: usage.LocalAccount, Key: usage.FiveHour, Label: "5 hours", Left: 62, Verified: true, Read: now, Reset: now.Add(90 * time.Minute)},
		{Provider: "claude", Account: usage.LocalAccount, Key: usage.Week, Label: "Week", Left: 0, Verified: true, Read: now, Reset: now.Add(50*time.Hour + 30*time.Minute)},
		{Provider: "codex", Account: usage.LocalAccount, Key: "requests", Label: "Requests", Left: 250, Read: now},
		{Provider: "antigravity", Account: usage.LocalAccount, Group: "Gemini Models", Key: usage.Week, Label: "Weekly Limit Remaining", Left: 3, Verified: true,
			Read: now.Add(-30 * time.Minute), Reset: now.Add(60 * time.Hour)},
	}
	if err := store.RecordUsage(ctx, seeded, now); err != nil {
		t.Fatal(err)
	}

	env := append(os.Environ(), "RELAY_SMOKE_SUPPORT="+support, "RELAY_SMOKE_SOCKET="+core.Socket,
		"RELAY_SMOKE_PROVIDERS="+providers, "RELAY_SMOKE_HOST="+standIn(t, ctx), "RELAY_SMOKE_CHATS="+chats(t), "RELAY_SMOKE_HOME="+home, "RELAY_REPORTER="+reporter)
	p, quit := launch(t, ctx, program, env, true)
	defer quit()
	p.do(limitsHelpers)
	// Times left and ages move while the test runs. Only their shape is compared.
	moving := regexp.MustCompile(`\d+h \d+m|\d+m ago|just now`)
	shown := func(expression string) []string {
		t.Helper()
		var out []string
		if err := json.Unmarshal([]byte(moving.ReplaceAllString(p.read(expression), "~")), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	same := func(what string, got, want []string) {
		t.Helper()
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}

	// The Usage page is in the sidebar and opens from there.
	p.until("the first screen", `document.querySelector("h1")?.textContent === "Open a workspace"`)
	p.do(`smoke.click("Usage")`)
	p.until("the Usage page", `document.querySelector(".page h1")?.textContent === "Usage 5-hour window" && document.querySelector(".crumb b").textContent === "Usage"`)
	// Codex's limits are not in the database yet: the app reads them itself when it starts.
	p.until("Codex's limits, read by the app", `limits.cards().some((card) => card.startsWith("Codex|5-hour|8%left"))`)
	p.until("the note that Antigravity could not be read", `limits.cards().some((card) => card.includes("Relay could not read Antigravity"))`)
	same("the cards", shown(`limits.cards()`), []string{
		// The week is used up: it blocks, and the 5-hour window is on hold.
		"Claude Code|Blocked|0%left|blocked|||5-hour/62%/on hold/hold;Week/0%/2d 2h/hit",
		// The count beside Codex's percentages is dim, and neither amber nor red.
		"Codex|5-hour|8%left|low|||5-hour/8%/~/low;Week/40%/4d 4h/;Requests/250/count only/hold off",
		// A stale 3% is no warning, and no number stands in for the allowance.
		"Antigravity||||Gemini Models|Relay could not read Antigravity's limits. It asks again every 5 minutes.|Week/3%/stale/hold off",
	})
	same("the table", shown(`limits.table()`), []string{
		"Claude Code|5-hour window|62%|~|Session · ~|On hold #mono #role hold",
		"|Weekly limit|0%|2d 2h|Session · ~|Blocking #mono red #role block",
		"Codex|5-hour window|8%|~|App server · ~|In charge #mono amber #role",
		"|Weekly limit|40%|4d 4h|App server · ~| #mono #",
		"|Requests limit|250|Unknown|App server · ~|Count only #mono #role hold",
		"Antigravity|Gemini Models · Weekly limit|3%|2d 11h|CLI · ~|Stale #mono #role hold",
	})
	if stored, err := store.Usage(ctx); err != nil || len(stored) != 6 {
		t.Errorf("stored readings = %+v, %v; want the four seeded and Codex's two", stored, err)
	}

	// The chart draws what was read, and its keys step through the samples.
	if legend := p.read(`limits.legend()`); legend != `"Claude Code · 62%|Codex · 8%"` {
		t.Errorf("the 5-hour chart's legend = %s", legend)
	}
	p.do(`const chart = document.getElementById("timeline"); chart.focus(); chart.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft", bubbles: true }))`)
	p.until("the chart's note for the sample before the last", `document.getElementById("timeline").getAttribute("aria-valuenow") === "19" && !document.querySelector(".chart .tip").hidden`)
	p.do(`document.getElementById("timeline").dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }))`)
	p.until("the note gone after Escape", `document.querySelector(".chart .tip").hidden`)
	p.do(`smoke.click("Week")`)
	p.until("the week's chart", `document.querySelector(".page h1").textContent === "Usage this week" && limits.legend() === "Claude Code · 0%|Codex · 40%|Antigravity · Gemini Models · 3%"`)

	// A Claude Code session: its inspector ends with the allowance of Claude Code, not of another provider.
	p.do(`smoke.click("New workspace")`)
	p.until("the workspace form", `document.querySelector("dialog[open] #workspaceForm")`)
	p.do(`smoke.fill("Create in", "~/Developer"); smoke.fill("Workspace name", "Atlas")`)
	p.until("the folder preview", `document.querySelector(".pathBox output").textContent.endsWith("/Developer/Atlas") && !smoke.button("Create workspace").disabled`)
	p.do(`smoke.click("Create workspace")`)
	p.until("the New session form", `document.querySelector("h1")?.textContent === "New session in Atlas"`)
	p.trust()
	p.do(`smoke.click("Claude Code")`)
	p.until("Claude Code chosen", `document.querySelector('[aria-label="What should Claude Code work on?"]')`)
	p.do(`smoke.fill("What should Claude Code work on?", "check the limits"); smoke.submit(smoke.field("What should Claude Code work on?"))`)
	p.until("the session's inspector", `document.querySelector(".inspect .quota")`)
	// Its pane says the provider is out and offers the handoff, which opens for review and moves nothing.
	p.until("the notice in the pane", `document.querySelector(".pane .callout.block h4")?.textContent === "Claude Code is out of allowance" && smoke.text(".pane .callout.block small").join() === "Nothing is handed off without your approval."`)
	p.do(`document.querySelector(".pane .callout.block button").click()`)
	p.until("the handoff form", `document.querySelector("dialog[open] h2")?.textContent === "Review handoff"`)
	p.do(`[...document.querySelectorAll("dialog[open] button")].find((b) => b.textContent.trim() === "Cancel").click()`)
	p.until("the form closed", `!document.querySelector("dialog[open]")`)
	card := `[limits.card(document.querySelector(".inspect .quota")), document.querySelector(".inspect").lastElementChild.className]`
	same("the Allowance card of a blocked provider", shown(card), []string{
		"Allowance|Weekly limit|0%left|blocked||Blocked by the weekly limit. It resets in 2d 2h. The 5-hour window still has 62%, but it cannot be used.|5-hour/62%/on hold/hold;Week/0%/2d 2h/hit",
		"card stat quota blocked",
	})

	// Claude Code answers again, and tells of its limits as it does. The
	// session's host stores them and tells the app, and the card follows
	// without being asked. This is what the host does with what it is told.
	told, err := storage.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	fresh := time.Now()
	err = told.RecordUsage(ctx, []usage.Reading{
		{Provider: "claude", Account: usage.LocalAccount, Key: usage.FiveHour, Label: "5 hours", Left: 3, Verified: true, Reset: fresh.Add(2 * time.Hour), Read: fresh},
		{Provider: "claude", Account: usage.LocalAccount, Key: usage.Week, Label: "Week", Left: 60, Verified: true, Reset: fresh.Add(50*time.Hour + 30*time.Minute), Read: fresh},
	}, fresh)
	told.Close()
	if err != nil {
		t.Fatal(err)
	}
	notify.Send(filepath.Join(support, "n.sock"), notify.Usage)
	p.until("the new reading on the card", `limits.card(document.querySelector(".inspect .quota")).startsWith("Allowance|5-hour window|3%left|low|")`)
	same("the Allowance card after the week reset", shown(card), []string{
		"Allowance|5-hour window|3%left|low||The 5-hour window is in charge and almost used up.|5-hour/3%/~/low;Week/60%/2d 2h/",
		"card stat quota low",
	})

	// A Codex session beside it shows Codex's allowance.
	p.do(`smoke.command("new-session")`)
	p.until("the New session form again", `document.querySelector("h1")?.textContent === "New session in Atlas"`)
	p.do(`smoke.click("Codex")`)
	p.until("Codex chosen", `document.querySelector('[aria-label="What should Codex work on?"]')`)
	p.do(`smoke.fill("What should Codex work on?", "review the limits"); smoke.submit(smoke.field("What should Codex work on?"))`)
	p.until("Codex's allowance in its inspector", `document.querySelector(".crumb b").textContent === "review the limits" && document.querySelector(".inspect .quota")`)
	same("the Allowance card of the Codex session", shown(card), []string{
		"Allowance|5-hour window|8%left|low||The 5-hour window is in charge and running low.|5-hour/8%/~/low;Week/40%/4d 4h/;Requests/250/count only/hold off",
		"card stat quota low",
	})

	// Details leads to the Usage page, which has the new reading too.
	p.do(`smoke.click("Details")`)
	p.until("the Usage page from the card", `document.querySelector(".page h1")?.textContent.startsWith("Usage") && limits.cards()[0].startsWith("Claude Code|5-hour|3%left|low|")`)
	p.do(`smoke.click("Back to workspace")`)
	p.until("the session again", `document.querySelector(".crumb b").textContent === "review the limits" && document.querySelector(".inspect .quota")`)

	// In the Focus view a line in the toolbar says the same in place of the inspector, and leads to the Usage page.
	p.do(`smoke.command("toggle-focus")`)
	p.until("the allowance in a line", `!document.querySelector(".inspect") && /^8%left, resets in \d+h \d+m$/.test(smoke.text(".facts .fact").at(-1))`)
	p.do(`[...document.querySelectorAll(".facts .fact")].at(-1).click()`)
	p.until("the Usage page from the line", `document.querySelector(".page h1")?.textContent.startsWith("Usage") && document.querySelector('.strip [aria-current]')?.getAttribute("aria-label").startsWith("Usage")`)
	p.do(`smoke.click("Leave Focus")`)
	p.until("the sidebar back", `document.querySelector(".rail") && !document.querySelector(".strip")`)
}

// TestWorkIsHandedToAnotherProviderAndBackFromTheWindow hands a session's
// work to a new session of another provider and brings it back, through the
// real window. Each move happens only after the exact text was shown and the
// release box ticked, and the providers are stand-ins.
//
// It builds the pages with npm, so it runs only when RELAY_PROOF_WAILS is set.
func TestWorkIsHandedToAnotherProviderAndBackFromTheWindow(t *testing.T) {
	if os.Getenv("RELAY_PROOF_WAILS") == "" {
		t.Skip("set RELAY_PROOF_WAILS=1 to run the window test")
	}
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	dir := t.TempDir()
	program, reporter := build(t, ctx)
	providers := filepath.Join(dir, "providers")
	if err := os.MkdirAll(providers, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(providers, name), []byte(provider), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// A repository with one commit and one change since.
	project := filepath.Join(home, "recovery")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", project, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "feat/recovery")
	if err := os.WriteFile(filepath.Join(project, "plan.md"), []byte("first line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "start")
	if err := os.WriteFile(filepath.Join(project, "plan.md"), []byte("first line\nsecond line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	support, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(support) })
	// What Claude Code said it offers, which names no thinking levels.
	seeded, err := storage.Open(ctx, filepath.Join(support, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	err = errors.Join(seeded.SetModels(ctx, models.List{Provider: "claude", Default: "claude-opus-5-5", Models: []models.Model{
		{ID: "claude-opus-5-5", Label: "Opus 5.5", Exact: "claude-opus-5-5"},
		{ID: "claude-fable-5-2", Label: "Fable 5.2", Exact: "claude-fable-5-2"},
	}}), seeded.Close())
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "RELAY_SMOKE_SUPPORT="+support, "RELAY_SMOKE_SOCKET="+core.Socket,
		"RELAY_SMOKE_PROVIDERS="+providers, "RELAY_SMOKE_HOST="+standIn(t, ctx), "RELAY_SMOKE_CHATS="+chats(t), "RELAY_SMOKE_HOME="+home, "RELAY_REPORTER="+reporter)
	p, quit := launch(t, ctx, program, env, true)
	defer quit()

	p.until("the first screen", `document.querySelector("h1")?.textContent === "Open a workspace"`)
	p.do(`smoke.click("New workspace")`)
	p.until("the workspace form", `document.querySelector("dialog[open] #workspaceForm")`)
	p.do(`[...document.querySelectorAll('dialog[open] input[type=radio]')][1].click()`)
	p.until("the existing folder form", `smoke.button("Open workspace")`)
	p.do(fmt.Sprintf(`smoke.fill("Folder path", %q)`, project))
	p.until("the folder accepted", `!smoke.button("Open workspace").disabled`)
	p.do(`smoke.click("Open workspace")`)
	p.until("the New session form", `document.querySelector("h1")?.textContent === "New session in recovery"`)
	p.trust()
	// A model picked by name keeps the thinking levels, and the level picked stays with it.
	levels := `[...smoke.field("Effort for Claude Code").options].map((o) => o.value).join()`
	p.until("the levels of the default model", levels+`.includes("low,medium,high")`)
	offered := p.read(levels)
	p.do(`smoke.fill("Effort for Claude Code", "high"); smoke.fill("Model for Claude Code", "claude-fable-5-2")`)
	p.until("the same levels for a model picked by name", `smoke.field("Model for Claude Code").value === "claude-fable-5-2" && smoke.field("Effort for Claude Code").value === "high" && `+levels+` === `+offered)
	p.do(`smoke.fill("Effort for Claude Code", ""); smoke.fill("Model for Claude Code", "")`)
	p.until("the default model again", `smoke.field("Model for Claude Code").value === ""`)
	// The change made above is in the checkout, so the session works there. The form offers a folder of
	// its own, already ticked, once Git has said this is a repository.
	p.until("the choice of folder", `document.querySelector(".ownfolder input")?.checked`)
	p.do(`document.querySelector(".ownfolder input").click()`)
	p.until("the checkout chosen", `!document.querySelector(".ownfolder input").checked`)
	p.do(`smoke.fill("What should Claude Code work on?", "restore the sessions"); smoke.submit(smoke.field("What should Claude Code work on?"))`)
	p.until("the provider's own prompt", `smoke.screen().includes("Trust this folder?")`)
	p.do(`smoke.answer("allow")`)
	p.until("the first session at rest", `smoke.screen().includes("heard restore the sessions") && !document.querySelector(".pane .composer textarea").disabled`)

	// The work has no checkpoint yet, and the session that holds it can hand it off.
	p.until("the checkpoint card", `smoke.text(".inspect .point p").some((line) => line.startsWith("No checkpoint yet."))`)
	p.do(`smoke.click("Hand off")`)
	p.until("the handoff form", `document.querySelector("dialog[open] h2")?.textContent === "Review handoff" && smoke.button("Preview handoff")`)
	// The form opens on what it is for, not on its close button.
	if focus := p.read(`document.activeElement?.textContent.trim()`); focus != `"Preview handoff"` {
		t.Errorf("the handoff form opens with the focus on %s, want Preview handoff", focus)
	}
	if chosen := p.read(`[...document.querySelectorAll("dialog[open] .seg button")].find((b) => b.getAttribute("aria-pressed") === "true").textContent.trim()`); chosen != `"Codex"` {
		t.Errorf("the handoff form starts on %s, want the other provider", chosen)
	}
	p.do(`(() => {const select=document.querySelector("dialog[open] select"); select.value=[...select.options].find(o=>o.textContent==="Full Access").value; select.dispatchEvent(new Event("change",{bubbles:true}));})()`)
	p.do(`smoke.click("Preview handoff")`)
	p.until("manual full access confirmation", `document.querySelector("dialog[open] .modewarn")?.getBoundingClientRect().top > 0 && !document.querySelector(".packet")`)
	p.do(`document.querySelector("dialog[open] .modewarn .danger").click()`)
	// The person is shown exactly what would be sent, and nothing moves until they tick the box.
	p.until("the exact text", `document.querySelector("dialog[open] .packet")?.textContent.includes("plan.md") && smoke.button("Continue in Codex")`)
	if state := p.read(`smoke.button("Continue in Codex").disabled + "|" + smoke.text(".session b").length`); state != `"true|1"` {
		t.Fatalf("before the release box is ticked: %s, want the button off and one session", state)
	}
	// The release box is drawn by the page, with an edge, and not left to the system.
	if box := p.read(`(() => { const style = getComputedStyle(document.querySelector("dialog[open] .accept input")); return style.appearance + " " + style.borderTopWidth; })()`); box != `"none 1px"` {
		t.Errorf("the release box is drawn as %s, want none 1px", box)
	}
	p.do(`document.querySelector("dialog[open] .accept input").click()`)
	p.until("the yes available", `!smoke.button("Continue in Codex").disabled`)
	p.do(`smoke.click("Continue in Codex")`)
	p.until("the receiver on screen and the sender parked", `!document.querySelector("dialog[open]") && smoke.text(".session b").length === 2 && document.querySelector(".panehead strong").textContent === "Codex" && smoke.text(".session .mark em").includes("Parked")`)
	// The receiver opens on its own prompt. Once the person answers it, the approved text is typed, once.
	p.until("the receiver's own prompt", `smoke.screen().includes("Trust this folder?")`)
	if strings.Contains(p.read(`smoke.screen()`), "heard") {
		t.Fatal("something was typed into the receiver's own prompt")
	}
	p.do(`smoke.answer("allow")`)
	p.until("the approved text on the receiver's screen", `smoke.screen().includes("heard") && smoke.screen().includes("plan.md")`)

	// The parked session sits below the active receiver, says where its work went, takes no messages, and offers the way back.
	p.do(`[...document.querySelectorAll(".session")][1].click()`)
	p.until("the parked session", `document.querySelector(".panehead strong").textContent === "Claude Code" && smoke.text(".inspect .point p").some((line) => line.startsWith("Handed to Codex")) && smoke.button("Review return")`)
	if held := p.read(`document.querySelector(".pane .composer textarea").disabled + "|" + document.querySelector(".pane .composer textarea").placeholder.startsWith("Parked")`); held != `"true|true"` {
		t.Errorf("a parked session's message box is %s, want it off and saying why", held)
	}
	p.do(`smoke.click("Review return")`)
	p.until("the return's exact text", `document.querySelector("dialog[open] h2")?.textContent === "Return to Claude Code" && document.querySelector("dialog[open] .packet")?.textContent.includes("plan.md")`)
	p.do(`document.querySelector("dialog[open] .accept input").click()`)
	p.do(`[...document.querySelectorAll("dialog[open] button")].find((b) => b.textContent.trim().startsWith("Return with checkpoint")).click()`)
	// Its program was still running and at rest, so what changed reaches it at once.
	p.until("the work back with the first session", `!document.querySelector("dialog[open]") && document.querySelector(".panehead strong").textContent === "Claude Code" && smoke.button("Hand off") && [...document.querySelectorAll(".session")][1].textContent.includes("Parked")`)
	p.until("what changed on its screen", `(smoke.screen().match(/heard/g) || []).length > 1 && smoke.screen().includes("plan.md")`)

	store, err := storage.Open(ctx, filepath.Join(support, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sessions, err := store.Sessions(ctx)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %+v, %v; want the two", sessions, err)
	}
	if sessions[1].Mode != "danger-full-access" {
		t.Errorf("handoff receiver started in %q", sessions[1].Mode)
	}
	work, err := store.Work(ctx, sessions[0].ID)
	if err != nil || work.Holder != sessions[0].ID || work.Checkpoint < 1 {
		t.Errorf("the work = %+v, %v; want it back with the first session, with a checkpoint", work, err)
	}
	if live, err := core.Dial(ctx, t).List(ctx, nil); err != nil || len(live) != 2 {
		t.Errorf("the core runs %d programs, %v; want both sessions' programs, neither restarted or stopped", len(live), err)
	}
}

// TestAutopilotIsSwitchedOnForAWorkspaceAndLogsWhatItDoes switches Autopilot
// on from its page, has a session delegate by kind of work through the relay
// command, and sees the routed worker and the log line arrive in the window.
// The providers are stand-ins.
//
// It builds the pages with npm, so it runs only when RELAY_PROOF_WAILS is set.
func TestAutopilotIsSwitchedOnForAWorkspaceAndLogsWhatItDoes(t *testing.T) {
	if os.Getenv("RELAY_PROOF_WAILS") == "" {
		t.Skip("set RELAY_PROOF_WAILS=1 to run the window test")
	}
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	dir := t.TempDir()
	program, reporter := build(t, ctx)
	providers := filepath.Join(dir, "providers")
	if err := os.MkdirAll(providers, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(providers, name), []byte(worker), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(home, "atlas")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "start"}} {
		cmd := exec.Command("git", append([]string{"-C", project, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	support, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(support) })
	env := append(os.Environ(), "RELAY_SMOKE_SUPPORT="+support, "RELAY_SMOKE_SOCKET="+core.Socket,
		"RELAY_SMOKE_PROVIDERS="+providers, "RELAY_SMOKE_HOST="+standIn(t, ctx), "RELAY_SMOKE_CHATS="+chats(t), "RELAY_SMOKE_HOME="+home, "RELAY_REPORTER="+reporter)
	p, quit := launch(t, ctx, program, env, true)
	defer quit()

	p.until("the first screen", `document.querySelector("h1")?.textContent === "Open a workspace"`)
	p.do(`smoke.click("New workspace")`)
	p.until("the workspace form", `document.querySelector("dialog[open] #workspaceForm")`)
	p.do(`[...document.querySelectorAll('dialog[open] input[type=radio]')][1].click()`)
	p.until("the existing folder form", `smoke.button("Open workspace")`)
	p.do(fmt.Sprintf(`smoke.fill("Folder path", %q)`, project))
	p.until("the folder accepted", `!smoke.button("Open workspace").disabled`)
	p.do(`smoke.click("Open workspace")`)
	p.until("the New session form", `document.querySelector("h1")?.textContent === "New session in atlas"`)
	p.trust()
	p.do(`smoke.fill("What should Claude Code work on?", "plan the importer"); smoke.submit(smoke.field("What should Claude Code work on?"))`)
	p.until("the planner's first message on its screen", `smoke.screen().includes("heard plan the importer")`)

	// Autopilot starts off, says what it would do, and is switched on for this workspace only.
	p.do(`[...document.querySelectorAll(".rail nav button")].find((b) => b.textContent.startsWith("Autopilot")).click()`)
	p.until("the Autopilot page, off", `document.querySelector(".page h1")?.textContent === "Autopilot off for atlas" && document.querySelectorAll(".route").length === 6`)
	if feature := p.read(`[...document.querySelectorAll(".route")].find((r) => r.querySelector("b").textContent === "Feature").querySelectorAll(".model").length + "|" + smoke.text(".route .model.next b").join()`); feature != `"3|Fable,Fable,Opus,Haiku,Astra,Fable"` {
		// Antigravity is not installed here, so Neon, first for features, is passed over for Opus.
		t.Errorf("the routes show %s, want three Feature models and the first installed one of each list next", feature)
	}
	p.do(`smoke.click("On")`)
	p.until("Autopilot on", `document.querySelector(".page h1")?.textContent === "Autopilot on for atlas" && smoke.text(".autogrid p.muted").includes("Nothing yet today.")`)

	// The planner delegates a quick fix by its kind. Autopilot picks the model and starts it without asking.
	store, err := storage.Open(ctx, filepath.Join(support, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sessions, err := store.Sessions(ctx)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions = %+v, %v; want the planner", sessions, err)
	}
	delegate := exec.CommandContext(ctx, reporter, "task", "delegate", "--role", "quick", "Fix the reset label")
	delegate.Env = append(os.Environ(), "RELAY_SESSION="+sessions[0].ID, "RELAY_SOCKET="+core.Socket, "PATH="+providers+":/usr/bin:/bin",
		"RELAY_DB="+filepath.Join(support, "relay.db"), "RELAY_NOTIFY="+filepath.Join(support, "n.sock"))
	if out, err := delegate.CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "Delegated task ") || !strings.Contains(string(out), "to Haiku") {
		t.Fatalf("relay task delegate --role quick: %v, %s; want it started with Haiku", err, out)
	}
	p.until("the step in the log", `smoke.text(".log li span").some((line) => line === 'Quick · "Fix the reset label" went to Haiku')`)
	p.until("the routed worker under the planner", `smoke.text(".session.child b").join() === "Fix the reset label" && !document.querySelector(".rail .badge")`)
	started, err := store.Sessions(ctx)
	if err != nil || len(started) != 2 || started[1].Model != "haiku" || started[1].Effort != "medium" {
		t.Errorf("the worker = %+v, %v; want Haiku at medium thinking", started, err)
	}
	// Off again: the same request now waits for a yes.
	p.do(`smoke.click("Ask me each time")`)
	p.until("Autopilot off", `document.querySelector(".page h1")?.textContent === "Autopilot off for atlas"`)
	again := exec.CommandContext(ctx, reporter, "task", "delegate", "--provider", "codex", "Check the importer")
	again.Env = delegate.Env
	if out, err := again.CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "Asked the person") {
		t.Fatalf("with Autopilot off: %v, %s; want the request to wait", err, out)
	}
	p.until("the request waiting in the Inbox", `document.querySelector(".rail .badge")?.textContent === "1"`)
}

// TestARealSessionFromABareEnvironment runs the app as Finder would start it:
// with almost nothing in its environment, its own core, and a real provider
// found through the login shell, run without its screen by Relay's own host.
// One prompt must reach the provider, its reply must be drawn in the
// conversation, and its result must reach the database, once.
//
// Each case sends one small prompt on the person's subscription, so a
// provider's case runs only when its variable names a folder to run it in:
// RELAY_PROOF_DIR for Claude Code, RELAY_PROOF_CODEX_DIR for Codex and
// RELAY_PROOF_AGY_DIR for Antigravity.
func TestARealSessionFromABareEnvironment(t *testing.T) {
	for _, c := range []struct {
		provider, name, model, folder string
		// limits says the provider tells of its subscription limits as it answers.
		limits bool
	}{
		{"claude", "Claude Code", "haiku", "RELAY_PROOF_DIR", true},
		{"codex", "Codex", "gpt-6-luna", "RELAY_PROOF_CODEX_DIR", true},
		{"antigravity", "Antigravity", "gemini-4-hydrogen-medium", "RELAY_PROOF_AGY_DIR", false},
	} {
		t.Run(c.provider, func(t *testing.T) {
			work := os.Getenv(c.folder)
			if os.Getenv("RELAY_PROOF_WAILS") == "" || work == "" {
				t.Skipf("set RELAY_PROOF_WAILS=1 and %s to a folder to run this proof in", c.folder)
			}
			realSession(t, work, c.provider, c.name, c.model, c.limits)
		})
	}
}

// realSession is one provider's proof.
func realSession(t *testing.T, work, provider, name, model string, limited bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	program, reporter := build(t, ctx)
	// The core's socket lives under here, so the path must be short.
	support, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(support) })

	// What an app opened from Finder is given, and no more.
	env := []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "RELAY_SMOKE_SUPPORT=" + support, "RELAY_REPORTER=" + reporter}
	for _, name := range []string{"HOME", "USER", "LOGNAME", "SHELL", "TMPDIR"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	p, quit := launch(t, ctx, program, env, true)
	// Relay started a core of its own for this run. Stop it when the test is over.
	bin, err := terminal.FindCore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runtime := terminal.Runtime{Bin: bin, Dir: filepath.Join(support, "core"), Session: "relay"}
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := runtime.Stop(stop, env); err != nil {
			t.Logf("stopping the test's core: %v", err)
		}
	})

	p.until("the first screen", `document.querySelector("h1")?.textContent === "Open a workspace"`)
	p.do(`smoke.click("New workspace")`)
	p.until("the workspace form", `document.querySelector("dialog[open] #workspaceForm")`)
	p.do(`[...document.querySelectorAll('dialog[open] input[type=radio]')][1].click()`)
	p.until("the existing folder form", `smoke.button("Open workspace")`)
	p.do(fmt.Sprintf(`smoke.fill("Folder path", %q)`, work))
	p.until("the folder accepted", `!smoke.button("Open workspace").disabled`)
	p.do(`smoke.click("Open workspace")`)
	p.until("the New session form", `document.querySelector("h1")?.textContent.startsWith("New session in ")`)
	p.trust()
	// The provider is not on the bare PATH. Finding it proves the login shell was asked.
	if disabled := p.read(fmt.Sprintf(`smoke.button(%q).disabled`, name)); disabled != "false" {
		t.Fatalf("%s was not found from a bare environment", name)
	}
	p.do(fmt.Sprintf(`smoke.click(%q)`, name))
	asks := "What should " + name + " work on?"
	p.until("the provider chosen", fmt.Sprintf(`document.querySelector('[aria-label=%q]')`, asks))
	// Its smallest model: the proof needs one word back.
	p.do(fmt.Sprintf(`smoke.fill(%q, %q)`, "Model for "+name, model))
	p.do(fmt.Sprintf(`smoke.fill(%q, "Reply with the single word ok and nothing else."); smoke.submit(smoke.field(%q))`, asks, asks))
	p.until("the session in the sidebar", `smoke.text(".session b").length === 1`)
	// Signed in, the provider takes the first message and finishes the turn.
	deadline := time.Now().Add(2 * time.Minute)
	for {
		mark := p.read(`smoke.text(".session .mark em").join()`)
		if strings.Contains(mark, "Done") {
			break
		}
		if strings.Contains(mark, "Approval") || strings.Contains(mark, "Reply") || time.Now().After(deadline) {
			t.Fatalf("the session shows %s and not a finished turn; its screen:\n%s", mark, p.read(`smoke.screen()`))
		}
		time.Sleep(500 * time.Millisecond)
	}

	// The conversation is Relay's own drawing of it: the message that was sent and the provider's reply.
	p.until("the message and the reply in the conversation", `document.querySelector(".pane .chat .item.user")?.innerText.includes("single word ok") && [...document.querySelectorAll(".pane .chat .item.text")].some((reply) => reply.innerText.toLowerCase().includes("ok"))`)

	// A slash in the message box offers the provider's own commands, as the
	// running provider lists them, beside Relay's.
	p.do(`(() => {
  const box = document.querySelector(".pane .composer textarea");
  box.focus();
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(box), "value").set.call(box, "/");
  box.dispatchEvent(new Event("input", { bubbles: true }));
})()`)
	p.until("the provider's own commands in the menu", fmt.Sprintf(`[...document.querySelectorAll(".pane .slash li small")].filter((tag) => tag.textContent === %q).length > 1`, name))
	t.Logf("%s offers: %s", name, p.read(fmt.Sprintf(`[...document.querySelectorAll(".pane .slash li")].filter((row) => row.querySelector("small").textContent === %q).map((row) => row.querySelector("b").textContent).join(" ")`, name)))

	// A command whose answer is a panel in the provider's terminal is laid
	// out as a card from the provider's own facts. It starts no turn.
	if provider != "antigravity" {
		p.do(`(() => {
  const box = document.querySelector(".pane .composer textarea");
  box.focus();
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(box), "value").set.call(box, "/status");
  box.dispatchEvent(new Event("input", { bubbles: true }));
})()`)
		p.until("the status command in the menu", `[...document.querySelectorAll(".pane .slash li b")].some((row) => row.textContent === "/status")`)
		p.do(`document.querySelector(".pane .composer").requestSubmit()`)
		p.until("the provider's status as a card", `[...document.querySelectorAll(".pane .chat .report dt")].some((label) => label.textContent.startsWith("Model"))`)
		t.Logf("%s reports: %s", name, p.read(`[...document.querySelectorAll(".pane .chat .report dt:not(.group)")].map((label) => label.textContent).join(", ")`))
	}

	// A dollar sign offers Codex's own skills, as in its terminal.
	if provider == "codex" {
		typed := func(text string) {
			p.do(fmt.Sprintf(`(() => {
  const box = document.querySelector(".pane .composer textarea");
  box.focus();
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(box), "value").set.call(box, %q);
  box.setSelectionRange(box.value.length, box.value.length);
  box.dispatchEvent(new Event("input", { bubbles: true }));
})()`, text))
		}
		typed("$")
		p.until("Codex's skills", `document.querySelectorAll(".pane .slash.references li").length > 0`)
		t.Logf("Codex offers %s skills on $", p.read(`document.querySelectorAll(".pane .slash.references li").length`))
		typed("")
	}

	// Claude Code's terminal commands that print mode does not run as a
	// message are carried out from what Claude Code hands out for them.
	if provider == "claude" {
		run := func(line string) {
			p.do(fmt.Sprintf(`(() => {
  const box = document.querySelector(".pane .composer textarea");
  box.focus();
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(box), "value").set.call(box, %q);
  box.dispatchEvent(new Event("input", { bubbles: true }));
})()`, line))
			// With its words typed, the menu gives way to the command's hint.
			p.until("the command in the menu or its hint", fmt.Sprintf(`[...document.querySelectorAll(".pane .slash li b")].some((row) => %q.startsWith(row.textContent)) || !!document.querySelector(".pane .composer .argument")`, line))
			p.do(`document.querySelector(".pane .composer").requestSubmit()`)
		}
		run("/memory")
		p.until("the memory files as a card", `[...document.querySelectorAll(".pane .chat .report h4")].some((title) => title.textContent === "Memory")`)
		run("/export relay-proof-export.txt")
		exported := filepath.Join(work, "relay-proof-export.txt")
		for written := time.Now().Add(30 * time.Second); ; time.Sleep(300 * time.Millisecond) {
			if data, err := os.ReadFile(exported); err == nil && len(data) > 0 {
				break
			}
			if time.Now().After(written) {
				t.Fatalf("Claude Code's conversation was never exported; the conversation:\n%s", p.read(`smoke.screen()`))
			}
		}
		_ = os.Remove(exported)
		run("/btw Reply with the single word ok and nothing else.")
		p.until("the side answer", `[...document.querySelectorAll(".pane .chat .report")].some((card) => card.querySelector("h4").textContent.startsWith("/btw") && /ok/i.test(card.querySelector(".cardbody")?.textContent ?? ""))`)
		t.Logf("Claude Code listed its memory files, exported the conversation and answered a side question")
	}

	// The provider's own mode is shown under the box, and the person's pick
	// of another is the mode the provider then says it is in. No message is
	// sent for this, so it costs nothing.
	line := `document.querySelector(".pane .composer .modeline")`
	now := `document.querySelector(".pane .composer .modeline .now")`
	p.until("the provider's mode", now+`?.textContent.trim().length > 0`)
	before := p.read(now + `.textContent`)
	pickMode := func(label string) {
		p.do(line + `.click()`)
		p.until("the provider's modes", `document.querySelectorAll(".pane .slash.modes li").length > 1`)
		p.do(fmt.Sprintf(`[...document.querySelectorAll(".pane .slash.modes li")].find((row) => row.querySelector("b").textContent === %q).click()`, label))
	}
	switch provider {
	case "claude":
		// Shift+Tab steps through Claude Code's own cycle.
		p.do(`(() => { const box = document.querySelector(".pane .composer textarea"); box.focus(); box.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", shiftKey: true, bubbles: true, cancelable: true })); })()`)
		p.until("the next mode, as Claude Code reports it", now+`.textContent !== `+before)
		pickMode("Plan")
		p.until("plan mode, as Claude Code reports it", now+`.textContent === "⏸ plan mode on"`)
		pickMode("Manual")
		p.until("manual mode, as Claude Code reports it", now+`.textContent === "⏸ manual mode on"`)
	case "codex":
		pickMode("Read Only")
		p.until("read only, as Codex reports it", now+`.textContent === "Read Only"`)
		// Full access waits for the answer to Codex's own warning.
		pickMode("Full Access")
		p.until("Codex's warning", `document.querySelector(".pane .modewarn h3")?.textContent === "Enable full access?"`)
		if p.read(now+`.textContent`) != `"Read Only"` {
			t.Error("Codex's permissions changed before the warning was answered")
		}
		p.do(`[...document.querySelectorAll(".pane .modewarn button")].find((button) => button.textContent === "Yes, continue anyway").click()`)
		p.until("full access, as Codex reports it", now+`.textContent === "Full Access" && `+line+`.classList.contains("open")`)
		pickMode("Ask for approval")
		p.until("asking again, as Codex reports it", now+`.textContent === "Ask for approval" && !`+line+`.classList.contains("open")`)
		// Left in read only, where Codex asks before it writes.
		pickMode("Read Only")
		p.until("read only again", now+`.textContent === "Read Only"`)
	case "antigravity":
		pickMode("Plan")
		// agy's own line for the mode is shown in the empty box, as in its terminal.
		p.until("plan mode, as agy reports it", now+`.textContent === "Plan" && document.querySelector(".pane .composer textarea").placeholder.startsWith("Plan mode")`)
		pickMode("Default")
		p.until("default mode, as agy reports it", now+`.textContent === "Default"`)
	}
	t.Logf("%s started in %s and changed mode as picked", name, before)

	// A command typed after "!" runs in the session's folder, as in the
	// provider's own terminal, and what it prints is shown.
	p.do(`(() => {
  const box = document.querySelector(".pane .composer textarea");
  box.focus();
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(box), "value").set.call(box, "!echo relay-shell-$((20+3)) && ls");
  box.dispatchEvent(new Event("input", { bubbles: true }));
})()`)
	p.until("shell mode", `!!document.querySelector(".pane .composer .shellmode")`)
	p.do(`document.querySelector(".pane .composer").requestSubmit()`)
	ran := time.Now().Add(time.Minute)
	for !strings.Contains(p.read(`[...document.querySelectorAll(".pane .chat .item")].map((item) => item.innerText).join(" ")`), "relay-shell-23") {
		if time.Now().After(ran) {
			t.Fatalf("%s never showed what the command printed; the conversation:\n%s", name, p.read(`smoke.screen()`))
		}
		time.Sleep(300 * time.Millisecond)
	}
	if shown := p.read(`[...document.querySelectorAll(".pane .chat .item")].map((item) => item.innerText).join(" ")`); !strings.Contains(shown, "README.md") {
		t.Errorf("%s ran the command somewhere other than the session's folder: %s", name, shown)
	}
	// Claude Code answers what the command printed. The turn is let finish.
	settled := time.Now().Add(2 * time.Minute)
	for !strings.Contains(p.read(`smoke.text(".session .mark em").join()`), "Done") && provider == "claude" {
		if time.Now().After(settled) {
			t.Fatalf("Claude Code never finished answering the command; the conversation:\n%s", p.read(`smoke.screen()`))
		}
		time.Sleep(500 * time.Millisecond)
	}

	// A file of the workspace mentioned in a message reaches the provider:
	// it can say what the file holds. The proof folder's README.md starts "# proof".
	fill := func(text string) {
		p.do(fmt.Sprintf(`(() => {
  const box = document.querySelector(".pane .composer textarea");
  box.focus();
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(box), "value").set.call(box, %q);
  box.dispatchEvent(new Event("input", { bubbles: true }));
})()`, text))
	}
	fill("@READ")
	p.until("the workspace's files offered", `[...document.querySelectorAll(".pane .slash.references li")].some((row) => row.textContent.trim() === "README.md")`)
	p.do(`[...document.querySelectorAll(".pane .slash.references li")].find((row) => row.textContent.trim() === "README.md").click()`)
	p.until("the file attached to the draft", `smoke.text(".pane .draftfiles li span").join() === "README.md"`)
	fill("Which single word follows the hash sign on the first line of the mentioned file? Reply with only that word.")
	p.do(`document.querySelector(".pane .composer").requestSubmit()`)
	waited := time.Now().Add(2 * time.Minute)
	for !strings.Contains(strings.ToLower(p.read(`[...document.querySelectorAll(".pane .chat .item.text")].map((reply) => reply.innerText).join(" ")`)), "proof") {
		if mark := p.read(`smoke.text(".session .mark em").join()`); strings.Contains(mark, "Approval") || strings.Contains(mark, "Reply") || time.Now().After(waited) {
			t.Fatalf("%s never said what the mentioned file holds (the session shows %s, the message box says %s); the conversation:\n%s", name, mark, p.read(`document.querySelector(".pane .composer .problem")?.textContent ?? ""`), p.read(`smoke.screen()`))
		}
		time.Sleep(500 * time.Millisecond)
	}

	// What the provider asks before a command reads as in its own terminal,
	// and the yes the person clicks lets the command run.
	fill("Run the shell command `touch relay-proof.txt` and then say done. Do not do anything else.")
	p.do(`document.querySelector(".pane .composer").requestSubmit()`)
	card := `[...document.querySelectorAll(".pane .chat .approval")].find((card) => !card.closest(".answered") && card.querySelector("button:not(:disabled)"))`
	asked := time.Now().Add(2 * time.Minute)
	for p.read(`!!`+card) != "true" {
		if time.Now().After(asked) {
			t.Fatalf("%s never asked before running the command; the conversation:\n%s", name, p.read(`smoke.screen()`))
		}
		time.Sleep(400 * time.Millisecond)
	}
	answers := p.read(`[...` + card + `.querySelectorAll("button")].map((button) => button.querySelector("span")?.textContent ?? button.textContent).join(" | ")`)
	t.Logf("%s asks: %s %s", name, p.read(card+`.querySelector(".askprompt")?.textContent ?? ""`), answers)
	if !strings.Contains(answers, "Yes") && provider != "antigravity" {
		t.Errorf("%s offers %s, want its terminal's own answers", name, answers)
	}
	p.do(card + `.querySelector("button").click()`)
	made := filepath.Join(work, "relay-proof.txt")
	for ran := time.Now().Add(2 * time.Minute); ; time.Sleep(400 * time.Millisecond) {
		if _, err := os.Stat(made); err == nil {
			break
		}
		if time.Now().After(ran) {
			t.Fatalf("after the yes, %s never ran the command; the conversation:\n%s", name, p.read(`smoke.screen()`))
		}
	}
	_ = os.Remove(made)
	for settled := time.Now().Add(2 * time.Minute); !strings.Contains(p.read(`smoke.text(".session .mark em").join()`), "Done"); time.Sleep(400 * time.Millisecond) {
		// A second prompt, such as one for the file the command touches, is answered the same way.
		if p.read(`!!`+card) == "true" {
			p.do(card + `.querySelector("button").click()`)
		}
		if time.Now().After(settled) {
			t.Fatalf("%s never finished the turn after the yes; the conversation:\n%s", name, p.read(`smoke.screen()`))
		}
	}

	// Esc twice in the empty box goes back to before a message of the
	// person's, as in the provider's terminal. The message and what came
	// after it leave the conversation, and the message goes back into the
	// box. Claude Code asks what to restore; Codex goes back in the
	// conversation alone. No model is called for this.
	if provider != "antigravity" {
		mine := `[...document.querySelectorAll(".pane .chat .item.user")].length`
		before := p.read(mine)
		// Both presses go in one script, so they fall within the 700ms that makes them a pair.
		p.do(`(() => { const box = document.querySelector(".pane .composer textarea"); box.focus(); for (let i = 0; i < 2; i++) box.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })); })()`)
		p.until("the messages to go back to", `document.querySelectorAll(".pane .slash.rewind li").length > 0`)
		enter := `(() => { const box = document.querySelector(".pane .composer textarea"); box.dispatchEvent(new KeyboardEvent("keydown", { key: %q, bubbles: true, cancelable: true })); })()`
		p.do(fmt.Sprintf(enter, "Enter"))
		if provider == "claude" {
			p.until("what to restore", `[...document.querySelectorAll(".pane .slash.rewind li")].some((row) => row.textContent === "Restore conversation")`)
			p.do(fmt.Sprintf(enter, "2"))
		}
		back := time.Now().Add(time.Minute)
		for p.read(mine) == before || !strings.Contains(p.read(`document.querySelector(".pane .composer textarea").value`), "touch relay-proof.txt") {
			if time.Now().After(back) {
				t.Fatalf("%s never went back to before the last message (the box says %s); the conversation:\n%s", name, p.read(`document.querySelector(".pane .composer .problem")?.textContent ?? ""`), p.read(`smoke.screen()`))
			}
			time.Sleep(300 * time.Millisecond)
		}
		t.Logf("%s went back to before the last message: %s of the person's messages left", name, p.read(mine))
		fill("")
	}

	store, err := storage.Open(ctx, filepath.Join(support, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sessions, err := store.Sessions(ctx)
	if err != nil || len(sessions) != 1 || sessions[0].Prompt != "" {
		t.Fatalf("stored sessions = %+v, %v; want one whose first message was delivered", sessions, err)
	}
	var results []string
	wait := time.Now().Add(15 * time.Second)
	for len(results) == 0 && time.Now().Before(wait) {
		reported, err := store.SessionEvents(ctx, sessions[0].ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range reported {
			if e.Kind == events.TurnEnded {
				results = append(results, e.Result)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(results) == 0 || !strings.Contains(strings.ToLower(results[0]), "ok") {
		t.Errorf("results in the database = %q, want the first saying ok", results)
	}
	// Claude Code and Codex tell of their subscription limits as they answer,
	// and the session's host stores them.
	var limits []string
	for wait := time.Now().Add(15 * time.Second); limited && len(limits) == 0 && time.Now().Before(wait); time.Sleep(200 * time.Millisecond) {
		readings, err := store.Usage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range readings {
			if r.Provider == provider && r.Verified {
				limits = append(limits, fmt.Sprintf("%s %.0f%% left", r.Key, r.Left))
			}
		}
	}
	if limited && len(limits) == 0 {
		t.Errorf("%s's limits never arrived from its session's host", name)
	}
	t.Logf("%s's limits: %s", name, strings.Join(limits, ", "))
	// A fork carries the conversation on as a copy in a session of its own,
	// which shows what was said before. Nothing is sent for this.
	said := `[...document.querySelectorAll(".pane .chat .item")].map((item) => item.innerText).join(" ")`
	fill("/fork")
	p.until("the fork command in the menu", `[...document.querySelectorAll(".pane .slash li b")].some((row) => row.textContent === "/fork")`)
	p.do(`document.querySelector(".pane .composer").requestSubmit()`)
	p.until("a second session, on a copy of the conversation", `smoke.text(".session b").length === 2 && smoke.text(".session b").some((title) => title.endsWith("(fork)"))`)
	for copied := time.Now().Add(time.Minute); !strings.Contains(p.read(said), "Reply with the single word ok"); time.Sleep(400 * time.Millisecond) {
		if time.Now().After(copied) {
			t.Fatalf("the fork of %s's conversation never showed what was said before; the conversation:\n%s", name, p.read(`smoke.screen()`))
		}
	}
	t.Logf("%s forked the conversation into a session of its own", name)

	// The conversation just had is in the provider's own records, as its
	// /resume would list it. Picked there, it is carried on in a session of
	// its own, which shows what was said before. Nothing is sent for this.
	fill("/resume")
	p.until("the resume command in the menu", `[...document.querySelectorAll(".pane .slash li b")].some((row) => row.textContent === "/resume")`)
	p.do(`document.querySelector(".pane .composer").requestSubmit()`)
	p.until("the provider's own conversations", `document.querySelectorAll("dialog[open] .resumelist .searchResult").length > 0`)
	t.Logf("%s keeps %s earlier conversations for the folder, the newest named %s", name, p.read(`document.querySelectorAll("dialog[open] .resumelist .searchResult").length`), p.read(`document.querySelector("dialog[open] .resumelist .searchResult span").textContent`))
	// Codex lets one program at a time write to a thread, and the two
	// sessions above still hold the two newest, so the one before them is
	// carried on.
	pick := 0
	if provider == "codex" {
		pick = 2
	}
	p.do(fmt.Sprintf(`document.querySelectorAll("dialog[open] .resumelist .searchResult")[%d].click()`, pick))
	p.until("a third session, carrying the conversation on", `smoke.text(".session b").length === 3 && !document.querySelector("dialog[open]")`)
	carried := time.Now().Add(time.Minute)
	for !strings.Contains(p.read(`[...document.querySelectorAll(".pane .chat .item")].map((item) => item.innerText).join(" ")`), "Reply with the single word ok") {
		if time.Now().After(carried) {
			t.Fatalf("the session carrying on %s's conversation never showed what was said before; the conversation:\n%s", name, p.read(`smoke.screen()`))
		}
		time.Sleep(400 * time.Millisecond)
	}
	for range 3 {
		p.do(`smoke.click("End session")`)
		p.until("the question", `document.querySelector("dialog[open] h2")?.textContent === "End this session?"`)
		left := p.read(`smoke.text(".session b").length`)
		p.do(`[...document.querySelectorAll("dialog[open] button")].find((b) => b.textContent.trim() === "End session").click()`)
		p.until("one session fewer", `String(smoke.text(".session b").length) !== "`+left+`"`)
		if p.read(`smoke.text(".session b").length`) != "0" {
			p.do(`document.querySelector(".session").click()`)
			p.until("the other session open", `!!document.querySelector(".pane .composer textarea")`)
		}
	}
	p.until("no sessions left", `smoke.text(".session b").length === 0`)
	quit()
	t.Logf("from a bare environment, %s answered %q through Relay", name, results[0])
}

// wordFile is a small Word document in base64.
func wordFile(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, part := range [][2]string{
		{"_rels/.rels", `<Relationships><Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<document><body><p><r><t>Ship the box.</t></r></p></body></document>`},
	} {
		w, err := z.Create(part[0])
		if err == nil {
			_, err = w.Write([]byte(part[1]))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}
