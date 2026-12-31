package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/cursor"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// fakeCursor stands in for cursor.Service: it rejects the keys of the
// accounts in rejected.
type fakeCursor struct {
	st       *store.Store
	rejected chan int64 // accounts Cursor stopped accepting
}

func (f *fakeCursor) Recheck(ctx context.Context, id int64) error {
	select {
	case bad := <-f.rejected:
		if bad == id {
			return errors.Join(cursor.ErrRejected, f.st.MarkAccountNeedsSignIn(ctx, id))
		}
	default:
	}
	return nil
}

func newCursorHarness(t *testing.T, opts ...harnessOpt) (*harness, *fakeCursor) {
	t.Helper()
	f := &fakeCursor{rejected: make(chan int64, 1)}
	return newHarness(t, append(opts, func(h *harness, o *Options) { f.st, o.Cursor = h.st, f })...), f
}

func onlyCursor(h *harness, _ *Options) {
	if err := h.st.SetSetting(h.ctx, SettingPlatforms, "cursor"); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) cursorAccount(label string, prio int) domain.Account {
	h.t.Helper()
	a, err := h.st.CreateAccount(h.ctx, domain.Account{Kind: domain.AccountCursor, Label: label, Priority: prio}, "key-"+label)
	if err != nil {
		h.t.Fatal(err)
	}
	return a
}

const cursorModel = "cursor/composer-2.5"

// A Pi run on Cursor gets the first Cursor account's key and no other
// credential, stays on this computer, and books no spend.
func TestCursorRunUsesItsKeyOnly(t *testing.T) {
	h, _ := newCursorHarness(t)
	h.o.Drain(true)
	a := h.cursorAccount("a", 0)
	h.cursorAccount("b", 1)
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: cursorModel})
	h.o.Drain(false)

	r := h.nextRun()
	for k, want := range map[string]string{
		"CURSOR_API_KEY": "key-a", "PI_CURSOR_RUNTIME": "local", "PI_CURSOR_SETTING_SOURCES": "project,team,mdm",
		"OPENROUTER_API_KEY": "", "CLAUDE_CODE_OAUTH_TOKEN": "",
	} {
		if got := r.Spec.Env[k]; got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if run := h.run(r.ID()); run.AccountID != a.ID || run.Model != cursorModel {
		t.Fatalf("run = %+v", run)
	}
	r.Sess.Emit(agent.Event{Cost: 0.75})
	r.Sess.Finish(agent.Event{Summary: "done"})
	h.waitInactive(tk.ID)
	if got := h.ticket(tk.ID); got.SpendUSD != 0 {
		t.Fatalf("a Cursor run booked $%v", got.SpendUSD)
	}
	evs, _ := h.st.Events(h.ctx, r.ID(), 0, 100)
	named := false
	for _, ev := range evs {
		named = named || strings.Contains(ev.Text, "on Cursor with the account a")
	}
	if !named {
		t.Fatal("the run's log does not name the Cursor account")
	}
}

// A usage limit moves the stage to the next key; with every key at its limit
// the ticket waits and starts again by itself.
func TestCursorLimitSwitchesKeyThenWaits(t *testing.T) {
	h, _ := newCursorHarness(t)
	h.o.Drain(true)
	h.cursorAccount("a", 0)
	b := h.cursorAccount("b", 1)
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: cursorModel})
	h.o.Drain(false)

	h.nextRun().Sess.Emit(agent.Event{Limit: &agent.Limit{Type: "cursor"}})
	r2 := h.nextRun()
	if got := h.run(r2.ID()).AccountID; got != b.ID {
		t.Fatalf("second run on account %d, want b", got)
	}
	r2.Sess.Emit(agent.Event{Limit: &agent.Limit{Type: "cursor"}})
	h.waitTicket(tk.ID, "waiting", func(t domain.Ticket) bool { return t.Status == domain.StatusWaiting })
	h.noRun(50 * time.Millisecond)
	h.clock.Advance(time.Hour + 2*time.Minute)
	h.nextRun()
}

