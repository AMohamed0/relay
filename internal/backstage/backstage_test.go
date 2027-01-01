package backstage

import (
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/screen"
	"github.com/AMohamed0/relay/internal/screen/screentest"
)

func TestMain(m *testing.M) {
	screentest.Main()
	os.Exit(m.Run())
}

// window keeps what a stage tells, as the window would see it.
type window struct {
	chat.Sink
	mu     sync.Mutex
	panel  chat.Panel
	items  []chat.Item
	acting []bool
	menus  int
	opened int
	term   *screen.Term
}

func (w *window) Panel(p chat.Panel) { w.mu.Lock(); w.panel = p; w.mu.Unlock() }
func (w *window) Put(i chat.Item)    { w.mu.Lock(); w.items = append(w.items, i); w.mu.Unlock() }

func (w *window) texts() []string {
	var all []string
	for _, item := range w.items {
		text := item.Text
		if item.Card != nil {
			text = "card " + item.Card.Title
		}
		if item.Warn {
			text = "warned: " + text
		}
		all = append(all, text)
	}
	return all
}

func (w *window) until(t *testing.T, what string, right func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		w.mu.Lock()
		ok := right()
		w.mu.Unlock()
		if ok {
			return
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	t.Fatalf("%s did not happen: panel %+v, conversation %q", what, w.panel, w.texts())
}

func (w *window) shows(t *testing.T, title string) string {
	t.Helper()
	id := ""
	w.until(t, "the page "+title, func() bool {
		if w.panel.Page == nil || w.panel.Page.Title != title {
			return false
		}
		id = w.panel.Page.ID
		return true
	})
	return id
}

func (w *window) says(t *testing.T, text string) {
	t.Helper()
	w.until(t, text, func() bool { return slices.Contains(w.texts(), text) && w.panel.Command == "" })
}

func stage(t *testing.T, first string) (*Stage, *window) {
	t.Helper()
	t.Parallel()
	w := &window{}
	s := &Stage{Name: "Program", Manner: screentest.Manner, To: w,
		Acting:   func(on bool) { w.mu.Lock(); w.acting = append(w.acting, on); w.mu.Unlock() },
		Provider: "program", Version: func() string { return "1.0" }, Ours: func(name string) bool { return name == "say" }, Outside: []string{"leave"},
		Listed: func() { w.mu.Lock(); w.menus++; w.mu.Unlock() },
		Open: func() (*screen.Term, func(), error) {
			term, err := screen.Start(screentest.Program(first))
			w.mu.Lock()
			w.opened, w.term = w.opened+1, term
			w.mu.Unlock()
			return term, func() {}, err
		}}
	t.Cleanup(s.Close)
	return s, w
}

func TestACommandLeavesOneLine(t *testing.T) {
	s, w := stage(t, "")
	s.Warm()
	w.until(t, "the menu", func() bool { return w.menus == 1 })
	s.Run("/say")
	w.says(t, "It is done")
	s.Run("/fail")
	w.says(t, "warned: It did not work")
	s.Run("/report")
	w.says(t, "card /report")
	// A choice the program says nothing about is told by Relay.
	s.Run("/pick")
	page := w.shows(t, "Choose a size")
	if err := s.Press(chat.Press{Kind: chat.PressPick, Page: page, Name: "Large"}); err != nil {
		t.Fatal(err)
	}
	w.says(t, "/pick: Large")
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.items) != 4 || w.opened != 1 {
		t.Errorf("started %d times and said %q", w.opened, w.texts())
	}
	if !w.acting[0] {
		t.Errorf("acting = %v", w.acting)
	}
}

func TestAClosedScreenMakesWayForTheNext(t *testing.T) {
	s, w := stage(t, "")
	s.Run("/pick")
	page := w.shows(t, "Choose a size")
	if err := s.Press(chat.Press{Kind: chat.PressClose}); err != nil {
		t.Fatal(err)
	}
	s.Run("/check")
	w.shows(t, "Switches")
	if err := s.Press(chat.Press{Kind: chat.PressPick, Page: page, Name: "Large"}); err != screen.ErrChanged {
		t.Errorf("a click on the closed screen: %v", err)
	}
	if err := s.Press(chat.Press{Kind: chat.PressKey, Page: w.shows(t, "Switches"), Name: "esc"}); err != nil {
		t.Fatal(err)
	}
	w.until(t, "the end", func() bool { return w.panel.Command == "" })
	if len(w.items) != 0 {
		t.Errorf("screens that were only looked at said %q", w.texts())
	}
}

