package orchestrator

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// toBacklog moves a ticket to the backlog and checks it is there.
func (h *harness) toBacklog(id int64, startOver bool) domain.Ticket {
	h.t.Helper()
	t, err := h.o.MoveToBacklog(h.ctx, id, startOver)
	if err != nil {
		h.t.Fatal(err)
	}
	if got := h.ticket(id); t.Status != domain.StatusBacklog || got.Status != domain.StatusBacklog {
		h.t.Fatalf("moved ticket = %s, saved %s, want backlog", t.Status, got.Status)
	}
	return t
}

// staysInBacklog gives the scheduler and the CI poller time to move a
// ticket, which they must not.
func (h *harness) staysInBacklog(id int64) {
	h.t.Helper()
	h.noRun(80 * time.Millisecond)
	if t := h.ticket(id); t.Status != domain.StatusBacklog {
		h.t.Fatalf("ticket left the backlog: %s/%s %q", t.Status, t.Stage, t.StatusNote)
	}
}

func (h *harness) start(id int64) domain.Ticket {
	h.t.Helper()
	t, err := h.o.StartTicket(h.ctx, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return t
}

// startedRun stores an ended run of the ticket straight in the database.
func (h *harness) startedRun(id int64, stage domain.Stage) domain.Run {
	h.t.Helper()
	now := h.clock.Now()
	r, err := h.st.CreateRun(h.ctx, domain.Run{TicketID: id, Stage: stage, Agent: domain.AgentFake, Status: domain.RunSucceeded, StartedAt: &now, FinishedAt: &now})
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

// A ticket in every status but Backlog and Done moves, with its work.
func TestMoveToBacklogFromEveryStatus(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	until := h.clock.Now().Add(time.Hour)
	for _, tk := range []domain.Ticket{
		{Status: domain.StatusNeedsInput, Stage: domain.StageDesign},
		{Status: domain.StatusReady, Stage: domain.StageBuild},
		{Status: domain.StatusWaiting, Stage: domain.StageDesign, WaitUntil: &until},
		{Status: domain.StatusInReview, Stage: domain.StageCI},
		{Status: domain.StatusFailed, Stage: domain.StageFix, StatusNote: "boom", FixRounds: 2, LoopRuns: 3, NoProgressRuns: 3},
	} {
		tk.Requirement, tk.Decisions = "req", "dec"
		c := h.newTicket(tk)
		h.startedRun(c.ID, tk.Stage)
		got := h.toBacklog(c.ID, false)
		if got.Stage != tk.Stage || got.Requirement != "req" || got.Decisions != "dec" || got.WaitUntil != nil || got.FreshAfterRun != 0 {
			t.Errorf("from %s: %+v", tk.Status, got)
		}
		if tk.Status == domain.StatusFailed && (got.FixRounds != 0 || got.LoopRuns != 0 || got.NoProgressRuns != 0 || !strings.Contains(got.StatusNote, "boom")) {
			t.Errorf("a failed ticket has no fresh tries, or lost its reason: %+v", got)
		}
		if _, err := h.o.MoveToBacklog(h.ctx, c.ID, false); !errors.Is(err, ErrInvalid) {
			t.Errorf("moved a ticket already in the backlog: %v", err)
		}
	}
	done := h.newTicket(domain.Ticket{Status: domain.StatusDone, Stage: domain.StageMerged})
	for _, over := range []bool{false, true} {
		if _, err := h.o.MoveToBacklog(h.ctx, done.ID, over); !errors.Is(err, ErrInvalid) {
			t.Errorf("moved a done ticket (start over %v): %v", over, err)
		}
	}
}

// A working run is stopped, and Start goes on at the same stage and branch.
func TestMoveWorkingToBacklog(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild, Requirement: "req"})
	r := h.nextRun()
	commit(t, r.Info.Workdir, "feature.txt", "v1\n")
	h.toBacklog(tk.ID, false)
	h.waitInactive(tk.ID)
	if st := h.run(r.ID()).Status; st != domain.RunStopped || !r.Sess.isEnded() {
		t.Fatalf("run = %s, ended %v", st, r.Sess.isEnded())
	}
	h.staysInBacklog(tk.ID)
	branch := h.ticket(tk.ID).Branch

	h.start(tk.ID)
	r = h.nextRun()
	if r.Info.Stage != domain.StageBuild || mustGit(t, r.Info.Workdir, "symbolic-ref", "--short", "HEAD") != branch {
		t.Fatalf("started again: %+v, want build on %s", r.Info, branch)
	}
	if _, err := os.Stat(filepath.Join(r.Info.Workdir, "feature.txt")); err != nil {
		t.Fatalf("the work is gone: %v", err)
	}
}

