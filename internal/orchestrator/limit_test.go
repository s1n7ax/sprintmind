package orchestrator

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/config"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// The parallel-run limit set in Settings applies at once, without a
// restart: a raise starts waiting tickets, a cut stops no working run, and
// clearing it brings the server config's value back.
func TestParallelLimitFromSettings(t *testing.T) {
	h := newHarness(t) // the server config allows 2
	for _, title := range []string{"One", "Two", "Three", "Four", "Five"} {
		h.newTicket(domain.Ticket{Title: title, Stage: domain.StageBuild}) // the question lane takes none
	}
	runs := []*testRun{h.nextRun(), h.nextRun()}
	h.noRun(100 * time.Millisecond)
	if l, err := h.o.MaxParallel(h.ctx); err != nil || l.Set != 0 || l.Effective() != 2 {
		t.Fatalf("limit = %+v, %v; want the server config's 2", l, err)
	}

	if err := h.o.SetMaxParallel(h.ctx, 4); err != nil {
		t.Fatal(err)
	}
	runs = append(runs, h.nextRun(), h.nextRun())
	h.noRun(100 * time.Millisecond)
	if got := h.o.ActiveRuns(); got != 4 {
		t.Fatalf("active runs = %d, want 4", got)
	}

	if err := h.o.SetMaxParallel(h.ctx, 1); err != nil {
		t.Fatal(err)
	}
	h.noRun(100 * time.Millisecond)
	for _, r := range runs {
		if r.Sess.isEnded() || r.Ctx.Err() != nil {
			t.Fatalf("run %d stopped when the limit was lowered", r.ID())
		}
	}
	if got := h.o.ActiveRuns(); got != 4 {
		t.Fatalf("active runs = %d, want the 4 still working", got)
	}

	for _, bad := range []int{-1, 21} {
		if err := h.o.SetMaxParallel(h.ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("SetMaxParallel(%d) = %v, want ErrInvalid", bad, err)
		}
	}
	if l, _ := h.o.MaxParallel(h.ctx); l.Set != 1 {
		t.Fatalf("limit = %+v after refused values, want 1 kept", l)
	}

	// A new orchestrator on the same store, as after a restart, keeps it.
	again := New(Options{Config: h.cfg, Store: h.st})
	if l, _ := again.MaxParallel(h.ctx); l.Effective() != 1 || l.Set != 1 || l.Default != 2 {
		t.Fatalf("limit after restart = %+v, want 1 from Settings", l)
	}

	if err := h.o.SetMaxParallel(h.ctx, 0); err != nil {
		t.Fatal(err)
	}
	if l, _ := h.o.MaxParallel(h.ctx); l.Set != 0 || l.Effective() != 2 {
		t.Fatalf("limit = %+v, want the server config's 2 back", l)
	}
	h.noRun(100 * time.Millisecond) // 4 working, limit 2

	if err := h.o.SetMaxParallel(h.ctx, 5); err != nil {
		t.Fatal(err)
	}
	h.nextRun()
	if got := h.o.ActiveRuns(); got != 5 {
		t.Fatalf("active runs = %d, want 5", got)
	}
}

// verify queues a verify ticket for issue n.
func (h *harness) verify(n int) domain.Ticket {
	h.t.Helper()
	return h.newTicket(domain.Ticket{Title: "Verify", Stage: domain.StageVerify, Issue: n})
}

