package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AMohamed0/relay/internal/integration"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Settings exposes preferences and credential management, never credential reads.
type Settings struct{ Backend *Backend }

func (s *Settings) Get() integration.Config { return s.Backend.Preferences.Current() }
func (s *Settings) Save(c integration.Config) error {
	if err := s.Backend.Preferences.Save(c); err != nil {
		return err
	}
	if s.Backend.SettingsChanged != nil {
		s.Backend.SettingsChanged()
	}
	return nil
}
func (s *Settings) EditKey(account string, remove bool) (bool, error) {
	ok, err := application.InvokeSyncWithResultAndError(func() (bool, error) { return integration.EditKey(account, remove) })
	if err == nil && s.Backend.SettingsChanged != nil {
		s.Backend.SettingsChanged()
	}
	return ok, err
}

// KeyStatus says which credentials have a saved Keychain item. It is only
// existence: the values are never read here.
func (s *Settings) KeyStatus() map[string]bool {
	status := map[string]bool{}
	for _, account := range []string{"anthropic", "openai", "gemini", "github"} {
		status[account] = integration.HasKey(account)
	}
	return status
}

// CheckHelper runs the helper on a fixed sample and returns the title it
// made. It checks the settings the dialog shows, saved or not, so the answer
// is about the helper the person is looking at. Failures say why in plain words.
func (s *Settings) CheckHelper(ctx context.Context, c integration.Config) (string, error) {
	return s.Backend.Preferences.CheckTitle(ctx, c)
}

// UpdateInfo compares the running version with the latest published release.
type UpdateInfo struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	Newer   bool   `json:"newer"`
	URL     string `json:"url"`
}

const releasesPage = "https://github.com/AMohamed0/relay/releases/latest"

// CheckUpdate asks GitHub for the latest release. Only the release's version
// and its page are read.
func (s *Settings) CheckUpdate(ctx context.Context) (UpdateInfo, error) {
	info := UpdateInfo{Current: s.Version(), URL: releasesPage}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var release struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	headers := map[string]string{"Accept": "application/vnd.github+json", "User-Agent": "Relay"}
	if err := integration.Get(ctx, integration.ReleaseURL, headers, &release); err != nil {
		return info, errors.New("Relay could not check for updates. Check your connection and try again")
	}
	latest := strings.TrimPrefix(release.TagName, "v")
	if _, ok := parseVersion(latest); !ok {
		return info, errors.New("GitHub sent a release that Relay cannot read")
	}
	if strings.HasPrefix(release.HTMLURL, "https://github.com/AMohamed0/relay/releases/") {
		info.URL = release.HTMLURL
	}
	info.Latest = latest
	info.Newer = newerVersion(latest, info.Current)
	return info, nil
}

// Version is the version of the app that is running, or nothing when Relay
// was not started from an app bundle.
func (s *Settings) Version() string { return version() }

var version = sync.OnceValue(func() string {
	program, err := os.Executable()
	if err != nil {
		return ""
	}
	return bundleVersion(program)
})

var shortVersion = regexp.MustCompile(`<key>CFBundleShortVersionString</key>\s*<string>((?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))</string>`)

// plainVersion is a three-part number such as 1.2.10, with no suffix.
var plainVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	match := plainVersion.FindStringSubmatch(v)
	if match == nil {
		return out, false
	}
	for i := range out {
		n, err := strconv.Atoi(match[i+1])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// newerVersion compares numbers part by part, so 1.10.0 is newer than 1.9.0.
// An unknown current version is never reported as out of date.
func newerVersion(latest, current string) bool {
	a, okA := parseVersion(latest)
	b, okB := parseVersion(current)
	if !okA || !okB {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

// bundleVersion reads the version the build stamped into the bundle that
// holds program, the one Finder shows. Anything that is not a plain version
// counts as none.
func bundleVersion(program string) string {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(program), "..", "Info.plist"))
	if err != nil {
		return ""
	}
	if found := shortVersion.FindSubmatch(data); found != nil {
		return string(found[1])
	}
	return ""
}
