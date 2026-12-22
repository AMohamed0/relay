package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/autopilot"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/usage"
)

// CompareRequest is what the window sends to give one task to two models.
// The first side is the session the form describes. Both work in folders of
// their own, made from the same commit of main.
type CompareRequest struct {
	StartRequest
	Other CompareSide `json:"other"`
}

// CompareSide is the second model a task is given to.
type CompareSide struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	Mode     string `json:"mode"`
}

// Comparison is a comparison as the window shows it.
type Comparison struct {
	ID        string `json:"id"`
	Workspace string `json:"workspace"`
	// First and Second are the two sessions, A and B to the reviewer.
	First  string `json:"first"`
	Second string `json:"second"`
	// Reviewer is the session reviewing both, once started. Note says why
	// none could be, when none could.
	Reviewer string `json:"reviewer"`
	Note     string `json:"note"`
	// Pick is the session the reviewer picked, and Verdict its reasons, once
	// it has answered. The person decides: Relay acts on neither.
	Pick    string `json:"pick"`
	Verdict string `json:"verdict"`
	// Kept is the session the person kept, once they have.
	Kept      string `json:"kept"`
	CreatedMs int64  `json:"createdMs"`
}

// Compared is a comparison just started, with its two sessions.
type Compared struct {
	Comparison Comparison `json:"comparison"`
	First      Session    `json:"first"`
	Second     Session    `json:"second"`
}

// reviewLimit bounds how much of each side's change a review is given, so
// that a large change still leaves the reviewer room to think. The folder
// holds the rest.
const reviewLimit = 60_000

// Compare gives one task to two models at once, each in a folder of its own
// made from the same commit of main, so that the person can keep the better
// change. Once both have finished, a third model reviews them.
func (s *Sessions) Compare(ctx context.Context, r CompareRequest) (Compared, error) {
	prompt := strings.TrimSpace(r.Prompt)
	if prompt == "" {
		return Compared{}, errors.New("Say what both models should work on.")
	}
	if r.Other.Provider == r.Provider && r.Other.Model == r.Model {
		return Compared{}, errors.New("Pick two different models to compare.")
	}
	if !s.Backend.Launcher.Installed(r.Other.Provider) {
		return Compared{}, errors.New("The second model's tool isn't installed on this Mac.")
	}
	w, err := s.Backend.Store.Workspace(ctx, r.Workspace)
	if err != nil {
		return Compared{}, err
	}
	if !w.Trusted {
		return Compared{}, errors.New("Say that you trust this folder before a session starts in it.")
	}
	reader, err := (&Repositories{Backend: s.Backend}).reader()
	if err != nil {
		return Compared{}, errors.New("Git isn’t installed, so two models can’t each have a folder of their own.")
	}
	head, err := reader.Head(ctx, w.Path)
	if err != nil {
		return Compared{}, errors.New("This workspace has no Git commit yet, so two models can’t each have a folder of their own. Commit once first.")
	}
	// Both folders start from one commit, so neither change has work the other lacks.
	from := &startPoint{commit: head}
	if main, stale := task.MainCommit(ctx, reader.Git, w.Path); main != "" {
		from = &startPoint{commit: main, stale: stale}
	}
	title := strings.TrimSpace(r.Title)
	if title == "" {
		title, _, _ = strings.Cut(prompt, "\n")
	}
	first := r.StartRequest
	first.OwnFolder, first.Conversation, first.Prompt = true, "", prompt
	first.Title = title + " · " + s.Backend.modelLabel(ctx, r.Provider, r.Model)
	one, err := s.start(ctx, first, from)
	if err != nil {
		return Compared{}, err
	}
	second := StartRequest{
		Workspace: r.Workspace, Provider: r.Other.Provider, Model: r.Other.Model, Effort: r.Other.Effort, Mode: r.Other.Mode,
		Prompt: prompt, OwnFolder: true, Title: title + " · " + s.Backend.modelLabel(ctx, r.Other.Provider, r.Other.Model),
	}
	two, err := s.start(ctx, second, from)
	if err != nil {
		// A comparison of one is no comparison: the first stops too.
		_, ended := s.End(context.WithoutCancel(ctx), one.ID)
		return Compared{}, errors.Join(err, ended)
	}
	id, err := comparisonID()
	if err != nil {
		return Compared{}, err
	}
	c := storage.Comparison{ID: id, Workspace: w.ID, First: one.ID, Second: two.ID, Task: prompt, Created: time.Now()}
	if err := s.Backend.Store.CreateComparison(ctx, c); err != nil {
		return Compared{}, err
	}
	s.Backend.tellComparisons(ctx)
	return Compared{Comparison: s.Backend.comparison(ctx, c), First: one, Second: two}, nil
}

