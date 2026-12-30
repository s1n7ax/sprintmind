package proc

import (
	"fmt"
	"sync"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/sandbox"
)

// Stderr turns an agent's stderr into the run's log and notices when the
// agent never ran, because its sandbox could not start.
type Stderr struct {
	em  *Emitter
	lim *Limiter

	mu sync.Mutex
	// ran is set by the first output that is not bubblewrap refusing to
	// start: from then on, a line that reads like it is the agent's own.
	ran bool
	// blocked is held back from the log until something shows the agent ran.
	blocked *sandbox.BlockedError
}

// NewStderr logs to em, with a rate limit.
func NewStderr(em *Emitter) *Stderr { return &Stderr{em: em, lim: NewLimiter(20, 2)} }

// Line takes one line (Options.OnStderr).
func (s *Stderr) Line(line []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ran && s.blocked == nil {
		if s.blocked = sandbox.Blocked(string(line)); s.blocked != nil {
			return
		}
	}
	s.release()
	s.log(string(line))
}

// Ran notes that the agent wrote to stdout, so its sandbox did start.
func (s *Stderr) Ran() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.release()
}

// Blocked is the reason the sandbox could not start, or nil. It is certain
// once the process has exited.
func (s *Stderr) Blocked() *sandbox.BlockedError {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.blocked
}

// LogDropped notes how many lines the rate limit kept out of the log, if any.
func (s *Stderr) LogDropped() {
	if n := s.lim.Dropped(); n > 0 {
		s.em.Log(domain.EventSystem, fmt.Sprintf("%d stderr lines dropped", n), nil)
	}
}

// release settles that the agent ran, and logs a line held back until now.
func (s *Stderr) release() {
	s.ran = true
	if s.blocked != nil {
		s.log(s.blocked.Line)
		s.blocked = nil
	}
}

func (s *Stderr) log(line string) {
	if s.lim.Allow() {
		s.em.Log(domain.EventError, Truncate(line, MaxToolOutput), nil)
	}
}
