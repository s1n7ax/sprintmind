package orchestrator

import (
	"errors"
	"strings"
	"testing"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

func (h *harness) failPull(err error) {
	h.gh.mu.Lock()
	h.gh.failPull = err
	h.gh.mu.Unlock()
}

// A ticket whose CI no token may read says which permission is missing, and
// goes on by itself once it is granted.
func TestUnreadCINote(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	n, _ := buildToPR(t, h, tk)
	before := h.ticket(tk.ID).StatusNote

	const msg = "The GitHub token “Syntxio” lacks the permission Actions: read"
	h.failPull(&MissingPermissionError{Message: msg, Err: errors.New("403")})
	got := h.waitTicket(tk.ID, "the missing permission", func(t domain.Ticket) bool { return strings.Contains(t.StatusNote, msg) })
	if got.Status != domain.StatusWaiting || got.Stage != domain.StageCI {
		t.Errorf("ticket is %s at %s, want waiting at ci", got.Status, got.Stage)
	}

	h.failPull(nil)
	h.o.RecheckCI(tk.ID)
	h.waitTicket(tk.ID, "the old note", func(t domain.Ticket) bool { return t.StatusNote == before })

	h.gh.setCI(n, "success")
	if r := h.nextRun(); r.Info.Stage != domain.StageVerify {
		t.Errorf("run after the permission was granted = %s, want verify", r.Info.Stage)
	}
}
