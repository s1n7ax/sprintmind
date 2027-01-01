package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// startedOverNote is the status note of a ticket that just started over.
const startedOverNote = "started over"

// MoveToBacklog puts a ticket or job back in the backlog at once; a run
// working on it is stopped. With its work kept, starting it continues where
// it was. With startOver, everything its runs and the user's answers made
// goes, its open PR is closed unmerged, and it begins again from its idea on
// a new branch (ADR 0027); this also works on a ticket already in the
// backlog. A PR that is merged, or that GitHub does not show, refuses a
// start over before anything is thrown away. The ticket is saved before its
// PR is closed, so the CI poller never sees the closed PR on it; what GitHub
// then refuses is left in the status note.
func (o *Orchestrator) MoveToBacklog(ctx context.Context, id int64, startOver bool) (domain.Ticket, error) {
	pr := 0
	if startOver {
		t, err := o.st.Ticket(ctx, id)
		if err != nil {
			return t, err
		}
		if err := o.checkPullUnmerged(ctx, t); err != nil {
			return t, err
		}
		pr = t.PR
	}
	o.tmu.Lock()
	mv, err := o.moveLocked(ctx, id, startOver, pr)
	o.tmu.Unlock()
	if err != nil {
		return mv.ticket, err
	}
	if mv.live != nil {
		if startOver {
			o.revokeTools(mv.live)
		}
		if err := o.Stop(ctx, id); err != nil && !errors.Is(err, ErrNotActive) {
			o.log.Warn("move to backlog: stop run", "ticket", id, "err", err)
		}
	}
	t := mv.ticket
	if startOver {
		o.dropFolders(ctx, t) // a run still stopping drops them at its end (watch)
		o.withdrawRounds(ctx, t, mv.rounds, "the ticket started over")
		t = o.undoOnGitHub(ctx, t, pr)
	}
	o.bus.Publish(Message{Type: "board", ProjectID: t.ProjectID})
	return t, nil
}

