// Package integration owns the optional services Relay can ask for help.
package integration

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Config contains preferences only. Credentials never cross the window bridge,
// whose debug logs can include method arguments and return values.
type Config struct {
	AutoTitle    bool   `json:"autoTitle"`
	SmartSummary bool   `json:"smartSummary"`
	Provider     string `json:"provider"`
	UseEnv       bool   `json:"useEnv"`
	GitHubMode   string `json:"githubMode"`
	GitHubEnv    bool   `json:"githubEnv"`
	SoundMode    string `json:"soundMode"`
	SoundInput   string `json:"soundInput"`
	SoundDone    string `json:"soundDone"`
	SoundVol     int    `json:"soundVol"`
	// Dictation is who listens when the person dictates.
	Dictation string `json:"dictation"`
}

// Who can listen. Claude Code sends the sound to Anthropic.
const (
	DictationClaude = "claude"
	DictationApple  = "apple"
)

// Default sound preferences chosen for Relay alerts.
const (
	DefaultSoundMode  = "background-or-inactive"
	DefaultSoundInput = "macos:Funk"
	DefaultSoundDone  = "macos:Glass"
	DefaultSoundVol   = 75
)

// MacOSSounds lists the built-in sounds shipped in /System/Library/Sounds.
var MacOSSounds = []string{
	"Basso", "Blow", "Bottle", "Frog", "Funk", "Glass", "Hero",
	"Morse", "Ping", "Pop", "Purr", "Sosumi", "Submarine", "Tink",
}

var customSoundName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]{0,95}\.(?:mp3|m4a|wav|aiff|aif|caf)$`)

// ValidSound reports whether id is a safe built-in, silent, or imported custom sound ID.
func ValidSound(id string) bool {
	if id == "none" {
		return true
	}
	if name, ok := strings.CutPrefix(id, "macos:"); ok {
		return slices.Contains(MacOSSounds, name)
	}
	if file, ok := strings.CutPrefix(id, "custom:"); ok {
		return !strings.Contains(file, "..") && customSoundName.MatchString(file)
	}
	return false
}

func (c Config) withDefaults() Config {
	if c.SoundMode == "" {
		c.SoundMode = DefaultSoundMode
	}
	if c.SoundInput == "" {
		c.SoundInput = DefaultSoundInput
	}
	if c.SoundDone == "" {
		c.SoundDone = DefaultSoundDone
	}
	if c.SoundVol == 0 {
		c.SoundVol = DefaultSoundVol
	}
	if c.Dictation == "" {
		c.Dictation = DictationClaude
	}
	return c
}

var envKeys = map[string]string{
	"anthropic": "ANTHROPIC_API_KEY", "openai": "OPENAI_API_KEY", "gemini": "GEMINI_API_KEY",
}

func (c Config) valid() bool {
	switch c.GitHubMode {
	case "api", "off", "gh":
	default:
		return false
	}
	switch c.SoundMode {
	case "", "background-or-inactive", "background", "always", "off":
	default:
		return false
	}
	if c.SoundInput != "" && !ValidSound(c.SoundInput) {
		return false
	}
	if c.SoundDone != "" && !ValidSound(c.SoundDone) {
		return false
	}
	if c.SoundVol < 0 || c.SoundVol > 100 {
		return false
	}
	if c.Dictation != "" && c.Dictation != DictationClaude && c.Dictation != DictationApple {
		return false
	}
	return envKeys[c.Provider] != "" || c.Provider == "claude" || c.Provider == "codex"
}

type Preferences struct {
	mu         sync.RWMutex
	config     Config
	path       string
	executable func(string) (string, error)
}

func Load(support string, executable func(string) (string, error)) *Preferences {
	p := &Preferences{path: filepath.Join(support, "preferences.json"), executable: executable,
		config: (Config{Provider: "claude", GitHubMode: "gh"}).withDefaults()}
	var saved Config
	data, err := os.ReadFile(p.path)
	if err == nil && json.Unmarshal(data, &saved) == nil && saved.valid() {
		p.config = saved.withDefaults()
	} else if !errors.Is(err, os.ErrNotExist) {
		// A damaged file may have disabled GitHub queries. Fail closed.
		p.config.GitHubMode = "off"
	}
	return p
}

func (p *Preferences) Current() Config {
	if p == nil {
		return (Config{Provider: "claude", GitHubMode: "off"}).withDefaults()
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.config.withDefaults()
}

func (p *Preferences) Save(c Config) error {
	c = c.withDefaults()
	if !c.valid() {
		return errors.New("unknown provider, GitHub mode, dictation, or sound setting")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	f, err := os.CreateTemp(filepath.Dir(p.path), ".preferences-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(c)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), p.path); err != nil {
		return err
	}
	p.config = c
	return nil
}

func (p *Preferences) GitHub() (mode, token string) {
	c := p.Current()
	if c.GitHubMode != "api" {
		return c.GitHubMode, ""
	}
	if !c.GitHubEnv {
		return "api", readKey("github")
	}
	if key := os.Getenv("GH_TOKEN"); key != "" {
		return "api", key
	}
	return "api", os.Getenv("GITHUB_TOKEN")
}

// HasKey reports whether a credential is saved in Keychain for the account.
// The value is never read.
func HasKey(account string) bool {
	if envKeys[account] == "" && account != "github" {
		return false
	}
	return hasKey(account)
}

// EditKey opens the native secure field, or removes the selected credential.
func EditKey(account string, remove bool) (bool, error) {
	if envKeys[account] == "" && account != "github" {
		return false, errors.New("unknown account")
	}
	return editKey(account, remove)
}