// A key Cursor stopped accepting is marked and the stage goes on with the
// next one; with none left the ticket says what to do.
func TestCursorKeyRejectedWhileRunning(t *testing.T) {
	h, f := newCursorHarness(t)
	h.o.Drain(true)
	a := h.cursorAccount("a", 0)
	b := h.cursorAccount("b", 1)
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: cursorModel})
	h.o.Drain(false)

	lost := agent.Event{Err: errors.New("pi: Cursor SDK authentication failed: the API key may be invalid")}
	r1 := h.nextRun()
	f.rejected <- a.ID
	r1.Sess.Finish(lost)
	r2 := h.nextRun()
	if got := h.run(r1.ID()); got.Status != domain.RunLimited || got.Error != "the Cursor key stopped working" {
		t.Fatalf("first run = %s %q", got.Status, got.Error)
	}
	if got := h.run(r2.ID()).AccountID; got != b.ID {
		t.Fatalf("second run on account %d, want b", got)
	}
	f.rejected <- b.ID
	r2.Sess.Finish(lost)
	got := h.waitTicket(tk.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })
	if !strings.Contains(got.StatusNote, "replace one in Settings") {
		t.Fatalf("note = %q", got.StatusNote)
	}
}

func TestCursorTicketWithoutKeyFails(t *testing.T) {
	h, _ := newCursorHarness(t)
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: cursorModel})
	got := h.waitTicket(tk.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })
	if got.StatusNote != "no Cursor account configured: add one in Settings" {
		t.Fatalf("note = %q", got.StatusNote)
	}
}

// With only Cursor switched on, the server refuses a choice of anything else,
// and starts no run for a ticket made before that, even with an account there.
func TestOnlyAllowedPlatformsRun(t *testing.T) {
	h, _ := newCursorHarness(t, onlyCursor)
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "claude"}, "claude-token"); err != nil {
		t.Fatal(err)
	}
	for _, in := range []NewTicket{
		{Idea: "an idea", Agent: domain.AgentClaude, Model: "opus"},
		{Idea: "an idea", Agent: domain.AgentPi, Model: "openai/gpt-5.5"},
	} {
		if _, err := h.o.CreateTicket(h.ctx, h.project.ID, in); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "use Cursor instead") {
			t.Errorf("%s %s: %v", in.Agent, in.Model, err)
		}
	}
	for _, model := range []string{"openai/gpt-5.5", "chatgpt/gpt-5.5"} {
		tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: model})
		got := h.waitTicket(tk.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })
		if !strings.HasPrefix(got.StatusNote, "this server may not use") {
			t.Errorf("%s: note = %q", model, got.StatusNote)
		}
	}
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentClaude, Model: "opus"})
	h.waitTicket(tk.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })
	h.noRun(50 * time.Millisecond)
	model := "opus"
	claude := domain.AgentClaude
	if _, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Agent: &claude, Model: &model}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("patch = %v", err)
	}

	// The Manager is told when it drafts such a ticket, not the user later.
	h.cursorAccount("a", 0)
	if _, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "draft one"}, Agent: domain.AgentPi, Model: cursorModel}); err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	if _, err := h.o.ToolProposeTicket(h.ctx, r.ID(), ProposedTicket{Title: "t", Idea: "i", Agent: claude, Model: model}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "use Cursor instead") {
		t.Fatalf("draft on Claude = %v", err)
	}
	propose(t, h, r, ProposedTicket{Title: "t", Idea: "i", Agent: domain.AgentPi, Model: cursorModel})
}