// Comparisons lists the comparisons the person has not settled.
func (s *Sessions) Comparisons(ctx context.Context) ([]Comparison, error) {
	return s.Backend.comparisons(ctx)
}

// Keep settles a comparison on the session the person picked. That session
// carries on as any other. The other ends, and its folder goes with its
// change in it, as the person asked; Git keeps its branch when it has
// commits that are nowhere else. The reviewer has done its work and ends too.
func (s *Sessions) Keep(ctx context.Context, comparison, kept string) error {
	c, err := s.Backend.Store.Comparison(ctx, comparison)
	if err != nil {
		return err
	}
	if !c.Settled.IsZero() {
		return errors.New("This comparison is settled already.")
	}
	other := c.First
	switch kept {
	case c.First:
		other = c.Second
	case c.Second:
	default:
		return errors.New("Keep one of the two sessions compared.")
	}
	settled, err := s.Backend.Store.SettleComparison(ctx, c.ID, kept, time.Now())
	if err != nil {
		return err
	}
	if !settled {
		return errors.New("This comparison is settled already.")
	}
	var problems []error
	for _, id := range []string{other, c.Reviewer} {
		if id == "" {
			continue
		}
		if _, err := s.End(ctx, id); err != nil && !errors.Is(err, storage.ErrNotFound) {
			problems = append(problems, err)
		}
	}
	if len(problems) == 0 {
		problems = append(problems, s.Backend.dropFolder(ctx, other))
	}
	s.Backend.tellComparisons(ctx)
	return errors.Join(problems...)
}

// dropFolder removes an ended session's own folder, changes and all, once
// its program has gone.
func (b *Backend) dropFolder(ctx context.Context, id string) error {
	tree, err := b.Store.SessionWorktree(ctx, id)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && !tree.Removed.IsZero()) {
		return nil
	}
	if err != nil {
		return err
	}
	// A program that was told to stop takes a moment to go.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, live, err := session.Program(ctx, b.Socket, id)
		if err != nil {
			return err
		}
		if !live {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("The other session is still stopping, so its folder is still there. Remove it from the inspector once it has.")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return b.removeFolderOf(ctx, tree, true)
}

// compared follows a change to one of a comparison's sessions: the review
// starts once both have finished, and the window hears what changed.
func (b *Backend) compared(ctx context.Context, id string) {
	open, err := b.Store.OpenComparisons(ctx)
	if err != nil {
		return
	}
	involved := false
	for _, c := range open {
		if id != c.First && id != c.Second && id != c.Reviewer {
			continue
		}
		involved = true
		if c.Claimed.IsZero() && b.bothFinished(ctx, c) {
			b.startComparisonReview(ctx, c)
		}
	}
	if involved {
		b.tellComparisons(ctx)
	}
}

// bothFinished reports whether both sessions of a comparison have ended a
// turn and are at rest, or have stopped after ending one.
func (b *Backend) bothFinished(ctx context.Context, c storage.Comparison) bool {
	client, err := terminal.Dial(ctx, b.Socket)
	if err != nil {
		return false
	}
	defer client.Close()
	for _, id := range []string{c.First, c.Second} {
		results, err := b.Store.TurnResults(ctx, id)
		if err != nil || len(results) == 0 {
			return false
		}
		terminals, err := client.List(ctx, map[string]string{terminal.LabelSession: id})
		if err != nil {
			return false
		}
		if t := newest(terminals); t != nil && t.Live() && (t.Status == nil || !atRest(t.Status.State)) {
			return false
		}
	}
	return true
}