// Start, pressed while the stopped run is still ending, is not undone by
// that run's end.
func TestStartWhileTheMovedRunEnds(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	r := h.nextRun()
	r.Sess.setStuck(true)
	moved := make(chan error, 1)
	go func() {
		_, err := h.o.MoveToBacklog(h.ctx, tk.ID, false)
		moved <- err
	}()
	h.waitState(tk.ID, domain.StatusBacklog, domain.StageBuild)
	h.start(tk.ID)
	r.Sess.Finish(agent.Event{Err: agent.ErrStopped})
	if err := <-moved; err != nil {
		t.Fatal(err)
	}
	if r2 := h.nextRun(); r2.Info.Stage != domain.StageBuild || r2.ID() == r.ID() {
		t.Fatalf("next run = %+v", r2.Info)
	}
}

// A move while the run is starting, with the work kept or not, ends in the
// backlog with no run working.
func TestMoveWhileRunStarts(t *testing.T) {
	for name, over := range map[string]bool{"keep": false, "start over": true} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.o.Drain(true)
			tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild, Requirement: "req"})
			h.startedRun(tk.ID, domain.StageDesign)
			release := h.runner.holdStarts()
			h.o.Drain(false)
			h.o.Kick()
			eventually(t, "the run to be starting", func() bool { return h.o.isActive(tk.ID) })
			moved := make(chan error, 1)
			go func() {
				_, err := h.o.MoveToBacklog(h.ctx, tk.ID, over)
				moved <- err
			}()
			h.waitTicket(tk.ID, "in the backlog", func(t domain.Ticket) bool { return t.Status == domain.StatusBacklog })
			release()
			if err := <-moved; err != nil {
				t.Fatal(err)
			}
			h.waitInactive(tk.ID)
			select {
			case r := <-h.runner.starts: // the run that was starting
				if !r.Sess.isEnded() {
					t.Error("the run kept going")
				}
			default:
			}
			h.staysInBacklog(tk.ID)
			runs, _ := h.st.TicketRuns(h.ctx, tk.ID)
			for _, r := range runs {
				if r.Status == domain.RunRunning || r.Status == domain.RunQueued {
					t.Errorf("run %d is still %s", r.ID, r.Status)
				}
			}
			if got := h.ticket(tk.ID); over && (got.Branch != "" || got.Requirement != "" || got.Stage != domain.StageExplore) {
				t.Errorf("the starting run put work back: %+v", got)
			}
		})
	}
}

// Neither CI nor a usage limit's reset moves a ticket in the backlog; one
// sent back from review returns there without a new verify.
func TestNothingMovesABacklogTicket(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	n, _ := buildToPR(t, h, tk)
	h.toBacklog(tk.ID, false)
	h.gh.setCI(n, "success")
	h.staysInBacklog(tk.ID)
	if got := h.ticket(tk.ID); got.PR != n || got.Branch == "" {
		t.Fatalf("kept ticket lost its PR: %+v", got)
	}

	if got := h.start(tk.ID); got.Status != domain.StatusWaiting || got.Stage != domain.StageCI {
		t.Fatalf("started = %s/%s, want waiting/ci", got.Status, got.Stage)
	}
	nextVerify(t, h)
	h.waitState(tk.ID, domain.StatusInReview, domain.StageCI)
	h.waitInactive(tk.ID)
	h.toBacklog(tk.ID, false)
	h.start(tk.ID)
	h.waitState(tk.ID, domain.StatusInReview, domain.StageCI)
	h.noRun(50 * time.Millisecond)

	until := h.clock.Now().Add(time.Hour)
	limited := h.newTicket(domain.Ticket{Status: domain.StatusWaiting, Stage: domain.StageDesign, WaitUntil: &until})
	h.toBacklog(limited.ID, false)
	h.clock.Advance(2 * time.Hour)
	h.staysInBacklog(limited.ID)
}

// A PR merged on GitHub finishes its ticket in the backlog too.
func TestMergedPullFinishesABacklogTicket(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	n, _ := buildToPR(t, h, tk)
	h.waitInactive(tk.ID)
	h.toBacklog(tk.ID, false)
	h.gh.update(n, func(p *PullState) { p.Merged, p.State = true, "closed" })
	if _, err := h.o.settleUnwatchedPulls(h.ctx); err != nil {
		t.Fatal(err)
	}
	h.waitTicket(tk.ID, "done", func(t domain.Ticket) bool { return t.Status == domain.StatusDone })
}

