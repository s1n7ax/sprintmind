package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// POST /backlog moves a ticket, keeping its work unless startOver is set;
// after a start over its text can be edited again. /stop is gone.
func TestMoveToBacklogEndpoint(t *testing.T) {
	ctx := context.Background()
	f := newAPIFixture(t)
	p, err := f.st.CreateProject(ctx, domain.Project{Name: "d", Repo: "a/d", DefaultBranch: "main", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := f.st.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: "t", Idea: "i", Status: domain.StatusInReview, Stage: domain.StageBuild, Requirement: "req"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := f.st.CreateRun(ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageBuild, Status: domain.RunSucceeded, StartedAt: &now}); err != nil {
		t.Fatal(err)
	}
	path := "/api/tickets/" + itoa(tk.ID)
	var got domain.Ticket
	if code, body := f.do("POST", path+"/backlog", `{"startOver":false}`, &got); code != http.StatusOK || got.Status != domain.StatusBacklog || got.Requirement != "req" {
		t.Fatalf("keep = %d %s", code, body)
	}
	if code, body := f.do("POST", path+"/backlog", `{"startOver":false}`, nil); code != http.StatusBadRequest {
		t.Fatalf("move a ticket already there = %d %s", code, body)
	}
	var detail struct {
		Editable bool         `json:"editable"`
		Runs     []domain.Run `json:"runs"`
	}
	if f.do("GET", path, "", &detail); detail.Editable {
		t.Fatal("editable with its work kept")
	}
	got = domain.Ticket{}
	if code, body := f.do("POST", path+"/backlog", `{"startOver":true}`, &got); code != http.StatusOK || got.Requirement != "" || got.Stage != domain.StageExplore {
		t.Fatalf("start over = %d %s", code, body)
	}
	if f.do("GET", path, "", &detail); !detail.Editable || len(detail.Runs) != 1 {
		t.Fatalf("detail after a start over = %+v", detail)
	}
	if code, _ := f.do("POST", path+"/stop", "", nil); code < 400 {
		t.Fatalf("/stop = %d, want it gone", code)
	}
}
