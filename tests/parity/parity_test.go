// Package parity holds Relay to its parity ledger: the list, in docs/parity,
// of everything each provider's own chat box does and how far Relay matches
// it. The ledger is only useful if no row is lost or quietly left behind, so
// these checks read it the way a reviewer would and fail on anything that
// would let a row slip.
package parity

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// remaining is how many rows of each ledger are still missing or partial.
// It is a ratchet: work that finishes a row lowers its number in the same
// change, and a new row that is not finished raises it, where a reviewer
// sees that it was meant.
var remaining = map[string]int{
	"claude-code.md": 126,
	"codex.md":       170,
	"antigravity.md": 111,
}

// dir is where the ledgers live, from this test's folder.
const dir = "../../docs/parity"

// prefixes gives each ledger the start of its IDs.
var prefixes = map[string]string{
	"claude-code.md": "CC",
	"codex.md":       "CX",
	"antigravity.md": "AG",
}

// sections are the headings every ledger has, in this order, with the code
// their rows' IDs carry.
var sections = []struct{ heading, code string }{
	{"Commands", "CMD"},
	{"Input", "IN"},
	{"Keys", "KEY"},
	{"Around the box", "BOX"},
	{"Dialogs", "ASK"},
	{"Conversation", "TXT"},
	{"Sessions", "SES"},
}

var statuses = []string{"done", "partial", "missing", "impossible", "declined"}

const header = "| ID | Item | What the CLI does | How Relay does it | Status | Note |"

var id = regexp.MustCompile(`^([A-Z]{2})-([A-Z]{2,3})-(\d{3})$`)

// row is one line of a ledger table.
type row struct {
	line                 int
	section              string
	id, status, note     string
	cells                int
	number               int
	idPrefix, idSection  string
	malformedIdentifier  bool
	emptyItemOrBehaviour bool
}

// ledger is one file read into its rows, with whatever made it unreadable.
type ledger struct {
	rows     []row
	headings []string
	problems []string
}

// cells splits a table line on the bars that are not escaped. A cell may
// hold a bar written as \|, which Markdown shows as a bar.
func cells(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	if strings.HasSuffix(line, "|") && !strings.HasSuffix(line, `\|`) {
		line = line[:len(line)-1]
	}
	var out []string
	var cell strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '|':
			cell.WriteString(`\|`)
			i++
		case line[i] == '|':
			out = append(out, strings.TrimSpace(cell.String()))
			cell.Reset()
		default:
			cell.WriteByte(line[i])
		}
	}
	return append(out, strings.TrimSpace(cell.String()))
}

// read parses one ledger. A table line before the first heading, or a
// table without the agreed header, is a problem: a row there would be
// counted nowhere.
func read(t *testing.T, name string) ledger {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	var l ledger
	section := ""
	for i, line := range strings.Split(string(data), "\n") {
		number := i + 1
		trimmed := strings.TrimSpace(line)
		if heading, ok := strings.CutPrefix(trimmed, "## "); ok {
			section = heading
			l.headings = append(l.headings, heading)
			continue
		}
		if !strings.HasPrefix(trimmed, "|") {
			continue
		}
		if section == "" {
			l.problems = append(l.problems, fmt.Sprintf("line %d is a table row before any section heading", number))
			continue
		}
		if trimmed == header || strings.HasPrefix(trimmed, "|---") {
			continue
		}
		parts := cells(trimmed)
		r := row{line: number, section: section, cells: len(parts)}
		if len(parts) > 0 {
			r.id = parts[0]
		}
		if len(parts) == 6 {
			r.status, r.note = parts[4], parts[5]
			r.emptyItemOrBehaviour = parts[1] == "" || parts[2] == "" || parts[3] == ""
		}
		if m := id.FindStringSubmatch(r.id); m != nil {
			r.idPrefix, r.idSection = m[1], m[2]
			r.number, _ = strconv.Atoi(m[3])
		} else {
			r.malformedIdentifier = true
		}
		if r.id == "ID" {
			l.problems = append(l.problems, fmt.Sprintf("line %d is a table header that is not exactly %q", number, header))
			continue
		}
		l.rows = append(l.rows, r)
	}
	return l
}

// ledgers are the ledger files on disk: every Markdown file in the folder
// except its README.
func ledgers(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") && entry.Name() != "README.md" {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names
}

// A ledger added to the folder must be held to the same rules, and one that
// is renamed or removed must not leave its count behind to pass on nothing.
func TestEveryLedgerIsKnown(t *testing.T) {
	var known []string
	for name := range remaining {
		known = append(known, name)
	}
	sort.Strings(known)
	if found := ledgers(t); !slices.Equal(found, known) {
		t.Errorf("the ledgers in docs/parity are %q and the ones this test knows are %q. Add a new ledger to remaining and prefixes, or remove a gone one", found, known)
	}
	for name := range remaining {
		if prefixes[name] == "" {
			t.Errorf("%s has a count in remaining but no ID prefix in prefixes", name)
		}
	}
}