// The switches apply at once: a waiting ticket does not run on a platform
// switched off meanwhile, a run that works already finishes, and the platform
// works again once it is back on.
func TestPlatformSwitchedOffAndOn(t *testing.T) {
	h, _ := newCursorHarness(t)
	h.o.Drain(true)
	h.cursorAccount("a", 0)
	first := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: cursorModel})
	h.o.Drain(false)
	r := h.nextRun()

	if err := h.o.SetPlatforms(h.ctx, []domain.Platform{domain.PlatformChatGPT, domain.PlatformClaude}); err != nil {
		t.Fatal(err)
	}
	second := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: cursorModel})
	got := h.waitTicket(second.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })
	if want := "this server may not use Cursor, which is switched off in Settings; use Claude or the ChatGPT plan instead, or switch it on there"; got.StatusNote != want {
		t.Fatalf("note = %q", got.StatusNote)
	}
	if run := h.run(r.ID()); run.Status != domain.RunRunning {
		t.Fatalf("the working run is %s", run.Status)
	}
	r.Sess.Finish(agent.Event{Summary: "done"})
	h.waitInactive(first.ID)

	for _, bad := range [][]domain.Platform{nil, {"curser"}, {domain.PlatformCursor, "curser"}} {
		if err := h.o.SetPlatforms(h.ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("SetPlatforms(%v) = %v", bad, err)
		}
	}
	if err := h.o.SetPlatforms(h.ctx, domain.Platforms); err != nil {
		t.Fatal(err)
	}
	// Every platform on is the unset setting, so a later version's new
	// platform is on as well.
	if _, found, err := h.st.Setting(h.ctx, SettingPlatforms); found || err != nil {
		t.Fatalf("setting found = %v, %v", found, err)
	}
	if err := h.o.CheckPlatform(h.ctx, domain.AgentPi, cursorModel); err != nil {
		t.Fatal(err)
	}
}

// A model the Cursor team blocks ends the run once, with one error in a
// conversation; nothing starts by itself, the saved model stays, and the next
// message runs on the mode the user picks.
func TestCursorBlockedMode(t *testing.T) {
	h, _ := newCursorHarness(t)
	h.cursorAccount("a", 0)
	const balanced, cost = "cursor/auto-smart@balanced", "cursor/auto-smart@cost"
	const why = "Your Cursor team has disabled Auto Balance."
	block := func(r *testRun) {
		r.Sess.Emit(agent.Event{Log: &domain.RunEvent{Kind: domain.EventError, Text: why}})
		r.Sess.Finish(agent.Event{Err: errors.New("pi: " + why)})
	}
	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "hello"}, Agent: domain.AgentPi, Model: balanced})
	if err != nil {
		t.Fatal(err)
	}
	failures := func() (out []string) {
		evs, err := h.st.TicketEvents(h.ctx, c.ID, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if ev.Kind == domain.EventError {
				out = append(out, ev.Text)
			}
		}
		return out
	}
	block(h.nextRun())
	h.waitInactive(c.ID)
	h.noRun(50 * time.Millisecond)
	if got := failures(); len(got) != 1 || got[0] != why {
		t.Fatalf("errors = %q", got)
	}
	if got := h.ticket(c.ID); got.Model != balanced || got.StatusNote != "the reply failed: pi: "+why {
		t.Fatalf("conversation = %s %q", got.Model, got.StatusNote)
	}

	model := cost
	if _, err := h.o.PatchTicket(h.ctx, c.ID, TicketPatch{Model: &model}); err != nil {
		t.Fatal(err)
	}
	if err := h.o.Ask(h.ctx, c.ID, ManagerMessage{Text: "again"}); err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	if r.Spec.Model != cost {
		t.Fatalf("next reply on %s", r.Spec.Model)
	}
	// An error the agent did not log is still shown.
	r.Sess.Finish(agent.Event{Err: errors.New("pi exited before the run settled")})
	h.waitInactive(c.ID)
	if got := failures(); len(got) != 2 || got[1] != "the reply failed: pi exited before the run settled" {
		t.Fatalf("errors = %q", got)
	}

	for _, stage := range []domain.Stage{domain.StageExplore, domain.StageJob} {
		tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: balanced, Stage: stage})
		block(h.nextRun())
		got := h.waitTicket(tk.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })
		if got.StatusNote != "pi: "+why || got.Model != balanced {
			t.Fatalf("%s = %s %q", stage, got.Model, got.StatusNote)
		}
		h.noRun(50 * time.Millisecond)
	}
}