// Start with an open round asks for its answers, also on schedule; answers
// submitted or changed in the backlog are saved and start nothing.
func TestRoundsInTheBacklog(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Status: domain.StatusNeedsInput, Stage: domain.StageExplore})
	h.addRound(tk.ID, domain.PurposeRequirement, domain.StageDesign, nil)
	h.toBacklog(tk.ID, false)
	if got := h.start(tk.ID); got.Status != domain.StatusNeedsInput {
		t.Fatalf("started with an open round = %s", got.Status)
	}
	h.toBacklog(tk.ID, false)
	at := h.clock.Now().Add(time.Hour)
	if _, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{StartAt: &at}); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(2 * time.Hour)
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageExplore)
	h.noRun(50 * time.Millisecond)

	h.toBacklog(tk.ID, false)
	res := h.answerAndSubmit(tk.ID, 1, "pick", pickA)
	if res.Ticket.Status != domain.StatusBacklog || res.Ticket.Stage != domain.StageDesign || res.Round.CompletedAt == nil {
		t.Fatalf("submitted in the backlog = %s/%s, completed %v", res.Ticket.Status, res.Ticket.Stage, res.Round.CompletedAt)
	}
	h.staysInBacklog(tk.ID)
	if res, err := h.o.RewindRound(h.ctx, tk.ID, 1); err != nil || res.Ticket.Status != domain.StatusBacklog {
		t.Fatalf("rewind in the backlog = %s, %v", res.Ticket.Status, err)
	}
	h.answerAndSubmit(tk.ID, 1, "pick", pickB)
	h.staysInBacklog(tk.ID)

	h.start(tk.ID)
	r := h.nextRun()
	if r.Info.Stage != domain.StageDesign || !strings.Contains(r.Spec.Prompt, "B") {
		t.Fatalf("run = %s:\n%s", r.Info.Stage, r.Spec.Prompt)
	}
}

