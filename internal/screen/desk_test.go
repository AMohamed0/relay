package screen_test

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/screen"
	"github.com/AMohamed0/relay/internal/screen/screentest"
)

func TestMain(m *testing.M) {
	screentest.Main()
	os.Exit(m.Run())
}

// heard keeps what a desk tells.
type heard struct {
	mu   sync.Mutex
	page *screen.Page
	said []string
	over []int
}

func (h *heard) Show(_ int, page screen.Page) { h.mu.Lock(); h.page = &page; h.mu.Unlock() }
func (h *heard) Said(_ int, said []screen.Said) {
	h.mu.Lock()
	for _, one := range said {
		text := one.Text()
		if one.Warn {
			text = "warned: " + text
		}
		h.said = append(h.said, text)
	}
	h.mu.Unlock()
}
func (h *heard) Over(run int) { h.mu.Lock(); h.page, h.over = nil, append(h.over, run); h.mu.Unlock() }

func (h *heard) until(t *testing.T, what string, right func(*heard) bool) screen.Page {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		h.mu.Lock()
		if right(h) {
			defer h.mu.Unlock()
			if h.page != nil {
				return *h.page
			}
			return screen.Page{}
		}
		h.mu.Unlock()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t.Fatalf("%s did not happen: page %+v, said %q, over %v", what, h.page, h.said, h.over)
	return screen.Page{}
}

func (h *heard) shows(t *testing.T, title string) screen.Page {
	t.Helper()
	return h.until(t, "the page "+title, func(h *heard) bool { return h.page != nil && h.page.Title == title })
}

func desk(t *testing.T, first string) (*screen.Desk, *heard) {
	t.Helper()
	t.Parallel()
	term, err := screen.Start(screentest.Program(first))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(term.Close)
	h := &heard{}
	manner := screentest.Manner
	if first == screentest.Under {
		manner = screentest.UnderManner
	}
	return screen.NewDesk(term, manner, h), h
}

