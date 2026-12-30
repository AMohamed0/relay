// Package models holds the models each provider's own tool says it offers,
// in the tool's own words. Relay keeps no list of its own: a new model or a
// new version is there as soon as the tool lists it.
package models

import (
	"regexp"
	"strings"
	"time"
	"unicode"
)

// Model is one model a tool offers.
type Model struct {
	// ID is what the tool is started with for this model.
	ID string `json:"id"`
	// Label is the tool's own name for it, such as "Fable 5.2".
	Label string `json:"label"`
	// Exact is the full model ID behind it, such as claude-fable-5-2, when
	// the tool says. It is the ID itself when the tool names no other.
	Exact string `json:"exact"`
	// Description is the tool's own line about it, when it has one.
	Description string `json:"description,omitempty"`
	// Older marks a version the tool lists apart from its current ones.
	Older bool `json:"older,omitempty"`
	// ThinkingOff says whether the model can run without extended thinking.
	// Nil means the tool did not say.
	ThinkingOff *bool `json:"thinkingOff,omitempty"`
	// Levels are the thinking levels the model can run at, mildest first.
	// Nil means the tool did not say, and empty that the model has none.
	Levels []string `json:"levels"`
}

// List is what one tool said it offers, and when.
type List struct {
	Provider string  `json:"provider"`
	Models   []Model `json:"models"`
	// Default is the exact ID of the model the tool starts with when it is
	// given none. Empty when the tool did not say.
	Default string `json:"default,omitempty"`
	// Version is the tool's own version when it gave the list, when it said.
	Version string    `json:"version,omitempty"`
	Read    time.Time `json:"read"`
}

// Family is a model ID with its version numbers left out: the words after
// the first that are not numbers. claude-fable-5-2 and claude-fable-5-1 are
// both "fable", gpt-6.3-astra is "astra" and gemini-4-neon-high is
// "neon-high". The first word names the maker and is left out too, so that
// one family can be matched across its versions however the maker numbers
// them.
func Family(id string) string {
	words := strings.Split(strings.ToLower(id), "-")
	if len(words) < 2 {
		return strings.ToLower(id)
	}
	var kept []string
	for _, word := range words[1:] {
		if word != "" && !number(word) {
			kept = append(kept, word)
		}
	}
	return strings.Join(kept, "-")
}

// number reports whether a word is a version or a date: digits, with dots.
func number(word string) bool {
	for _, r := range word {
		if !unicode.IsDigit(r) && r != '.' {
			return false
		}
	}
	return true
}

// Newest returns the model of a family that the tool lists first among its
// current ones, or among the older ones when it lists no current one. Tools
// list their newest versions first.
func Newest(list []Model, family string) (Model, bool) {
	family = strings.ToLower(family)
	var older *Model
	for i, m := range list {
		if Family(m.key()) != family {
			continue
		}
		if !m.Older {
			return m, true
		}
		if older == nil {
			older = &list[i]
		}
	}
	if older != nil {
		return *older, true
	}
	return Model{}, false
}

// MarkOlder marks every version of a family after the first the tool lists
// as older. Tools list their newest version of a family first.
func MarkOlder(list []Model) {
	seen := map[string]bool{}
	for i := range list {
		family := Family(list[i].key())
		if seen[family] {
			list[i].Older = true
		}
		seen[family] = true
	}
}

// key is the ID the model's family is read from: the exact one when known,
// since a tool's own short name such as "fable" names no version.
func (m Model) key() string {
	if m.Exact != "" {
		return m.Exact
	}
	return m.ID
}

// Find returns the model the tool is started with by id, or the one whose
// exact ID it is.
func Find(list []Model, id string) (Model, bool) {
	for _, m := range list {
		if m.ID == id {
			return m, true
		}
	}
	for _, m := range list {
		if m.Exact == id {
			return m, true
		}
	}
	return Model{}, false
}

// level is what the name of a thinking level looks like. Which ones there
// are is each tool's to say.
var level = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// IsLevel reports whether a tool can be started with a name as its thinking
// level.
func IsLevel(name string) bool { return level.MatchString(name) }
