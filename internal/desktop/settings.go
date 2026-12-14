package desktop

import (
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