// Every row must be readable as it stands: a row with a missing cell or a
// stray bar shifts its status into the wrong column, and an ID that is
// reused or out of place makes "finished CX-CMD-012" mean two things.
func TestEveryLedgerRowIsWellFormed(t *testing.T) {
	for _, name := range ledgers(t) {
		t.Run(name, func(t *testing.T) {
			l := read(t, name)
			for _, problem := range l.problems {
				t.Error(problem)
			}
			var want []string
			for _, s := range sections {
				want = append(want, s.heading)
			}
			if !slices.Equal(l.headings, want) {
				t.Errorf("the sections are %q and must be exactly %q, in that order", l.headings, want)
			}
			if len(l.rows) < len(sections) {
				t.Fatalf("only %d rows were read, so the checks would pass on nothing", len(l.rows))
			}
			codes := map[string]string{}
			for _, s := range sections {
				codes[s.heading] = s.code
			}
			seen := map[string]int{}
			last := map[string]int{}
			for _, r := range l.rows {
				where := fmt.Sprintf("line %d (%s)", r.line, r.id)
				if r.cells != 6 {
					t.Errorf("%s has %d cells and needs 6. A bar inside a cell must be written as \\|", where, r.cells)
					continue
				}
				switch {
				case r.malformedIdentifier:
					t.Errorf("%s has an ID that is not like %s-CMD-001", where, prefixes[name])
				case r.idPrefix != prefixes[name]:
					t.Errorf("%s has an ID that starts %s, and this ledger's start %s", where, r.idPrefix, prefixes[name])
				case r.idSection != codes[r.section]:
					t.Errorf("%s is under %q, whose IDs carry %s", where, r.section, codes[r.section])
				case r.number <= last[r.section]:
					t.Errorf("%s comes after number %03d in %q. IDs only grow within a section; give a new row the next free number", where, last[r.section], r.section)
				}
				if r.number > last[r.section] {
					last[r.section] = r.number
				}
				if earlier, ok := seen[r.id]; ok {
					t.Errorf("%s repeats the ID first used on line %d", where, earlier)
				} else {
					seen[r.id] = r.line
				}
				if r.emptyItemOrBehaviour {
					t.Errorf("%s leaves the item, what the CLI does or how Relay does it empty", where)
				}
				if !slices.Contains(statuses, r.status) {
					t.Errorf("%s has the status %q, which is not one of %q", where, r.status, statuses)
				}
				// A partial row must say what is left, or nobody can
				// finish it. An impossible row must say why, or it is
				// only a row nobody wanted to do. A declined row must say
				// who did not want it.
				if (r.status == "partial" || r.status == "impossible" || r.status == "declined") && r.note == "" {
					t.Errorf("%s is %s with an empty note. Say %s", where, r.status, map[string]string{
						"partial": "what is missing", "impossible": "what shows there is no route", "declined": "who decided it and when",
					}[r.status])
				}
			}
		})
	}
}

// The number of unfinished rows only moves on purpose. Finishing work
// without lowering the count would let a later change undo it unnoticed,
// and adding unfinished rows without raising it would hide new gaps.
func TestUnfinishedRowsMatchTheRecordedCount(t *testing.T) {
	for _, name := range ledgers(t) {
		t.Run(name, func(t *testing.T) {
			l := read(t, name)
			count := map[string]int{}
			var open []string
			for _, r := range l.rows {
				count[r.status]++
				if r.status == "missing" || r.status == "partial" {
					open = append(open, r.id)
				}
			}
			t.Logf("%s: %d done, %d partial, %d missing, %d impossible, %d declined", name, count["done"], count["partial"], count["missing"], count["impossible"], count["declined"])
			recorded, ok := remaining[name]
			if !ok {
				t.Fatalf("%s has no count in remaining", name)
			}
			switch {
			case len(open) < recorded:
				t.Errorf("%s has %d rows missing or partial and remaining records %d. Rows were finished: lower remaining[%q] to %d in this change.\nStill open: %s",
					name, len(open), recorded, name, len(open), strings.Join(open, " "))
			case len(open) > recorded:
				t.Errorf("%s has %d rows missing or partial and remaining records %d. If the new unfinished rows are meant, raise remaining[%q] to %d; otherwise finish them.\nStill open: %s",
					name, len(open), recorded, name, len(open), strings.Join(open, " "))
			}
		})
	}
}