// startComparisonReview has a model that wrote neither change review both,
// reading only. It is started once for a comparison.
func (b *Backend) startComparisonReview(ctx context.Context, c storage.Comparison) {
	if mine, err := b.Store.ClaimComparisonReview(ctx, c.ID, time.Now()); err != nil || !mine {
		return
	}
	note := ""
	reviewer, err := b.reviewComparison(ctx, c)
	var blocked *autopilot.ErrBlocked
	switch {
	case errors.As(err, &blocked):
		note = "Every other model that reviews is out of allowance, so no review was started. Pick the one to keep yourself."
	case errors.Is(err, autopilot.ErrUnlisted), errors.Is(err, errNoOtherReviewer):
		note = "No other model that reviews is installed, so no review was started. Pick the one to keep yourself."
	case err != nil:
		note = "The review couldn’t be started: " + plain(err)
	}
	_ = b.Store.SetComparisonReview(ctx, c.ID, reviewer, note)
}

// errNoOtherReviewer means every model that reviews is one of the two
// compared, or is not installed.
var errNoOtherReviewer = errors.New("no model that reviews wrote neither change")

// reviewComparison starts the review of a comparison and returns its session.
func (b *Backend) reviewComparison(ctx context.Context, c storage.Comparison) (string, error) {
	first, err := b.Store.Session(ctx, c.First)
	if err != nil {
		return "", err
	}
	second, err := b.Store.Session(ctx, c.Second)
	if err != nil {
		return "", err
	}
	readings, err := b.Store.Usage(ctx)
	if err != nil {
		return "", err
	}
	writers := []autopilot.Model{autopilot.ModelOf(first), autopilot.ModelOf(second)}
	wrote := func(m autopilot.Model) bool {
		for _, writer := range writers {
			// A model the lists do not name could be any of its provider's.
			if m.Name == writer.Name || (writer.Name == writer.Provider && m.Provider == writer.Provider) {
				return true
			}
		}
		return false
	}
	others := false
	for _, m := range autopilot.Route(autopilot.Review) {
		others = others || (!wrote(m) && b.Launcher.Installed(m.Provider))
	}
	if !others {
		return "", errNoOtherReviewer
	}
	model, err := autopilot.PickApart(autopilot.Review, usage.Standings(readings, time.Now()), wrote, b.Launcher.Installed)
	if err != nil {
		return "", err
	}
	if list, found, err := b.Store.Models(ctx, model.Provider); err == nil && found {
		model = autopilot.WithVersion(model, list.Models)
	}
	brief, err := b.reviewBrief(ctx, c)
	if err != nil {
		return "", err
	}
	title := strings.TrimSpace(strings.TrimSuffix(first.Title, " · "+b.modelLabel(ctx, first.Provider, first.Model)))
	n, err := b.Launcher.Start(ctx, session.Request{
		Workspace: c.Workspace, Provider: model.Provider, Model: model.ID, Mode: task.ReadMode(model.Provider),
		Title: "Review: " + title, Prompt: brief,
	})
	if err != nil {
		return "", err
	}
	return n.ID, nil
}