// Browser runs work at once up to the parallel-browser limit, each with the
// browser tools; the next one waits and its card names them all. The limit
// set in Settings applies at once: a raise starts waiting runs, a cut stops
// none.
func TestBrowserLimitFromSettings(t *testing.T) {
	h := newHarness(t, func(h *harness, o *Options) {
		o.Config.MaxParallelRuns = 5
		o.Config.MaxParallelBrowsers = 2
		o.Config.MCPServers = map[string]config.MCPServer{"playwright": {Command: "playwright-mcp"}}
		o.Config.BrowserMCPServers = []string{"playwright"}
		h.cfg = o.Config
	})
	a := h.verify(108)
	runs := []*testRun{h.nextRun()}
	h.verify(110)
	runs = append(runs, h.nextRun())
	for _, r := range runs {
		raw, err := os.ReadFile(r.Spec.MCPConfig)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "playwright") {
			t.Fatalf("run %d lacks the browser tools: %s", r.ID(), raw)
		}
	}
	c, d := h.verify(111), h.verify(112)
	h.noRun(100 * time.Millisecond)
	h.waitReason(c.ID, "waiting for a browser (2 of 2 busy: #108 is verifying, #110 is verifying)")

	// A run without a browser needs none.
	build := h.newTicket(domain.Ticket{Title: "Build", Stage: domain.StageBuild})
	if r := h.nextRun(); r.Info.TicketID != build.ID {
		t.Fatalf("run = %+v, want the build's", r.Info)
	}

	if err := h.o.SetMaxBrowsers(h.ctx, 3); err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	if r.Info.TicketID != c.ID {
		t.Fatalf("run = %+v, want the first waiting verify", r.Info)
	}
	runs = append(runs, r)
	h.noRun(100 * time.Millisecond)

	if err := h.o.SetMaxBrowsers(h.ctx, 1); err != nil {
		t.Fatal(err)
	}
	h.waitReason(d.ID, "waiting for a browser (3 of 1 busy: #108 is verifying, #110 is verifying, #111 is verifying)")
	for _, r := range runs {
		if r.Sess.isEnded() || r.Ctx.Err() != nil {
			t.Fatalf("run %d stopped when the limit was lowered", r.ID())
		}
	}

	// Freed browsers go to the waiting run only once under the new limit.
	if err := h.o.Stop(h.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	h.waitReason(d.ID, "waiting for a browser (2 of 1 busy: #110 is verifying, #111 is verifying)")
	for _, r := range runs[1:] {
		h.noRun(50 * time.Millisecond)
		if err := h.o.Stop(h.ctx, r.Info.TicketID); err != nil {
			t.Fatal(err)
		}
	}
	if r := h.nextRun(); r.Info.TicketID != d.ID {
		t.Fatalf("run = %+v, want the last verify", r.Info)
	}
}

// A browser run takes a run slot like any other.
func TestBrowserRunNeedsAFreeSlot(t *testing.T) {
	h := newHarness(t, func(h *harness, o *Options) { o.Config.MaxParallelBrowsers = 5 }) // 2 run slots
	h.busy()
	v := h.verify(9)
	h.waitReason(v.ID, "waiting for a free run slot (2 of 2 busy) · 1st in line")
}

// The value set in Settings outlives a restart, can be cleared, and a value
// out of range changes nothing.
func TestBrowserLimitIsStored(t *testing.T) {
	h := newHarness(t) // the server config allows 1
	want := func(o *Orchestrator, set, effective int) {
		t.Helper()
		if l, err := o.MaxBrowsers(h.ctx); err != nil || l != (ParallelLimit{Default: 1, Set: set}) || l.Effective() != effective {
			t.Fatalf("limit = %+v, %v; want %d set, %d applied", l, err, set, effective)
		}
	}
	want(h.o, 0, 1)
	if err := h.o.SetMaxBrowsers(h.ctx, 20); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []int{-1, 21} {
		if err := h.o.SetMaxBrowsers(h.ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("SetMaxBrowsers(%d) = %v, want ErrInvalid", bad, err)
		}
	}
	want(New(Options{Config: h.cfg, Store: h.st}), 20, 20)
	if err := h.o.SetMaxBrowsers(h.ctx, 0); err != nil {
		t.Fatal(err)
	}
	want(h.o, 0, 1)
}

// A server config value above what Settings accepts counts as the highest one.
func TestBrowserLimitFromTheConfigIsCapped(t *testing.T) {
	h := newHarness(t, func(_ *harness, o *Options) { o.Config.MaxParallelBrowsers = 50 })
	if l, err := h.o.MaxBrowsers(h.ctx); err != nil || l.Default != MaxBrowsersCap {
		t.Fatalf("limit = %+v, %v; want a default of %d", l, err, MaxBrowsersCap)
	}
}

// A browser run that fails to start gives its browser back.
func TestFailedStartFreesTheBrowser(t *testing.T) {
	h := newHarness(t)
	h.runner.failNext(errors.New("no such binary"))
	a := h.verify(1)
	h.waitState(a.ID, domain.StatusFailed, domain.StageVerify)
	h.runner.failNext(nil)
	b := h.verify(2)
	if r := h.nextRun(); r.Info.TicketID != b.ID {
		t.Fatalf("run = %+v, want the second verify", r.Info)
	}
}