// Start over on a ticket in review: its PR closes unmerged, everything its
// runs made goes, its text can be edited again, and Start explores the idea
// on a new branch that leads to a new PR.
func TestStartOver(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild, Issue: 41, Idea: "a dark theme", Requirement: "OLDREQ", Decisions: "OLDDEC"})
	h.addRound(tk.ID, domain.PurposeRequirement, domain.StageDesign, map[string]domain.Answer{"pick": {Text: "OLDANSWER"}})
	n := toReview(t, h, tk)
	h.waitInactive(tk.ID)
	if _, err := h.o.RequestChanges(h.ctx, tk.ID, ChangeRequestInput{Note: "OLDCHANGE"}); err != nil {
		t.Fatal(err)
	}
	r := h.nextRun() // the fix run; it is stopped
	old := h.ticket(tk.ID)
	before, _ := h.st.TicketRuns(h.ctx, tk.ID)

	got := h.toBacklog(tk.ID, true)
	h.waitInactive(tk.ID)
	got = h.ticket(got.ID)
	if got.Stage != domain.StageExplore || got.Requirement != "" || got.Decisions != "" || got.PR != 0 || got.Branch != "" || got.VerifiedSHA != "" {
		t.Fatalf("started over = %+v", got)
	}
	if got.Title != tk.Title || got.Idea != "a dark theme" || got.Issue != 41 || got.StatusNote != startedOverNote {
		t.Fatalf("started over lost its idea or issue: %+v", got)
	}
	rounds, _ := h.st.Rounds(h.ctx, tk.ID)
	changes, _ := h.st.ChangeRequests(h.ctx, tk.ID)
	_, proof, _ := h.st.LatestProof(h.ctx, tk.ID)
	if len(rounds) != 0 || len(changes) != 0 || proof {
		t.Fatalf("left: %d rounds, %d change requests, proof %v", len(rounds), len(changes), proof)
	}
	if pr, _ := h.gh.Pull(h.ctx, "", n); pr.State != "closed" || pr.Merged {
		t.Fatalf("PR = %+v, want closed unmerged", pr)
	}
	h.gh.mu.Lock()
	body := h.gh.issues[41]
	h.gh.mu.Unlock()
	if !strings.Contains(body, "a dark theme") || strings.Contains(body, "OLDREQ") {
		t.Fatalf("issue body = %q", body)
	}
	if cs := h.gh.commentsOn(41); len(cs) == 0 || !strings.Contains(cs[len(cs)-1].Body, "withdrawn") {
		t.Fatalf("round comment not withdrawn: %+v", cs)
	}
	if after, _ := h.st.TicketRuns(h.ctx, tk.ID); len(after) != len(before) || h.run(r.ID()).Status != domain.RunStopped {
		t.Fatalf("runs = %d, want the %d from before, the last stopped", len(after), len(before))
	}
	for _, d := range []string{"work", "home"} {
		eventually(t, "the "+d+" folder to go", func() bool {
			_, err := os.Stat(filepath.Join(h.o.repoDir(h.project.ID), "..", d, itoa(tk.ID)))
			return os.IsNotExist(err)
		})
	}
	h.staysInBacklog(tk.ID)
	if _, err := h.o.MoveToBacklog(h.ctx, tk.ID, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("started over twice in a row: %v", err)
	}
	title := "Dim the lights"
	if _, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Title: &title}); err != nil {
		t.Fatalf("edit after a start over: %v", err)
	}

	h.start(tk.ID)
	r = h.nextRun()
	if r.Info.Stage != domain.StageExplore || r.Spec.Resume != "" {
		t.Fatalf("first run = %s, resume %q", r.Info.Stage, r.Spec.Resume)
	}
	for _, s := range []string{"OLDANSWER", "OLDREQ", "OLDDEC", "OLDCHANGE"} {
		if strings.Contains(r.Spec.Prompt, s) {
			t.Errorf("the prompt still holds %s", s)
		}
	}
	if _, err := os.Stat(filepath.Join(r.Info.Workdir, "feature.txt")); !os.IsNotExist(err) {
		t.Errorf("the checkout holds the old code: %v", err)
	}
	title = "Too late"
	if _, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Title: &title}); err == nil {
		t.Error("edited a ticket whose first run started")
	}
	branch := h.ticket(tk.ID).Branch
	if branch == "" || branch == old.Branch {
		t.Fatalf("new branch = %q, old %q", branch, old.Branch)
	}
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), requirementTree(), domain.PurposeRequirement); err != nil {
		t.Fatal(err)
	}
	if rd, _ := h.o.OpenRound(h.ctx, tk.ID); rd == nil || rd.N != 1 {
		t.Fatalf("first round = %+v, want number 1", rd)
	}
	r.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageExplore)
	h.waitInactive(tk.ID)
	if _, err := h.o.mutate(h.ctx, tk.ID, func(c *domain.Ticket) { c.Status, c.Stage = domain.StatusReady, domain.StageBuild }); err != nil {
		t.Fatal(err)
	}
	h.o.Kick()
	if n2, _ := buildToPR(t, h, tk); n2 == n {
		t.Fatalf("the build went on with PR #%d", n)
	}
}

// The same title gives the same branch name, so the new one is numbered.
func TestStartOverNumbersTheBranch(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	_, _ = buildToPR(t, h, tk)
	h.waitInactive(tk.ID)
	old := h.ticket(tk.ID).Branch
	for _, want := range []string{old + "-2", old + "-2"} { // -2 was never pushed
		h.toBacklog(tk.ID, true)
		h.waitInactive(tk.ID)
		h.start(tk.ID)
		r := h.nextRun()
		if got := mustGit(t, r.Info.Workdir, "symbolic-ref", "--short", "HEAD"); got != want {
			t.Fatalf("branch = %q, want %q", got, want)
		}
	}
}