func TestAQuestionBeforeTheFirstCommandIsAsked(t *testing.T) {
	s, w := stage(t, "trust")
	s.Run("/say")
	page := w.shows(t, "Do you trust this folder?")
	if err := s.Press(chat.Press{Kind: chat.PressPick, Page: page, Name: "Yes, go on"}); err != nil {
		t.Fatal(err)
	}
	w.says(t, "It is done")
}

func TestAProgramThatIsKilledIsToldAndStartedAgain(t *testing.T) {
	s, w := stage(t, "")
	s.Run("/pick")
	w.shows(t, "Choose a size")
	w.mu.Lock()
	pid := w.term.PID()
	w.mu.Unlock()
	kill, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := kill.Kill(); err != nil {
		t.Fatal(err)
	}
	w.until(t, "the warning", func() bool {
		return w.panel.Command == "" && len(w.items) == 1 && strings.HasPrefix(w.items[0].Text, "Program closed while /pick was open.")
	})
	s.Run("/say")
	w.says(t, "It is done")
	if w.opened != 2 {
		t.Errorf("started %d times", w.opened)
	}
}

func TestAnUnusedProgramIsLetGo(t *testing.T) {
	s, w := stage(t, "")
	s.Idle = 1500 * time.Millisecond
	s.Warm()
	w.until(t, "the menu", func() bool { return w.menus == 1 })
	select {
	case <-w.term.Done():
	case <-time.After(8 * time.Second):
		t.Error("it is still there")
	}
}

func names(all []chat.SlashCommand) string {
	var names []string
	for _, one := range all {
		names = append(names, one.Name+"|"+one.Description+"|"+one.Argument)
	}
	return strings.Join(names, "\n")
}

func TestTheMenuIsTheProgramsOwn(t *testing.T) {
	s, w := stage(t, "")
	s.Learn()
	w.until(t, "the menu", func() bool { return w.menus == 1 })
	got := names(s.Merged([]chat.SlashCommand{{Name: "say", Description: "Relay's words", Argument: "what"}, {Name: "effort", Description: "Set effort"}, {Name: "pick", Description: "Relay's words", Argument: "size"}}))
	want := "say|does say|what\nfail|does fail|\nreport|does report|\npick|does pick|\ncheck|does check|\nfind|does find|\nask|does ask|\npages|does pages|\nsend|does send|\neffort|Set effort|"
	if got != want {
		t.Errorf("menu =\n%s", got)
	}
	for name, has := range map[string]bool{"pick": true, "say": false, "leave": false, "brand-new": false} {
		if s.Has(name) != has {
			t.Errorf("runs %s in the program = %v", name, !has)
		}
	}
}

// A new version whose program cannot be used leaves the rest as it was, and
// says why. It is tried again the next time.
func TestAVersionThatCannotBeReadIsSaidSo(t *testing.T) {
	s, w := stage(t, "")
	s.Menu = chat.Menu{Version: "0.9", Commands: []chat.SlashCommand{{Name: "say", Description: "say it"}, {Name: "pick", Description: "pick one"}}}
	checked := 0
	s.Check = func() string { checked++; return "Something is gone" }
	open := s.Open
	s.Open = func() (*screen.Term, func(), error) { return nil, nil, errors.New("it is broken") }
	s.Learn()
	w.until(t, "the reason", func() bool { return w.menus == 1 })
	if got := names(s.Merged(nil)); got != "say|say it|\npick|Unavailable in Program 1.0: it is broken|" {
		t.Errorf("menu =\n%s", got)
	}
	s.Open = open
	s.Learn()
	w.until(t, "the menu", func() bool { return w.menus == 2 })
	if menu := s.Known(); menu.Problem != "" || menu.Version != "1.0" || len(menu.Commands) != len(screentest.Commands) {
		t.Errorf("menu = %+v", menu)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if checked != 1 || !slices.Equal(w.texts(), []string{"warned: Something is gone"}) {
		t.Errorf("a new version was looked at %d times and said %q", checked, w.texts())
	}
}

func TestACommandIsOfferedByAllItsNames(t *testing.T) {
	for label, want := range map[string]string{
		"/clear (new)": "clear new|", "/usage (quota, limits)": "usage quota limits|", "/theme": "theme|", "/rename [name]": "rename|[name]",
		"/note (what to say)": "note|(what to say)", "/a/b": "|", "plain": "|",
	} {
		names, argument := named(label)
		if got := strings.Join(names, " ") + "|" + argument; got != want {
			t.Errorf("%s = %q", label, got)
		}
	}
}
