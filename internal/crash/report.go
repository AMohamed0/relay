package crash

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"time"
)

// Never save free text, even from the panic message. Paths, function
// arguments, environment values, credentials, prompts and code all drop
// out. Only known Relay source locations can cross this boundary.
const source = `(?:cmd/relay-desktop/main|internal/(?:` +
	`app/(?:alerts|app|drop_callback_darwin|drop_darwin|drop_other|frames_darwin|frames_other|menu|reopen_darwin|reopen_other|window)|autopilot/(?:deliver|engine|goal|recovery|returns|router|routing)|backstage/(?:backstage|menu)|` +
	`chat/(?:chat|draft|earlier|form|host|panel|peer_darwin|run|setup|shell|typed)|crash/(?:monitor|report)|` +
	`desktop/(?:appearance|arrange|attach|autopilot|capture|capture_darwin|capture_other|chat_files|chats|compare|copies|crashes|desktop|find|folders|goals|handoffs|incidents|models|pool|providers|pull|pull_monitor|recap|repositories|reveal|reviews|reviews_darwin|sessions|settings|skills|sound|sound_darwin|spending|tasks|updates|usage|voice|voice_callback_darwin|voice_claude|voice_darwin|workspaces)|` +
	`document/(?:document|markdown|older|slides|word|workbook)|` +
	`events/events|handoff/(?:checkpoint|handoff|local|text)|integration/(?:cli|helpers|http|keychain_darwin|preferences)|mcpserver/server|models/(?:models|prices)|` +
	`notify/notify|prompts/prompts|providers/(?:antigravity/(?:antigravity|chat|commands|draft|earlier|form|models|modes|parity|rules|shell|terminal|usage)|claude/(?:ask|cards|chat|commands|controls|dictate|draft|earlier|elicit|extras|launch|limits|manage|models|modes|notices|rewind|said|settings|shell|spent|terminal)|codex/(?:ask|chat|codex|draft|earlier|gateway|models|modes|parity|protocol|said|shell|slash|spent|terminal|usage))|` +
	`repo/repo|screen/(?:ansi|desk|read|screentest/program|spoken|term|vt)|session/(?:deliver|environment|launcher|tell|version)|storage/(?:autopilot|bulk|checkpoints|comparisons|goals|handoffs|incidents|menus|models|proposals|pulls|said|spent|store|tasks|usage|workspaces)|` +
	`task/(?:copy|proposal|reconcile|task)|terminal/(?:client|core|events|types)|usage/(?:limits|return|usage)|wallpaper/(?:inspect_darwin|luminance|show_darwin|show_other|wallpaper)|workspace/workspace` +
	`))\.go:[1-9][0-9]{0,5}`

var (
	frame    = regexp.MustCompile(`(?m)^\t[^\n]*/(` + source + `)(?: \+0x[0-9a-f]+)?$`)
	location = regexp.MustCompile(`^` + source + `$`)
	revision = regexp.MustCompile(`^[a-f0-9]{12}$`)
	filename = regexp.MustCompile(`^report-[0-9]+-[A-Z2-7]+\.json$`)
)

type Report struct {
	When    time.Time
	Kind    string
	Build   string
	Frames  []string
	support string
	name    string
}

// Capture saves only the diagnostics needed to locate a crash.
func Capture(support, trace string) error {
	r := Report{When: time.Now().UTC(), Kind: "Runtime crash"}
	if strings.HasPrefix(trace, "panic:") {
		r.Kind = "Panic"
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && len(setting.Value) >= 12 && revision.MatchString(setting.Value[:12]) {
				r.Build = setting.Value[:12]
			}
		}
	}
	for _, match := range frame.FindAllStringSubmatch(trace, 8) {
		r.Frames = append(r.Frames, match[1])
	}
	root, err := os.OpenRoot(support)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll("crashes", 0o700); err != nil {
		return err
	}
	name := fmt.Sprintf("crashes/report-%d-%s.json", r.When.UnixNano(), rand.Text())
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(file).Encode(r)
	return errors.Join(err, file.Close())
}

// List returns every valid pending report, newest first. Neither names nor
// contents are supplied by the webview. Skip corrupt or incomplete files.
func List(support string) []*Report {
	root, err := os.OpenRoot(support)
	if err != nil {
		return nil
	}
	defer root.Close()
	entries, _ := fs.ReadDir(root.FS(), "crashes")
	var reports []*Report
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !filename.MatchString(entry.Name()) {
			continue
		}
		name := filepath.Join("crashes", entry.Name())
		file, err := root.Open(name)
		if err != nil {
			continue
		}
		var r Report
		err = json.NewDecoder(io.LimitReader(file, 4096)).Decode(&r)
		_ = file.Close()
		if err == nil && !r.When.IsZero() {
			r.support, r.name = support, name
			reports = append(reports, &r)
		}
	}
	slices.SortFunc(reports, func(a, b *Report) int { return b.When.Compare(a.When) })
	return reports
}

// Latest snapshots the newest pending report, if there is one.
func Latest(support string) *Report {
	if reports := List(support); len(reports) > 0 {
		return reports[0]
	}
	return nil
}

// Remove deletes the pending report with that ID. Only names Relay wrote
// are accepted, so an ID can never reach outside the crashes folder.
func Remove(support, id string) error {
	if !filename.MatchString(id + ".json") {
		return errors.New("crash: unknown report")
	}
	root, err := os.OpenRoot(support)
	if err != nil {
		return err
	}
	defer root.Close()
	err = root.Remove(filepath.Join("crashes", id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ID names the report in the window. It is the file's name without its extension.
func (r *Report) ID() string {
	return strings.TrimSuffix(filepath.Base(r.name), ".json")
}

// Path is where the report is saved, for showing it in Finder.
func (r *Report) Path() string {
	return filepath.Join(r.support, r.name)
}

// Text rebuilds the public report from the allowlist, even if the local
// file has been edited since the crash. The banner and issue share it.
func (r *Report) Text() string {
	kind := "Runtime crash"
	if r.Kind == "Panic" {
		kind = r.Kind
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s in Relay on %s/%s\n%s", kind, runtime.GOOS, runtime.GOARCH, r.When.UTC().Format(time.RFC3339))
	if revision.MatchString(r.Build) {
		fmt.Fprintf(&b, "\nBuild %s", r.Build)
	}
	for _, site := range r.Frames[:min(len(r.Frames), 8)] {
		if location.MatchString(site) {
			fmt.Fprintf(&b, "\n%s", site)
		}
	}
	return b.String()
}

// IssueURL only constructs a link. Opening it requires a click in the banner.
func (r *Report) IssueURL() string {
	query := url.Values{"title": {"Relay crash"}, "body": {r.Text()}}
	return "https://github.com/AMohamed0/relay/issues/new?" + query.Encode()
}

func (r *Report) Dismiss() error {
	root, err := os.OpenRoot(r.support)
	if err != nil {
		return err
	}
	defer root.Close()
	err = root.Remove(r.name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
