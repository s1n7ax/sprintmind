package orchestrator

import (
	"context"
	"errors"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// pollCI checks the PR of every ticket waiting for CI or for review, and of
// every ticket waiting in fix (Ready, or on a round) for a push that is not
// the agent's. Waiting costs no tokens: no agent runs until there is
// something to do.
func (o *Orchestrator) pollCI(ctx context.Context) error {
	ts, err := o.st.TicketsByStatus(ctx, domain.StatusWaiting, domain.StatusInReview, domain.StatusReady, domain.StatusNeedsInput)
	if err != nil {
		return err
	}
	now := o.now()
	for _, t := range ts {
		if t.PR == 0 || !(ciWatched(t) || fixWatched(t)) {
			continue
		}
		o.mu.Lock()
		last := o.lastCI[t.ID]
		due := now.Sub(last) >= o.ciPoll
		if due {
			o.lastCI[t.ID] = now
		}
		o.mu.Unlock()
		if !due {
			continue
		}
		p, err := o.st.Project(ctx, t.ProjectID)
		if err != nil {
			return err
		}
		pr, err := o.gh.Pull(ctx, p.Repo, t.PR)
		if err != nil {
			o.log.Warn("poll PR", "ticket", t.ID, "pr", t.PR, "err", err)
			if err := o.noteUnreadCI(ctx, t.ID, err); err != nil {
				return err
			}
			continue
		}
		if err := o.applyPull(ctx, t, pr); err != nil {
			return err
		}
	}
	return nil
}

// unreadCINote starts the note of a ticket whose CI no GitHub token may read.
const unreadCINote = "cannot read CI: "

// noteUnreadCI says on a ticket waiting for CI that a GitHub token lacks a
// permission, when that is why its poll failed. The ticket goes on waiting,
// so it recovers once the permission is granted.
func (o *Orchestrator) noteUnreadCI(ctx context.Context, id int64, cause error) error {
	var missing *MissingPermissionError
	if !errors.As(cause, &missing) {
		return nil
	}
	_, err := o.update(ctx, id, func(t *domain.Ticket) error {
		note := unreadCINote + missing.Error()
		if t.Status != domain.StatusWaiting || t.Stage != domain.StageCI || t.StatusNote == note {
			return errUnchanged
		}
		t.StatusNote = note
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

// applyPull applies a polled PR to the ticket's current row. The poll took a
// network round trip, so the row read before it may be stale: a user action
// or a run may have changed the ticket meanwhile.
func (o *Orchestrator) applyPull(ctx context.Context, polled domain.Ticket, pr PullState) error {
	t, changed, err := o.applyPullLocked(ctx, polled, pr)
	if err == nil && changed && polled.Stage == domain.StageFix && t.Stage == domain.StageCI {
		o.RecheckCI(t.ID) // a push in fix: its CI may be done already
	}
	if err == nil && changed && t.Status == domain.StatusDone && t.Stage == domain.StageMerged {
		// After tmu is released: deleting gigabytes must not hold up every
		// other ticket update.
		o.freeWorkspace(ctx, t)
	}
	return err
}

func (o *Orchestrator) applyPullLocked(ctx context.Context, polled domain.Ticket, pr PullState) (domain.Ticket, bool, error) {
	o.tmu.Lock()
	defer o.tmu.Unlock()
	t, err := o.st.Ticket(ctx, polled.ID)
	if err != nil {
		return t, false, err
	}
	if t.PR != polled.PR || !(ciWatched(t) || fixWatched(t)) {
		return t, false, nil // moved on while we polled
	}
	if o.onPull(ctx, &t, pr) {
		return t, true, o.save(ctx, &t)
	}
	return t, false, nil
}

// RecheckCI makes the next scheduler pass poll a ticket's PR immediately.
func (o *Orchestrator) RecheckCI(ticketID int64) {
	o.mu.Lock()
	delete(o.lastCI, ticketID)
	o.mu.Unlock()
	o.Kick()
}

// onPull applies a PR's state to its ticket and reports whether it changed.
// The caller holds tmu, and deletes a merged ticket's folders once it has
// saved the ticket and released tmu.
func (o *Orchestrator) onPull(ctx context.Context, t *domain.Ticket, pr PullState) bool {
	notify := func(ev domain.NotifyEvent, t domain.Ticket, body string) { o.notify(ctx, ev, t, body) }
	switch {
	case pr.Merged:
		t.Status, t.Stage = domain.StatusDone, domain.StageMerged
		t.StatusNote = "merged"
		o.notify(ctx, domain.NotifyMerged, *t, "PR merged")
		return true
	case pr.State == "closed":
		t.Status = domain.StatusFailed
		t.StatusNote = "the PR was closed without merging"
		return true
	case fixWatched(*t):
		// Waiting in fix, only a push that is not the agent's changes
		// anything: the old failure is dropped and the new head tested.
		if !o.pushedByUser(ctx, *t, pr.HeadSHA) {
			return false
		}
		if err := o.userPushed(ctx, t, pr.HeadSHA); err != nil {
			o.log.Error("cancel rounds after a push", "ticket", t.ID, "err", err)
		}
		return true
	case t.Status == domain.StatusInReview && pr.HeadSHA != t.VerifiedSHA:
		// Review (and Merge) are for the verified commit only. The new
		// head is tested once its CI is green.
		t.Stage, t.Status = domain.StageCI, domain.StatusWaiting
		t.StatusNote = "the PR head moved after verification; waiting for CI on " + shortSHA(pr.HeadSHA)
		t.VerifiedSHA = ""
		return true
	case pr.MergeableState == "dirty":
		toFix(t, fixConflict, "merge conflict with the base branch", pr.HeadSHA, notify)
		return true
	case pr.CI == "failure" && !checksPending(pr):
		// A fix run starts only once every check has finished, so it sees
		// all of the failures at once.
		toFix(t, fixCIFailed, "CI failed", pr.HeadSHA, notify)
		return true
	case pr.CI == "success" || pr.CI == "none":
		if t.Status == domain.StatusInReview {
			return false
		}
		if t.VerifiedSHA != "" && t.VerifiedSHA == pr.HeadSHA && !pr.Draft {
			t.Status = domain.StatusInReview
			t.StatusNote = "ready for your review"
			o.notify(ctx, domain.NotifyPRReady, *t, "PR is green and ready for your review")
			return true
		}
		t.Stage, t.Status = domain.StageVerify, domain.StatusReady
		t.StatusNote = "CI is green"
		return true
	}
	// Pending. A note that CI cannot be read is over.
	if !strings.HasPrefix(t.StatusNote, unreadCINote) {
		return false
	}
	t.StatusNote = "waiting for CI"
	if t.VerifiedSHA != "" {
		t.StatusNote = "verified; waiting for the final CI run"
	}
	return true
}

// fixWatched reports whether the CI poller watches t's PR for a push while
// it waits in fix: Ready for its fix run, or on a fix round.
func fixWatched(t domain.Ticket) bool {
	return t.Stage == domain.StageFix && (t.Status == domain.StatusReady || t.Status == domain.StatusNeedsInput)
}

// checksPending reports whether any check on the PR head is still running.
func checksPending(pr PullState) bool {
	for _, c := range pr.Checks {
		if c.Pending {
			return true
		}
	}
	return false
}