// What a stopped run still saves after the start over is dropped at its end,
// and a PR it still opened is closed.
func TestStartOverDropsWhatTheRunStillAdds(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	r := h.nextRun()
	r.Sess.setStuck(true)
	moved := make(chan error, 1)
	go func() {
		_, err := h.o.MoveToBacklog(h.ctx, tk.ID, true)
		moved <- err
	}()
	h.waitState(tk.ID, domain.StatusBacklog, domain.StageExplore)
	mustGit(t, h.gh.origin, "branch", "late", "main")
	n, _, err := h.gh.CreatePull(h.ctx, "", "late", "main", "late", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.mutate(h.ctx, tk.ID, func(c *domain.Ticket) { c.Requirement, c.PR, c.Branch = "late", n, "late" }); err != nil {
		t.Fatal(err)
	}
	h.addRound(tk.ID, domain.PurposeFollowUp, domain.StageBuild, nil)
	r.Sess.Finish(agent.Event{Err: agent.ErrStopped})
	if err := <-moved; err != nil {
		t.Fatal(err)
	}
	h.waitInactive(tk.ID)
	got := h.ticket(tk.ID)
	rounds, _ := h.st.Rounds(h.ctx, tk.ID)
	if got.Status != domain.StatusBacklog || got.Requirement != "" || got.PR != 0 || got.Branch != "" || len(rounds) != 0 {
		t.Fatalf("after the run ended: %+v, %d rounds", got, len(rounds))
	}
	eventually(t, "the late PR to close", func() bool {
		pr, _ := h.gh.Pull(h.ctx, "", n)
		return pr.State == "closed"
	})
}

// A start over is refused, with nothing thrown away, when the PR is merged
// or unreadable, on a job, and on a ticket no run has started on.
func TestStartOverRefused(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild, Requirement: "req"})
	n, _ := buildToPR(t, h, tk)
	h.waitInactive(tk.ID)
	h.toBacklog(tk.ID, false)
	refused := func(id int64, want string) {
		t.Helper()
		if _, err := h.o.MoveToBacklog(h.ctx, id, true); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Fatalf("start over: %v, want %q", err, want)
		}
	}
	setPull := func(err error) {
		h.gh.mu.Lock()
		h.gh.failPull = err
		h.gh.mu.Unlock()
	}
	setPull(errors.New("github is down"))
	refused(tk.ID, "github is down")
	setPull(nil)
	h.gh.update(n, func(p *PullState) { p.Merged, p.State = true, "closed" })
	refused(tk.ID, "already merged")
	if got := h.ticket(tk.ID); got.PR != n || got.Requirement != "req" || got.FreshAfterRun != 0 {
		t.Fatalf("a refused start over threw work away: %+v", got)
	}

	h.o.Drain(true)
	refused(h.newTicket(domain.Ticket{}).ID, "no run has started")
	job := h.newTicket(domain.Ticket{Kind: domain.KindJob, Stage: domain.StageJob, JobPrompt: "x"})
	h.startedRun(job.ID, domain.StageJob)
	refused(job.ID, "job")
	h.toBacklog(job.ID, false)
}

// A PR GitHub does not close, and an issue it does not update, are named in
// the ticket's note; the ticket has started over all the same.
func TestStartOverWhenGitHubFails(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild, Issue: 41})
	n, _ := buildToPR(t, h, tk)
	h.waitInactive(tk.ID)
	h.gh.setFailState(errors.New("no permission"))
	h.gh.mu.Lock()
	h.gh.failUpdate = errors.New("issues are down")
	h.gh.mu.Unlock()
	got := h.toBacklog(tk.ID, true)
	for _, want := range []string{startedOverNote, "PR #" + itoa(int64(n)) + " is still open", "no permission", "issues are down"} {
		if !strings.Contains(got.StatusNote, want) {
			t.Errorf("note %q lacks %q", got.StatusNote, want)
		}
	}
	if got.PR != 0 || h.ticket(tk.ID).FreshAfterRun == 0 {
		t.Fatalf("ticket = %+v", got)
	}
	h.staysInBacklog(tk.ID) // its open PR's CI is not the ticket's any more
}

// A CI-failure ticket has no explore stage: it begins at design again.
func TestStartOverCIFailureTicket(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	tk := h.newTicket(domain.Ticket{Origin: domain.OriginCIWatch, Stage: domain.StageBuild, Requirement: "req"})
	h.startedRun(tk.ID, domain.StageBuild)
	if got := h.toBacklog(tk.ID, true); got.Stage != domain.StageDesign || got.Requirement != "" {
		t.Fatalf("started over = %s, requirement %q", got.Stage, got.Requirement)
	}
}

// Re-verify and then a move to the backlog, both while the same fix run still
// ends: the last one counts, also when the app shuts down at that moment.
func TestMoveAfterReverify(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	n, _ := buildToPR(t, h, tk)
	h.gh.setCI(n, "failure")
	r := h.nextRun()
	if r.Info.Stage != domain.StageFix {
		t.Fatalf("run = %s, want fix", r.Info.Stage)
	}
	r.Sess.setStuck(true)
	h.gh.setCI(n, "pending") // it must not send the ticket on
	done := make(chan error, 2)
	go func() { _, err := h.o.Reverify(h.ctx, tk.ID); done <- err }()
	h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
	go func() { _, err := h.o.MoveToBacklog(h.ctx, tk.ID, false); done <- err }()
	h.waitState(tk.ID, domain.StatusBacklog, domain.StageCI)
	ar := h.o.activeFor(tk.ID)
	ar.mu.Lock()
	ar.shutdown = true
	ar.mu.Unlock()
	r.Sess.Finish(agent.Event{Err: agent.ErrStopped})
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	h.waitInactive(tk.ID)
	h.staysInBacklog(tk.ID)
}
