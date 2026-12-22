package handoff

import (
	"fmt"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

// Describe writes out one checkpoint in full, as a receiving session and the
// relay command show it.
func Describe(c storage.Checkpoint) string {
	var b strings.Builder
	when := c.Created.UTC().Format("2006-01-02 15:04 UTC")
	if c.Assembled {
		fmt.Fprintf(&b, "Checkpoint %d, assembled by Relay for %s on %s\n", c.Number, c.Provider, when)
	} else {
		fmt.Fprintf(&b, "Checkpoint %d, saved by %s on %s\n", c.Number, c.Provider, when)
	}
	fmt.Fprintf(&b, "Objective: %s\n", c.Objective)
	// A repository always has a branch or a commit checked out.
	b.WriteString(gitLines(repo.State{Repository: c.Branch != "" || c.Baseline != "", Branch: c.Branch, Revision: c.Baseline, Files: c.Files}))
	fmt.Fprintf(&b, "Decisions: %s\n", orNone(c.Decisions))
	fmt.Fprintf(&b, "Tests: %s\n", orNone(c.Tests))
	fmt.Fprintf(&b, "Next action: %s", c.Next)
	return b.String()
}

func orNone(text string) string {
	if text == "" {
		return "none recorded"
	}
	return text
}

// gitLines writes a folder's Git state as lines of text.
func gitLines(state repo.State) string {
	if !state.Repository {
		return "Git: the folder is not a Git repository, so Relay has no record of its files.\n"
	}
	var b strings.Builder
	branch, baseline := state.Branch, state.Revision
	if branch == "" {
		branch = "none, the commit is checked out on its own"
	}
	if baseline == "" {
		baseline = "none, the repository has no commit yet"
	}
	fmt.Fprintf(&b, "Branch: %s\nBaseline: %s\n", branch, baseline)
	if len(state.Files) == 0 {
		b.WriteString("Changed files against the baseline: none\n")
		return b.String()
	}
	b.WriteString("Changed files against the baseline:\n")
	for _, file := range state.Files {
		fmt.Fprintf(&b, "- %s %s (+%d -%d)\n", file.Kind, file.Path, file.Added, file.Removed)
	}
	return b.String()
}

// transfer is everything a receiver's first message is written from.
type transfer struct {
	back bool
	// auto says Autopilot made the handoff, and no person approved it by itself.
	auto bool
	// sender is the session that hands the work over.
	sender storage.Session
	// task is the delegated task the work is, or nil.
	task      *storage.Task
	objective string
	// state is Git as it is now.
	state repo.State
	// seen is the latest checkpoint the receiver has seen, and unseen every
	// later one. latest is the work's newest checkpoint, or nil.
	seen   int
	unseen []storage.Checkpoint
	latest *storage.Checkpoint
	// reporter is the absolute path of the relay command.
	reporter string
}

// text writes the receiver's first message. It is all the receiver is told,
// and nothing in it depends on when it is written: the same work gives the
// same text, which is how an approval notices that the work has changed.
func (t transfer) text() string {
	relay := shellQuote(t.reporter)
	// The receiver is told who decided, and never that a person approved what Autopilot did.
	returned, handed := "The person approved this return", "The person approved this handoff"
	if t.auto {
		returned, handed = "Autopilot is on for this workspace, and Relay made this return under its rules", "Autopilot is on for this workspace, and Relay made this handoff under its rules"
	}
	var b strings.Builder
	if t.back {
		fmt.Fprintf(&b, "Relay is bringing back work you held before. The %s session %q carried it on meanwhile and no longer writes. "+
			"%s, and you hold the work again.", t.sender.Provider, t.sender.Title, returned)
		if t.seen > 0 {
			fmt.Fprintf(&b, " The last checkpoint you saw is %d.", t.seen)
		}
	} else {
		fmt.Fprintf(&b, "Relay is handing you work that is under way. The %s session %q held it until now and no longer writes. "+
			"%s, and you hold the work from here.", t.sender.Provider, t.sender.Title, handed)
	}
	fmt.Fprintf(&b, "\n\nObjective\n%s\n\nGit now\n%s", t.objective, gitLines(t.state))

	switch {
	case t.latest == nil:
		b.WriteString("\nNo checkpoint of this work was saved, so Git is all Relay knows of how far it got.\n")
	case len(t.unseen) == 0:
		fmt.Fprintf(&b, "\nYou have seen every checkpoint. The latest is %d, and its next action is: %s\n", t.latest.Number, t.latest.Next)
	default:
		b.WriteString("\nCheckpoints you have not seen")
		for _, c := range t.unseen {
			b.WriteString("\n" + Describe(c) + "\n")
		}
	}
	if t.latest != nil {
		if moved := t.moved(); moved != "" {
			fmt.Fprintf(&b, "\nThe folder has changed since checkpoint %d: %s. Git now, above, is the later reading.\n", t.latest.Number, moved)
		}
	}

	b.WriteString("\n")
	if len(t.unseen) > 0 {
		fmt.Fprintf(&b, "Before you change anything, acknowledge checkpoint %d by running this command in a shell in this session:\n"+
			"%s checkpoint ack %d\n", t.latest.Number, relay, t.latest.Number)
	}
	b.WriteString("At each milestone, save a checkpoint, so that the work can be handed on again:\n" +
		relay + " checkpoint save --decisions \"<what you decided>\" --tests \"<tests you ran and their outcome>\" --next \"<what comes next>\"\n" +
		"To read an earlier checkpoint in full, run " + relay + " checkpoint show <number>.")
	if t.task != nil {
		b.WriteString("\n\nThe task as it was first given follows, with how to report on it.\n\n" +
			task.Brief(t.reporter, task.Body(t.task.Text, t.task.Criteria), t.task.Worktree != ""))
	}
	return b.String()
}

// moved says how Git differs now from what the latest checkpoint recorded,
// or nothing when it does not.
func (t transfer) moved() string {
	var changes []string
	if t.latest.Branch != t.state.Branch {
		changes = append(changes, "another branch is checked out")
	}
	if t.latest.Baseline != t.state.Revision {
		changes = append(changes, fmt.Sprintf("the commit that is checked out moved from %s to %s", orNoCommit(t.latest.Baseline), orNoCommit(t.state.Revision)))
	}
	if !slices.Equal(t.latest.Files, t.state.Files) {
		changes = append(changes, "the changed files are not the ones it lists")
	}
	return strings.Join(changes, ", and ")
}

func orNoCommit(revision string) string {
	if revision == "" {
		return "no commit"
	}
	return revision
}

// shellQuote makes a path safe as one word of a POSIX shell command.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
