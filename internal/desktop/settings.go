package desktop

import (
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/AMohamed0/relay/internal/integration"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Settings exposes preferences and credential management, never credential reads.
type Settings struct{ Backend *Backend }

func (s *Settings) Get() integration.Config         { return s.Backend.Preferences.Current() }
func (s *Settings) Save(c integration.Config) error { return s.Backend.Preferences.Save(c) }
func (s *Settings) EditKey(account string, remove bool) (bool, error) {
	return application.InvokeSyncWithResultAndError(func() (bool, error) { return integration.EditKey(account, remove) })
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
