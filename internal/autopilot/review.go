package autopilot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
)

// review has each feature that reported a result checked by a model that did
// not write it, and acts on what each of those reviews reported.
//
// A review answers with one of two commands: complete when it found nothing
// to fix, findings when it did. Relay acts on which command it was and never
// on what the text says. Findings go back to the implementer, whose next
// result is reviewed again. A feature that fails review twice moves up to
// the Hard list, once. Quick work is not reviewed, and neither is a review.
//
// The session that delegated the feature gets one report for it. The
// implementer's result is in the inbox as soon as it is given. When its
// review finds something to fix, that result is withdrawn, and the result
// that follows takes its place. A review's own report is filed as read once
// Relay has acted on it, because the log says what came of it.
func (e *Engine) review(ctx context.Context) error {
	return errors.Join(e.startReviews(ctx), e.readReviews(ctx))
}

// startReviews starts a review of every feature result that has none.
func (e *Engine) startReviews(ctx context.Context) error {
	waiting, err := e.Store.Unreviewed(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, routed := range waiting {
		feature, err := e.Store.Task(ctx, routed.Task)
		if err != nil {
			return err
		}
		if on, err := e.on(ctx, feature.Workspace); err != nil {
			return err
		} else if !on {
			continue
		}
		if mine, err := e.Store.ClaimReview(ctx, feature.ID); err != nil {
			return err
		} else if !mine {
			continue
		}
		if err := e.startReview(ctx, feature); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func (e *Engine) startReview(ctx context.Context, feature storage.Task) error {
	name := firstLine(feature.Text)
	implementer, err := e.implementer(ctx, feature)
	if err != nil {
		return err
	}
	var text strings.Builder
	text.WriteString("Review the change made for the task below, and change no file yourself.\n\n")
	if feature.Worktree != "" {
		tree, err := e.Store.Worktree(ctx, feature.Worktree)
		if err != nil {
			return err
		}
		fmt.Fprintf(&text, "The change is in the folder %s, a Git worktree on branch %s. Read it there: some of it may not be committed.\n\n", tree.Path, tree.Branch)
	}
	text.WriteString("The task was:\n" + feature.Text)
	if feature.Criteria != "" {
		text.WriteString("\n\nAcceptance criteria (check every item and report findings if any criterion is unmet):\n" + feature.Criteria)
	}
	made, _, err := e.Router.delegate(ctx, order{
		parent: feature.Parent, role: Review, text: text.String(), title: "Review: " + name,
		author: modelOf(implementer).Name, reviews: feature.ID,
	})
	var blocked *ErrBlocked
	switch {
	case errors.As(err, &blocked):
		// Nobody can review it now. A later pass tries again, and the log says so once.
		return errors.Join(e.Store.SetReview(ctx, feature.ID, ""),
			e.stop(ctx, feature.Workspace, fmt.Sprintf("Every model that could review %q is out of allowance. Relay left its result in the Inbox, not reviewed", name)))
	case err != nil && made.ID == "":
		// Starting a review is tried once. The result stands as it was given.
		_, settled := e.Store.SettleWork(ctx, feature.ID)
		return errors.Join(fmt.Errorf("autopilot: starting the review of %q: %w", name, err), settled,
			e.stop(ctx, feature.Workspace, fmt.Sprintf("The review of %q could not be started. Relay left its result in the Inbox, not reviewed", name)))
	}
	return errors.Join(err, e.Store.SetReview(ctx, feature.ID, made.ID))
}

// implementer returns the session a task is with now.
func (e *Engine) implementer(ctx context.Context, task storage.Task) (storage.Session, error) {
	attempt, err := e.Store.Attempt(ctx, task.Attempt)
	if err != nil {
		return storage.Session{}, err
	}
	return e.Store.Session(ctx, attempt.Session)
}

// readReviews acts on each review that has reported.
func (e *Engine) readReviews(ctx context.Context) error {
	reported, err := e.Store.ReportedReviews(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, routed := range reported {
		review, err := e.Store.Task(ctx, routed.Task)
		if err != nil {
			return err
		}
		if on, err := e.on(ctx, review.Workspace); err != nil {
			return err
		} else if !on {
			continue
		}
		if err := e.readReview(ctx, routed, review); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func (e *Engine) readReview(ctx context.Context, routed storage.RoutedWork, review storage.Task) error {
	feature, err := e.Store.Task(ctx, routed.Reviews)
	if err != nil {
		return err
	}
	name := firstLine(feature.Text)
	if review.State == storage.TaskAwaitingInput {
		// Its question is the person's to answer. What it reports after that is acted on.
		return e.stop(ctx, review.Workspace, fmt.Sprintf("The review of %q asked a question. It waits for an answer in the Inbox", name))
	}
	if mine, err := e.Store.SettleWork(ctx, review.ID); err != nil || !mine {
		return err
	}
	if review.State == storage.TaskFailed {
		// A review that cannot be done is not tried again. The result stands as it was given.
		_, err := e.Store.SettleWork(ctx, feature.ID)
		return errors.Join(err, e.log(ctx, review.Workspace, "stop",
			fmt.Sprintf("The review of %q could not be done. Relay stopped and left it in the Inbox, with the result it was of", name)))
	}
	verdict, err := e.Store.Verdict(ctx, review.ID)
	if err != nil {
		return err
	}
	work, err := e.Store.Routed(ctx, feature.ID)
	if err != nil {
		return err
	}
	implementer, err := e.implementer(ctx, feature)
	if err != nil {
		return err
	}
	author := modelOf(implementer).Name
	if verdict.Kind != storage.Findings {
		// After a functional review passes, run an automatic cross-model
		// security audit if the workspace has AutoSecurity enabled and the
		// worktree diff touches security-sensitive paths or patterns.
		if routed.Role == string(Review) && work.SecurityReview == "" {
			if started, err := e.maybeStartWorktreeSecurity(ctx, feature, author); err != nil {
				return err
			} else if started {
				return errors.Join(e.Store.ReadReports(ctx, review.ID, e.now()),
					e.log(ctx, review.Workspace, "review", fmt.Sprintf("%s checked %s's change. No findings; starting security audit", routed.Model, author)))
			}
		}
		_, err := e.Store.SettleWork(ctx, feature.ID)
		kindLabel := "checked"
		if routed.Role == string(Security) {
			kindLabel = "security-checked"
		}
		return errors.Join(err, e.Store.ReadReports(ctx, review.ID, e.now()),
			e.log(ctx, review.Workspace, routed.Role, fmt.Sprintf("%s %s %s's change. No findings", routed.Model, kindLabel, author)))
	}

	after, moved, err := After(Work{Role: Role(work.Role), FailedReviews: work.Rounds, MovedUp: work.MovedUp}, FailedReview)
	switch {
	case errors.Is(err, ErrStillFails):
		// Nothing is above the Hard list. The findings stay unread for the person.
		_, err := e.Store.SettleWork(ctx, feature.ID)
		return errors.Join(err, e.log(ctx, review.Workspace, "stop",
			fmt.Sprintf("%q still fails after moving up to the Hard list. Relay stopped and left it in the Inbox", name)))
	case err != nil:
		return err
	case moved:
		return e.moveUpAfterReview(ctx, review, feature, after, author, verdict.Text)
	}
	return e.sendBack(ctx, routed.Model, review, feature, implementer, verdict.Text, after.FailedReviews)
}

// sendBack gives a review's findings to the feature's implementer and opens
// the feature again, so that what it reports next is its result. A session
// whose program runs is told in that session, once it is at rest. One whose
// program has gone gets a new attempt in the same folder.
func (e *Engine) sendBack(ctx context.Context, reviewer string, review, feature storage.Task, implementer storage.Session, findings string, round int) error {
	name, author := firstLine(feature.Text), modelOf(implementer).Name
	if opened, err := e.Store.SendBack(ctx, feature.ID); err != nil || !opened {
		return err
	}
	running, err := e.running(ctx)
	if err != nil {
		return err
	}
	if program, live := running[implementer.ID]; live {
		// It waits with the session as a first message does, and is typed
		// only while the program reports itself at rest.
		told := "A review of your work on this task found something that must be fixed. Fix it, then report again with the same command as before.\n\nThe review found:\n" + findings
		if err := e.Store.RestorePrompt(ctx, implementer.ID, told); err != nil {
			return err
		}
		if atRest(program) {
			if err := session.Deliver(ctx, e.Store, e.Socket, implementer.ID, program.Address, program.Status.State); err != nil {
				return err
			}
		}
	} else {
		note := "\n\nAn earlier attempt at this task left its work in this folder. A review of it found something that must be fixed. Fix it, then report.\n\nThe review found:\n" + findings
		if _, err := e.Router.Tasks.RetryWith(ctx, feature.ID, note); err != nil {
			// The findings stay unread in the Inbox for the person.
			return errors.Join(fmt.Errorf("autopilot: sending the findings on %q back: %w", name, err), e.log(ctx, review.Workspace, "stop",
				fmt.Sprintf("Relay could not send the review's findings on %q back to %s. They are in the Inbox", name, author)))
		}
	}
	return errors.Join(e.Store.ReadReports(ctx, review.ID, e.now()), e.log(ctx, review.Workspace, "review",
		fmt.Sprintf("%s found problems in %s's change. It went back to %s, round %d of %d", reviewer, author, author, round, reviewRounds)))
}

// moveUpAfterReview gives a feature that failed review twice to the Hard
// list, as a new delegation from the same session. The result that failed is
// withdrawn: the new delegation's result is the feature's.
func (e *Engine) moveUpAfterReview(ctx context.Context, review, feature storage.Task, after Work, author, findings string) error {
	name := firstLine(feature.Text)
	if mine, err := e.Store.SettleWork(ctx, feature.ID); err != nil || !mine {
		return err
	}
	text := feature.Text + "\n\nAn earlier attempt at this failed review twice."
	if feature.Worktree != "" {
		if tree, err := e.Store.Worktree(ctx, feature.Worktree); err == nil {
			text += fmt.Sprintf(" Its work is in the folder %s, on branch %s, to read and not to change.", tree.Path, tree.Branch)
		}
	}
	text += "\n\nThe last review found:\n" + findings
	_, model, err := e.Router.delegate(ctx, order{parent: feature.Parent, role: after.Role, text: text, movedUp: after.MovedUp})
	if err != nil {
		// The findings stay unread in the Inbox for the person.
		return fmt.Errorf("autopilot: moving %q to the %s list: %w", name, after.Role, err)
	}
	return errors.Join(e.Store.Withdraw(ctx, feature.ID), e.Store.ReadReports(ctx, review.ID, e.now()), e.log(ctx, review.Workspace, "moved",
		fmt.Sprintf("%s's change to %q failed review twice. It moved to the %s list and went to %s", author, name, after.Role, model.Name)))
}