// checkPullUnmerged refuses a start over of a ticket whose PR is merged or
// cannot be read.
func (o *Orchestrator) checkPullUnmerged(ctx context.Context, t domain.Ticket) error {
	if t.PR == 0 {
		return nil
	}
	p, err := o.st.Project(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	pr, err := o.gh.Pull(ctx, p.Repo, t.PR)
	if err != nil {
		return invalid("could not read PR #%d on GitHub, so nothing was thrown away: %v", t.PR, err)
	}
	if pr.Merged {
		return invalid("PR #%d is already merged, so the ticket cannot start over; nothing was thrown away", t.PR)
	}
	return nil
}

// backlogMove is what moveLocked did.
type backlogMove struct {
	ticket domain.Ticket
	live   *activeRun     // the run to stop, if one is working
	rounds []domain.Round // the rounds a start over deleted
}

// moveLocked is MoveToBacklog's database part; readPR is the PR a start over
// has checked. The caller holds tmu.
func (o *Orchestrator) moveLocked(ctx context.Context, id int64, startOver bool, readPR int) (mv backlogMove, err error) {
	t, err := o.st.Ticket(ctx, id)
	mv.ticket = t
	if err != nil {
		return mv, err
	}
	switch {
	case isConversation(t):
		return mv, invalid("only a ticket or a job can be moved to the backlog")
	case t.Status == domain.StatusDone:
		return mv, invalid("ticket is done; only a ticket that is not done can be moved to the backlog")
	case t.Status == domain.StatusBacklog && !startOver:
		return mv, invalid("the ticket is already in the backlog")
	}
	if startOver {
		if t.Kind == domain.KindJob {
			return mv, invalid("a job cannot start over: it has only its prompt")
		}
		started, err := o.st.EverStarted(ctx, t)
		if err != nil {
			return mv, err
		}
		if !started {
			return mv, invalid("no run has started on this ticket, so there is nothing to start over")
		}
		if t.PR != readPR {
			return mv, invalid("the ticket's pull request changed meanwhile, so nothing was thrown away; try again")
		}
		if mv.rounds, err = o.st.Rounds(ctx, id); err != nil {
			return mv, err
		}
	}
	note := "moved to backlog"
	if t.Status == domain.StatusFailed {
		freshTries(&t)
		if t.StatusNote != "" {
			note += " after it failed: " + t.StatusNote
		}
	}
	if t.Status != domain.StatusBacklog {
		t.StartAt = nil // a start time set in the backlog is the user's, and stays
	}
	t.WaitUntil = nil
	t.Status, t.StatusNote = domain.StatusBacklog, note
	if startOver {
		t.StatusNote = startedOverNote
		err = o.clearWork(ctx, &t)
	} else {
		err = o.save(ctx, &t)
	}
	if err != nil {
		return mv, err
	}
	mv.ticket = t
	if ar := o.activeFor(id); ar != nil {
		ar.mu.Lock()
		ar.parked = true
		ar.startOver = ar.startOver || startOver
		if !ar.settled {
			mv.live = ar
		}
		ar.mu.Unlock()
	}
	return mv, nil
}

// clearWork takes everything a ticket's runs and the user's answers made
// from it, puts it back at its first stage and saves it; its status and note
// are the caller's. Earlier runs stay in the log. Doing it again drops what a
// run that was still stopping added. The caller holds tmu.
func (o *Orchestrator) clearWork(ctx context.Context, t *domain.Ticket) error {
	t.Stage = domain.StageExplore
	if t.FromCIWatch() {
		t.Stage = domain.StageDesign // it has no requirement round to ask
	}
	t.Branch, t.PR, t.VerifiedSHA = "", 0, ""
	t.Requirement, t.Decisions = "", ""
	t.FixRounds, t.FixTrigger, t.FixHeadSHA = 0, "", ""
	t.LoopStage, t.LoopHead, t.LoopRuns = "", "", 0
	t.PlannedWait, t.InPlannedWait, t.NoProgressRuns = nil, false, 0
	if err := o.st.StartOver(ctx, t); err != nil {
		return err
	}
	o.publishTicket(t)
	return nil
}

// clearStartedOver is clearWork for a ticket whose run ended after the start
// over that stopped it. It returns the PR the run still opened, 0 for none.
// The caller holds tmu.
func (o *Orchestrator) clearStartedOver(ctx context.Context, t *domain.Ticket) (pr int) {
	pr = t.PR
	if err := o.clearWork(ctx, t); err != nil {
		o.log.Error("start over: clear what the stopped run added", "ticket", t.ID, "err", err)
	}
	return pr
}

// dropFolders deletes the clone and agent home of a ticket that started
// over, and stops its preview, unless a run still uses them.
func (o *Orchestrator) dropFolders(ctx context.Context, t domain.Ticket) {
	if o.previewing(t.ID) {
		o.StopPreview()
	}
	o.freeWorkspace(ctx, t)
}

// undoOnGitHub closes the PR of a ticket that started over (pr, 0 for none)
// without merging it and sets its issue's text back to the idea. What fails
// is added to the ticket's status note.
func (o *Orchestrator) undoOnGitHub(ctx context.Context, t domain.Ticket, pr int) domain.Ticket {
	var problems []string
	if pr != 0 {
		if err := o.closeOldPull(ctx, t, pr); err != nil {
			o.log.Warn("start over: close PR", "ticket", t.ID, "pr", pr, "err", err)
			problems = append(problems, err.Error())
		}
	}
	if cur, err := o.st.Ticket(ctx, t.ID); err == nil {
		t = cur // the user may have edited the idea since
	}
	if err := o.syncIssue(ctx, t); err != nil {
		problems = append(problems, issueSyncNote+err.Error())
	}
	if len(problems) == 0 {
		return t
	}
	cur, err := o.update(ctx, t.ID, func(c *domain.Ticket) error {
		if c.Status != domain.StatusBacklog || !strings.HasPrefix(c.StatusNote, startedOverNote) {
			return errUnchanged // the user moved it on
		}
		for _, p := range problems {
			if !strings.Contains(c.StatusNote, p) { // also tried at the run's end
				c.StatusNote += "; " + p
			}
		}
		return nil
	})
	if err != nil {
		if !errors.Is(err, errUnchanged) {
			o.log.Error("start over: save note", "ticket", t.ID, "err", err)
		}
		return t
	}
	return cur
}

func (o *Orchestrator) closeOldPull(ctx context.Context, t domain.Ticket, n int) error {
	p, err := o.st.Project(ctx, t.ProjectID)
	var pr PullState
	if err == nil {
		pr, _, err = o.closePull(ctx, p.Repo, n)
	}
	switch {
	case err != nil:
		return fmt.Errorf("PR #%d is still open on GitHub: %w", n, err)
	case pr.Merged:
		return fmt.Errorf("PR #%d was merged meanwhile", n)
	}
	return nil
}

// closePull closes an open PR without merging it; closed is false when it
// was not open. pr is the PR as it was before.
func (o *Orchestrator) closePull(ctx context.Context, repo string, n int) (pr PullState, closed bool, err error) {
	if pr, err = o.gh.Pull(ctx, repo, n); err != nil || pr.State != "open" || pr.Merged {
		return pr, false, err
	}
	err = o.gh.SetPullState(ctx, repo, n, "closed")
	return pr, err == nil, err
}

// movedOn reports whether the user moved a ticket (c, its current row) since
// the scheduler read it as ready to start a run (t).
func movedOn(c, t domain.Ticket) bool {
	return c.Status != domain.StatusReady || c.Stage != t.Stage || c.FreshAfterRun != t.FreshAfterRun
}

// freshTries gives a failed ticket the tries back that it ran out of.
func freshTries(t *domain.Ticket) {
	if t.Stage == domain.StageFix || t.Stage == domain.StageCI {
		t.FixRounds = 0
	}
	t.LoopRuns, t.NoProgressRuns = 0, 0
}