func ready(t *testing.T) (*screen.Desk, *heard) {
	t.Helper()
	d, h := desk(t, "")
	if page, err := d.Ready(10 * time.Second); page != nil || err != nil {
		t.Fatalf("ready = %+v, %v", page, err)
	}
	return d, h
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestWhatACommandSaysIsTold(t *testing.T) {
	d, h := ready(t)
	for i, one := range []struct{ command, want string }{
		{"/say", "• It is done"}, {"/fail", "warned: ■ It did not work"}, {"/say", "• It is done"}, {"/report", "• Report\n  Size    Small\n  Sounds  on"}, {"/nosuch", "warned: ■ Unknown /nosuch"},
	} {
		must(t, d.Run(i+1, one.command))
		h.until(t, one.command, func(h *heard) bool {
			return slices.Contains(h.over, i+1) && len(h.said) == i+1 && h.said[i] == one.want
		})
	}
}

func TestAListIsPickedFromByWhatItSays(t *testing.T) {
	d, h := ready(t)
	must(t, d.Run(1, "/pick"))
	page := h.shows(t, "Choose a size")
	want := []screen.Choice{{Label: "Small", At: true}, {Label: "Medium", Note: "The usual", Current: true}, {Label: "Large"}}
	if !slices.Equal(page.Options, want) {
		t.Fatalf("choices = %+v", page.Options)
	}
	if err := d.Pick("another page", "Large", 0); err != screen.ErrChanged {
		t.Errorf("a click on another page: %v", err)
	}
	if err := d.Pick(page.ID, "Huge", 0); err != screen.ErrChanged {
		t.Errorf("a click on a choice that is not there: %v", err)
	}
	if err := d.Key(page.ID, "x", "", 0); err != screen.ErrChanged {
		t.Errorf("a key the page does not offer: %v", err)
	}
	must(t, d.Pick(page.ID, "Large", 0))
	h.until(t, "the end", func(h *heard) bool { return slices.Contains(h.over, 1) })
	if err := d.Pick(page.ID, "Large", 0); err != screen.ErrChanged {
		t.Errorf("a click after the end: %v", err)
	}
}

func TestASwitchStaysOnItsPage(t *testing.T) {
	d, h := ready(t)
	must(t, d.Run(1, "/check"))
	page := h.shows(t, "Switches")
	must(t, d.Pick(page.ID, "Lights", 0))
	h.until(t, "both on", func(h *heard) bool {
		return h.page != nil && len(h.page.Options) == 2 && h.page.Options[0].Check == "on" && h.page.Options[1].Check == "on"
	})
	// A key is about the line the person marked, not the one the program did.
	must(t, d.Key(page.ID, "space", "Sounds", 1))
	h.until(t, "the first one off", func(h *heard) bool {
		return h.page != nil && h.page.Options[0].Check == "off" && h.page.Options[1].Check == "on"
	})
	if d.Key(page.ID, "space", "Lights", 1) == nil {
		t.Error("a key was pressed on a line that has moved")
	}
	if !d.Leave(func() bool { return true }) {
		t.Error("the page could not be left")
	}
}

func TestAListIsNarrowedALetterAtATime(t *testing.T) {
	d, h := ready(t)
	must(t, d.Run(1, "/find"))
	page := h.shows(t, "Fruit")
	if page.Search != "Type to search" {
		t.Fatalf("page = %+v", page)
	}
	// All of it is typed on the page as it was first shown.
	for _, text := range []string{"a", "ap", "app", "ap", "apr"} {
		must(t, d.Write(page.ID, text, false))
	}
	page = h.until(t, "one fruit", func(h *heard) bool { return h.page != nil && h.page.Query == "apr" && len(h.page.Options) == 1 })
	if page.Search != "Type to search" || len(page.Lead) != 0 {
		t.Errorf("page = %+v", page)
	}
	must(t, d.Pick(page.ID, "Apricot", 0))
	h.until(t, "what was taken", func(h *heard) bool { return slices.Contains(h.said, "• Took Apricot") })
}

func TestAFieldIsWrittenIn(t *testing.T) {
	d, h := ready(t)
	must(t, d.Run(1, "/ask"))
	page := h.shows(t, "Rename")
	if page.Input == nil || *page.Input != (screen.Input{Label: "New name", Value: "Old name"}) {
		t.Fatalf("field = %+v", page.Input)
	}
	if d.Write(page.ID, "two\rlines", true) == nil {
		t.Error("a line that presses Enter by itself was typed")
	}
	must(t, d.Write(page.ID, "Better name", true))
	h.until(t, "the new name", func(h *heard) bool { return slices.Contains(h.said, "• Renamed to Better name") })
}

func TestTabsAreTurned(t *testing.T) {
	d, h := ready(t)
	must(t, d.Run(1, "/pages"))
	page := h.shows(t, "Pages")
	if !slices.Equal(page.Tabs, []screen.Tab{{Label: "First", On: true}, {Label: "Second"}}) {
		t.Fatalf("tabs = %+v", page.Tabs)
	}
	must(t, d.Turn(page.ID, "Second"))
	h.until(t, "the second page", func(h *heard) bool {
		return h.page != nil && h.page.Tabs[1].On && h.page.Options[0].Label == "Two"
	})
}

func TestTheMenuIsReadWithoutRunningAnything(t *testing.T) {
	d, h := ready(t)
	all, err := d.Menu(context.Background())
	must(t, err)
	var names []string
	for _, one := range all {
		names = append(names, one.Label[1:])
	}
	if !slices.Equal(names, screentest.Commands) {
		t.Errorf("menu = %q", names)
	}
	must(t, d.Run(1, "/say"))
	h.until(t, "the next command", func(h *heard) bool { return slices.Contains(h.over, 1) })
	if len(h.said) != 1 {
		t.Errorf("reading the menu ran something: %q", h.said)
	}
}

// Some programs open everything under their message box, and look idle until
// they have taken a command.
func TestAProgramThatOpensItsPagesUnderTheBox(t *testing.T) {
	d, h := desk(t, screentest.Under)
	if page, err := d.Ready(10 * time.Second); page != nil || err != nil {
		t.Fatalf("ready = %+v, %v", page, err)
	}
	all, err := d.Menu(context.Background())
	must(t, err)
	var names []string
	for _, one := range all {
		names = append(names, one.Label[1:])
	}
	if !slices.Equal(names, screentest.Commands) {
		t.Errorf("menu = %q", names)
	}
	must(t, d.Run(1, "/say"))
	h.until(t, "what it said", func(h *heard) bool { return slices.Contains(h.over, 1) })
	if !slices.Equal(h.said, []string{"• It is done"}) {
		t.Errorf("said %q", h.said)
	}
	must(t, d.Run(2, "/pick"))
	page := h.shows(t, "Choose a size")
	if len(h.over) != 1 || len(page.Options) != 3 || !slices.Equal(page.Keys, []screen.Key{{Name: "enter", Label: "Save"}, {Name: "esc", Label: "Close"}}) {
		t.Errorf("over %v, page = %+v", h.over, page)
	}
	must(t, d.Pick(page.ID, "Large", 0))
	h.until(t, "the end", func(h *heard) bool { return slices.Contains(h.over, 2) })
	// A command that sends a prompt is over once that is answered.
	must(t, d.Run(3, "/send"))
	sent := time.Now()
	h.until(t, "the end of the prompt", func(h *heard) bool { return slices.Contains(h.over, 3) })
	if took := time.Since(sent); took > 3500*time.Millisecond {
		t.Errorf("the program was not seen at work: it took %v", took)
	}
	if last := h.said[len(h.said)-1]; last != "  hello" {
		t.Errorf("the command was over after %q", h.said)
	}
}

func TestAQuestionAtTheStartIsThePersonsToAnswer(t *testing.T) {
	d, h := desk(t, "trust")
	page, err := d.Ready(10 * time.Second)
	if err != nil || page == nil || page.Title != "Do you trust this folder?" {
		t.Fatalf("ready = %+v, %v", page, err)
	}
	must(t, d.Pick(page.ID, "Yes, go on", 0))
	if page, err := d.Ready(10 * time.Second); page != nil || err != nil {
		t.Fatalf("after the answer: %+v, %v", page, err)
	}
	must(t, d.Run(1, "/say"))
	h.until(t, "the command", func(h *heard) bool { return slices.Contains(h.said, "• It is done") })
}

func TestAProgramThatEndsIsOver(t *testing.T) {
	d, h := ready(t)
	must(t, d.Run(1, "/leave"))
	h.until(t, "the end", func(h *heard) bool { return slices.Contains(h.over, 1) })
	select {
	case <-d.Term().Done():
	case <-time.After(5 * time.Second):
		t.Error("the program is still there")
	}
}
