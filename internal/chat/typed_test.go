package chat

import (
	"slices"
	"strings"
	"testing"
)

func TestWhatTheCoreTypesBecomesMessages(t *testing.T) {
	for name, c := range map[string]struct {
		typed string
		want  []string
	}{
		"a line and Return":             {"hello there\r", []string{"hello there"}},
		"a paste keeps its line breaks": {"\x1b[200~first line\nsecond line\x1b[201~\r", []string{"first line\nsecond line"}},
		"two messages":                  {"\x1b[200~one\x1b[201~\r\x1b[200~two\x1b[201~\r", []string{"one", "two"}},
		"nothing but Return":            {"\r\r  \r", nil},
		"an escape that is no mark":     {"a\x1b[Zb\r", []string{"a[Zb"}},
		"not sent without Return":       {"\x1b[200~still typing\x1b[201~", nil},
		"control characters dropped":    {"a\x03\x04b\tc\n", []string{"ab\tc"}},
	} {
		var got []string
		Typed(strings.NewReader(c.typed), func(text string) { got = append(got, text) })
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q became %q, want %q", name, c.typed, got, c.want)
		}
	}
}
