package orchestrator

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// Wait reasons are worked out by every scheduler pass and kept in memory,
// never written to the ticket: a write would move its updated time, which
// orders the board and tells the Manager's board check that it moved.

// drainNote is the wait reason of every queued ticket while the server
// drains for a restart.
const drainNote = "will start after the restart"

// slotNote is the wait reason of a ticket waiting for a free run slot: busy
// of limit slots are busy and it is place-th in line. laneFull adds that the
// question lane is full too.
func slotNote(busy, limit int, laneFull bool, place int) string {
	lane := ""
	if laneFull {
		lane = "; question lane full"
	}
	return fmt.Sprintf("waiting for a free run slot (%d of %d busy%s) · %s in line", busy, limit, lane, ordinal(place))
}

// ordinal renders n as "1st", "2nd", "3rd", "4th", … "11th", "21st".
func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

// browserHolder describes a run that has a browser.
type browserHolder struct {
	ticket  domain.Ticket
	project string
	paused  bool
}

// describe names the holder and what it does, for a card of project.
func (h browserHolder) describe(project int64) string {
	who := fmt.Sprintf("ticket %d", h.ticket.ID)
	switch {
	case h.ticket.Kind == domain.KindJob:
		who = fmt.Sprintf("the job %q", h.ticket.Title)
	case h.ticket.Issue != 0:
		who = fmt.Sprintf("#%d", h.ticket.Issue)
	}
	if h.ticket.ProjectID != project {
		who += " in " + h.project
	}
	doing := "is running"
	switch h.ticket.Stage {
	case domain.StageVerify:
		doing = "is verifying"
	case domain.StageDesign:
		doing = "is building prototypes"
	}
	if h.paused {
		doing += ", paused"
	}
	return who + " " + doing
}

// browserNote is the wait reason of ticket t while busy of limit browsers are
// taken. holders may miss one whose run is still starting or ending.
func browserNote(t domain.Ticket, busy, limit int, holders []browserHolder) string {
	if len(holders) == 0 {
		return "waiting for a browser"
	}
	names := make([]string, len(holders))
	for i, h := range holders {
		names[i] = h.describe(t.ProjectID)
	}
	list := strings.Join(names, ", ")
	if busy == 1 {
		return fmt.Sprintf("waiting for a browser (%s)", list)
	}
	return fmt.Sprintf("waiting for a browser (%d of %d busy: %s)", busy, limit, list)
}

// browserHolders returns how many browsers are taken, and the active runs
// that have one, oldest run first so a card's list keeps its order.
func (o *Orchestrator) browserHolders() (busy int, holders []browserHolder) {
	o.mu.Lock()
	busy = o.browsers
	var runs []*activeRun
	for _, ar := range o.active {
		if ar.browser {
			runs = append(runs, ar)
		}
	}
	o.mu.Unlock()
	slices.SortFunc(runs, func(a, b *activeRun) int { return cmp.Compare(a.run.ID, b.run.ID) })
	for _, ar := range runs {
		ar.mu.Lock()
		holders = append(holders, browserHolder{ticket: ar.ticket, project: ar.project.Name, paused: ar.paused})
		ar.mu.Unlock()
	}
	return busy, holders
}

// queuedSince is when t entered Ready: its queued time, or its last change
// for a row that has none.
func queuedSince(t domain.Ticket) time.Time {
	if t.QueuedAt != nil {
		return *t.QueuedAt
	}
	return t.UpdatedAt
}

// WaitFor returns why ticket t, as stored, has not started: nil unless it is
// in Ready, not active and the last scheduler pass found a reason.
func (o *Orchestrator) WaitFor(t domain.Ticket) *domain.WaitReason {
	if t.Status != domain.StatusReady {
		return nil
	}
	o.mu.Lock()
	text, ok := o.waits[t.ID]
	_, active := o.active[t.ID]
	o.mu.Unlock()
	if !ok || active {
		return nil
	}
	return &domain.WaitReason{Text: text, Since: queuedSince(t)}
}

// AttachWaits sets each ticket's wait reason.
func (o *Orchestrator) AttachWaits(ts []domain.Ticket) {
	for i := range ts {
		ts[i].Wait = o.WaitFor(ts[i])
	}
}

// setWaits keeps a pass's wait reasons, by ticket id, and tells the UI of
// every ticket whose reason appeared, changed or went.
func (o *Orchestrator) setWaits(ctx context.Context, waits map[int64]string) {
	o.mu.Lock()
	old := o.waits
	o.waits = waits
	o.mu.Unlock()
	changed := map[int64]bool{}
	for id, text := range waits {
		if prev, ok := old[id]; !ok || prev != text {
			changed[id] = true
		}
	}
	for id := range old {
		if _, ok := waits[id]; !ok {
			changed[id] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(changed)) {
		o.publishWait(ctx, id)
	}
}

// publishWait sends a ticket's current row, with its wait reason, to the UI.
// It holds tmu, so the row cannot be older than one a save sent meanwhile.
func (o *Orchestrator) publishWait(ctx context.Context, id int64) {
	o.tmu.Lock()
	defer o.tmu.Unlock()
	t, err := o.st.Ticket(ctx, id)
	if err != nil {
		return // deleted meanwhile: its card is gone
	}
	t.Wait = o.WaitFor(t)
	o.bus.Publish(Message{Type: "ticket", ProjectID: t.ProjectID, TicketID: t.ID, Data: t})
}