// reviewBrief is what the reviewer is asked: the task, and each change in
// full as far as reviewLimit, under the letters A and B only, so that
// knowing which model wrote it sways nothing.
func (b *Backend) reviewBrief(ctx context.Context, c storage.Comparison) (string, error) {
	reader, err := (&Repositories{Backend: b}).reader()
	if err != nil {
		return "", err
	}
	var text strings.Builder
	text.WriteString("Two models were given the same task, each in a Git worktree of its own made from the same commit. Compare their changes, and change no file yourself.\n\n")
	text.WriteString("The task was:\n" + c.Task + "\n")
	for i, id := range []string{c.First, c.Second} {
		letter := string(rune('A' + i))
		tree, err := b.Store.SessionWorktree(ctx, id)
		if err != nil {
			return "", err
		}
		patch, cut, err := reader.Change(ctx, tree.Path, tree.Base, reviewLimit)
		if err != nil {
			return "", fmt.Errorf("reading change %s: %w", letter, err)
		}
		fmt.Fprintf(&text, "\nChange %s is in the folder %s.\n", letter, tree.Path)
		switch {
		case strings.TrimSpace(patch) == "":
			text.WriteString("It changes nothing.\n")
		case cut:
			text.WriteString("Its patch is cut short here; read the rest in its folder.\n```diff\n" + patch + "```\n")
		default:
			text.WriteString("```diff\n" + patch + "```\n")
		}
	}
	text.WriteString("\nWeigh whether each does what the task asks, correctly and without changes it did not ask for, and how simple and safe it is. Say briefly why one is better. End your reply with one line that is exactly `Pick: A` or `Pick: B`.")
	return text.String(), nil
}

// picked finds the reviewer's pick on the last line that names one.
var picked = regexp.MustCompile(`(?im)^[-\s*_>#` + "`" + `]*pick\s*:\s*[*_` + "`" + `]*\s*([AB])\b[*_` + "`" + `]*\s*$`)

// verdict reads a reviewer's last answer: the letter it picked, if any, and
// what it said without the line that picks.
func verdict(answer string) (letter, reasons string) {
	found := picked.FindAllStringSubmatchIndex(answer, -1)
	if len(found) == 0 {
		return "", strings.TrimSpace(answer)
	}
	last := found[len(found)-1]
	letter = strings.ToUpper(answer[last[2]:last[3]])
	return letter, strings.TrimSpace(answer[:last[0]] + answer[last[1]:])
}

// comparisons lists the open comparisons as the window shows them.
func (b *Backend) comparisons(ctx context.Context) ([]Comparison, error) {
	open, err := b.Store.OpenComparisons(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Comparison, 0, len(open))
	for _, c := range open {
		out = append(out, b.comparison(ctx, c))
	}
	return out, nil
}

// comparison is one comparison as the window shows it, with what its
// reviewer last answered.
func (b *Backend) comparison(ctx context.Context, c storage.Comparison) Comparison {
	out := Comparison{
		ID: c.ID, Workspace: c.Workspace, First: c.First, Second: c.Second, Reviewer: c.Reviewer, Note: c.ReviewNote,
		Kept: c.Kept, CreatedMs: c.Created.UnixMilli(),
	}
	if c.Reviewer == "" {
		return out
	}
	answers, err := b.Store.TurnResults(ctx, c.Reviewer)
	if err != nil || len(answers) == 0 {
		return out
	}
	letter, reasons := verdict(answers[len(answers)-1])
	out.Verdict = reasons
	switch letter {
	case "A":
		out.Pick = c.First
	case "B":
		out.Pick = c.Second
	}
	return out
}

// tellComparisons sends the window every open comparison.
func (b *Backend) tellComparisons(ctx context.Context) {
	if b.Emit == nil {
		return
	}
	if all, err := b.comparisons(ctx); err == nil {
		b.Emit(ComparisonsChanged, all)
	}
}

// modelLabel is the tool's own name for a model, such as "Fable 5.2", or the
// provider's name when the session starts its default.
func (b *Backend) modelLabel(ctx context.Context, provider, model string) string {
	if list, found, err := b.Store.Models(ctx, provider); err == nil && found {
		wanted := model
		if wanted == "" {
			// The tool's default, which it named when it listed its models.
			wanted = list.Default
		}
		if provider == antigravity.Provider {
			wanted, _ = antigravity.Split(wanted)
			list.Models = antigravity.Offered(list.Models)
		}
		if m, ok := models.Find(list.Models, wanted); ok && m.Label != "" {
			return m.Label
		}
	}
	if model != "" {
		return model
	}
	for _, one := range catalogue {
		if one.ID == provider {
			return one.Name
		}
	}
	return provider
}

func comparisonID() (string, error) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(random[:]), nil
}
