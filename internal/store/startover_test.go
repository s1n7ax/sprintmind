package store

import (
	"context"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// StartOver deletes what one ticket's runs made and keeps the runs, behind
// FreshAfterRun; other tickets keep everything.
func TestStartOver(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.CreateProject(ctx, domain.Project{Name: "demo", Repo: "o/demo", DefaultBranch: "main", Agent: domain.AgentFake})
	must(err)
	now := time.Now()
	worked := func() domain.Ticket {
		tk, err := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: "t", Status: domain.StatusInReview, Stage: domain.StageCI, Requirement: "req"})
		must(err)
		run, err := s.CreateRun(ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageBuild, Status: domain.RunSucceeded, StartedAt: &now})
		must(err)
		_, err = s.AddRound(ctx, domain.Round{TicketID: tk.ID, Purpose: domain.PurposeRequirement, Stage: domain.StageDesign})
		must(err)
		_, err = s.AddPlannedWait(ctx, domain.PlannedWait{TicketID: tk.ID, RunID: run.ID, Stage: domain.StageBuild, Reason: "quota", Handover: "note"})
		must(err)
		return tk
	}
	tk, other := worked(), worked()

	started := func(tk domain.Ticket, want bool) {
		t.Helper()
		if got, err := s.EverStarted(ctx, tk); err != nil || got != want {
			t.Fatalf("EverStarted(%d) = %v, %v; want %v", tk.ID, got, err, want)
		}
	}
	started(tk, true)
	tk.Status, tk.Stage, tk.Requirement = domain.StatusBacklog, domain.StageExplore, ""
	must(s.StartOver(ctx, &tk))
	got, err := s.Ticket(ctx, tk.ID)
	must(err)
	runs, err := s.TicketRuns(ctx, tk.ID)
	must(err)
	if got.Status != domain.StatusBacklog || got.Requirement != "" || len(runs) != 1 || got.FreshAfterRun != runs[0].ID || tk.FreshAfterRun != got.FreshAfterRun {
		t.Fatalf("started over = %+v with %d runs", got, len(runs))
	}
	if rds, _ := s.Rounds(ctx, tk.ID); len(rds) != 0 {
		t.Fatalf("%d rounds left", len(rds))
	}
	if since, err := s.RunsSince(ctx, got); err != nil || len(since) != 0 {
		t.Fatalf("runs since = %v, %v", since, err)
	}
	started(got, false)

	// A later save of the row keeps the marker, and a new run counts.
	got.Title = "other"
	must(s.UpdateTicket(ctx, &got))
	got, err = s.Ticket(ctx, tk.ID)
	must(err)
	if got.FreshAfterRun != runs[0].ID {
		t.Fatalf("marker = %d after a save, want %d", got.FreshAfterRun, runs[0].ID)
	}
	_, err = s.CreateRun(ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageExplore, Status: domain.RunRunning, StartedAt: &now})
	must(err)
	started(got, true)

	started(other, true)
	if rds, _ := s.Rounds(ctx, other.ID); len(rds) != 1 {
		t.Fatalf("the other ticket has %d rounds, want 1", len(rds))
	}
}
