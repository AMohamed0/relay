package backstage

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/screen"
)

// Known is what the program lists when "/" is typed, as it was last read.
func (s *Stage) Known() chat.Menu {
	s.known.Lock()
	defer s.known.Unlock()
	return s.Menu
}

// Learn reads the program's menu when this version's is not known, or could
// not be read the last time.
func (s *Stage) Learn() {
	if menu := s.Known(); menu.Version != s.version() || menu.Problem != "" || len(menu.Commands) == 0 {
		if s.Lesson == nil {
			s.Warm()
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.over || s.learning {
			return
		}
		s.learning = true
		s.running.Go(s.lesson)
	}
}

// lesson reads the menu from a program started for that alone.
func (s *Stage) lesson() {
	all, err := s.taught()
	s.mu.Lock()
	over := s.over
	s.learning = false
	s.mu.Unlock()
	if !over {
		s.learnt(all, err)
	}
}

func (s *Stage) taught() ([]screen.Choice, error) {
	term, err := s.Lesson()
	if err != nil {
		return nil, err
	}
	defer term.Close()
	desk := screen.NewDesk(term, s.LessonManner, deaf{})
	page, err := desk.Ready(startTime)
	if err != nil {
		return nil, err
	}
	if page != nil {
		return nil, errors.New("it asks something first: " + page.Title)
	}
	ctx, halt := context.WithTimeout(context.Background(), lessonTime)
	defer halt()
	go func() {
		// A session that closes does not wait for it.
		for tick := time.Tick(200 * time.Millisecond); ctx.Err() == nil; <-tick {
			s.mu.Lock()
			over := s.over
			s.mu.Unlock()
			if over {
				halt()
			}
		}
	}()
	// Right after it started it may still be adding to its list.
	for try := 1; ; try++ {
		all, err := desk.Menu(ctx)
		if err == nil || try == lessonTries || ctx.Err() != nil {
			return all, err
		}
		time.Sleep(time.Second)
	}
}

// lessonTime is how long reading a menu may take, in at most so many tries.
const (
	lessonTime  = time.Minute
	lessonTries = 4
)

// deaf takes nothing of what a program shows.
type deaf struct{}

func (deaf) Show(int, screen.Page)   {}
func (deaf) Said(int, []screen.Said) {}
func (deaf) Over(int)                {}

func (s *Stage) version() string {
	if s.Version == nil {
		return ""
	}
	return s.Version()
}

// Has reports whether a command runs in the program: it lists it, and it is
// not one that Relay carries out or has in a form of its own.
func (s *Stage) Has(name string) bool {
	return !s.Ours(name) && !slices.Contains(s.Outside, name) && s.Lists(name)
}

// Lists reports whether the program's menu has a command.
func (s *Stage) Lists(name string) bool {
	return slices.ContainsFunc(s.Known().Commands, func(one chat.SlashCommand) bool { return one.Name == name })
}

// Merged puts a driver's own commands in the order and the words of the
// program's menu, and adds the ones only the program has.
func (s *Stage) Merged(own []chat.SlashCommand) []chat.SlashCommand {
	menu := s.Known()
	if len(menu.Commands) == 0 {
		return own
	}
	own = slices.Clone(own)
	all := make([]chat.SlashCommand, 0, len(own)+len(menu.Commands))
	for _, listed := range menu.Commands {
		if slices.Contains(s.Outside, listed.Name) {
			continue
		}
		at := slices.IndexFunc(own, func(one chat.SlashCommand) bool { return one.Name == listed.Name })
		ours := s.Ours(listed.Name)
		if at >= 0 {
			one := own[at]
			if listed.Description != "" && !strings.HasSuffix(listed.Description, "…") {
				one.Description = listed.Description
			}
			if !ours {
				one.Argument, one.Current, one.Choices = listed.Argument, "", nil
			}
			listed, own = one, slices.Delete(own, at, at+1)
		}
		if menu.Problem != "" && !ours {
			listed.Description = "Unavailable in " + s.Name + " " + menu.Version + ": " + menu.Problem
		}
		all = append(all, listed)
	}
	return append(all, own...)
}

// read reads the program's menu, unless a command comes first. Its lines tell
// of how things are, such as whether a mode is on, so it is read again after
// each command. The lock is held.
func (s *Stage) read(r *start) {
	if r.leaving {
		return
	}
	ctx, halt := context.WithCancel(context.Background())
	r.halt = halt
	go func() {
		defer halt()
		all, err := r.desk.Menu(ctx)
		if ctx.Err() != nil {
			return
		}
		select {
		case <-r.term.Done():
			// It was ended, which says nothing of its menu.
		default:
			s.learnt(all, err)
		}
	}()
}

// unread says that the menu could not be read, as the program that it is
// read from did not start.
func (s *Stage) unread(err error) {
	if s.Lesson == nil {
		s.learnt(nil, err)
	}
}

// alias is another name a program lists for a command, as in "/clear (new)".
var alias = regexp.MustCompile(`^\(([\w-]+(?:, ?/?[\w-]+)*)\)\s*`)

// named reads a line of a program's menu: every name the command goes by, and
// what it takes.
func named(label string) (names []string, argument string) {
	name, slash := strings.CutPrefix(label, "/")
	name, argument, _ = strings.Cut(name, " ")
	if !slash || name == "" || strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || r == '/' }) {
		return nil, ""
	}
	names = []string{name}
	if m := alias.FindStringSubmatch(argument); m != nil {
		argument = argument[len(m[0]):]
		for other := range strings.SplitSeq(m[1], ",") {
			names = append(names, strings.TrimLeft(other, " /"))
		}
	}
	return names, argument
}

// learnt takes in the program's menu, or why this version's cannot be read.
func (s *Stage) learnt(all []screen.Choice, problem error) {
	menu := chat.Menu{Provider: s.Provider, Version: s.version(), Read: time.Now()}
	for _, one := range all {
		names, argument := named(one.Label)
		for _, name := range names {
			if s.Keep == nil || s.Keep(name) {
				menu.Commands = append(menu.Commands, chat.SlashCommand{Name: name, Description: one.Note, Argument: argument})
			}
		}
	}
	s.known.Lock()
	was := s.Menu
	same := was.Version == menu.Version && was.Problem == "" && len(was.Commands) > 0
	if len(menu.Commands) == 0 {
		if same {
			// It was read before, so this time it was only in the way.
			s.known.Unlock()
			return
		}
		menu.Commands, menu.Problem = was.Commands, "its commands could not be read"
		if problem != nil {
			menu.Problem = problem.Error()
		}
		same = was.Version == menu.Version && was.Problem == menu.Problem
	} else {
		same = same && slices.EqualFunc(was.Commands, menu.Commands, func(a, b chat.SlashCommand) bool {
			return a.Name == b.Name && a.Description == b.Description && a.Argument == b.Argument
		})
	}
	if !same {
		s.Menu = menu
	}
	s.known.Unlock()
	if same {
		return
	}
	chat.PublishMenu(s.To, menu)
	if s.Check != nil && was.Version != menu.Version {
		if problem := s.Check(); problem != "" {
			s.mu.Lock()
			s.put(chat.Item{Kind: chat.KindNotice, Text: problem, Warn: true})
			s.mu.Unlock()
		}
	}
	if s.Listed != nil {
		s.Listed()
	}
}
