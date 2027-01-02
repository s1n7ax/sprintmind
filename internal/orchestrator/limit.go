package orchestrator

import (
	"context"
	"strconv"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// SettingMaxParallel is the settings key of the parallel-run limit set in
// Settings; unset means the server config's maxParallelRuns applies.
const SettingMaxParallel = "max_parallel_runs"

// MaxParallelCap is the highest parallel-run limit Settings accepts.
const MaxParallelCap = 20

// SettingMaxBrowsers is the settings key of the parallel-browser limit set in
// Settings; unset means the server config's maxParallelBrowsers applies.
const SettingMaxBrowsers = "max_parallel_browsers"

// MaxBrowsersCap is the highest parallel-browser limit Settings accepts.
const MaxBrowsersCap = 20

// ParallelLimit is the parallel-run or the parallel-browser limit: the server
// config's value and the one set in Settings.
type ParallelLimit struct {
	Default int // the server config's value
	Set     int // the value set in Settings; 0 when unset
}

// Effective is the limit that applies.
func (l ParallelLimit) Effective() int {
	if l.Set > 0 {
		return l.Set
	}
	return l.Default
}

// MaxParallel returns the parallel-run limit and where it comes from.
func (o *Orchestrator) MaxParallel(ctx context.Context) (ParallelLimit, error) {
	return o.limitSetting(ctx, SettingMaxParallel, o.cfg.MaxParallelRuns)
}

// MaxBrowsers returns the parallel-browser limit and where it comes from. A
// server config value over MaxBrowsersCap counts as the cap.
func (o *Orchestrator) MaxBrowsers(ctx context.Context) (ParallelLimit, error) {
	return o.limitSetting(ctx, SettingMaxBrowsers, min(o.cfg.MaxParallelBrowsers, MaxBrowsersCap))
}

// limitSetting reads the limit stored under key, whose server config value is
// def.
func (o *Orchestrator) limitSetting(ctx context.Context, key string, def int) (ParallelLimit, error) {
	l := ParallelLimit{Default: def}
	v, found, err := o.st.Setting(ctx, key)
	if err != nil || !found {
		return l, err
	}
	if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
		l.Set = n
	}
	return l, nil
}

// CheckMaxParallel returns an ErrInvalid error naming the allowed range when
// n cannot be given to SetMaxParallel.
func CheckMaxParallel(n int) error {
	if n < 0 || n > MaxParallelCap {
		return invalid("maxParallelRuns must be 0 (the server default) to %d", MaxParallelCap)
	}
	return nil
}

// CheckMaxBrowsers returns an ErrInvalid error naming the allowed range when
// n cannot be given to SetMaxBrowsers.
func CheckMaxBrowsers(n int) error {
	if n < 0 || n > MaxBrowsersCap {
		return invalid("maxParallelBrowsers must be 0 (the server default) to %d", MaxBrowsersCap)
	}
	return nil
}

// SetMaxParallel sets the parallel-run limit (1–MaxParallelCap), or clears
// it with 0 so the server config's value applies again. It takes effect at
// once: a raise starts waiting tickets, a cut stops no working run. It
// returns an ErrInvalid error for a value out of range, changing nothing,
// and the store's error when the write fails.
func (o *Orchestrator) SetMaxParallel(ctx context.Context, n int) error {
	if err := CheckMaxParallel(n); err != nil {
		return err
	}
	return o.setLimit(ctx, SettingMaxParallel, n)
}

// SetMaxBrowsers sets the parallel-browser limit (1–MaxBrowsersCap), or
// clears it with 0 so the server config's value applies again. It takes
// effect at once: a raise starts waiting runs, a cut stops no working run. It
// returns an ErrInvalid error for a value out of range, changing nothing, and
// the store's error when the write fails.
func (o *Orchestrator) SetMaxBrowsers(ctx context.Context, n int) error {
	if err := CheckMaxBrowsers(n); err != nil {
		return err
	}
	return o.setLimit(ctx, SettingMaxBrowsers, n)
}

// setLimit stores a checked limit under key, or clears it with 0, and wakes
// the scheduler to apply it.
func (o *Orchestrator) setLimit(ctx context.Context, key string, n int) error {
	var err error
	if n == 0 {
		err = o.st.DeleteSetting(ctx, key)
	} else {
		err = o.st.SetSetting(ctx, key, strconv.Itoa(n))
	}
	if err != nil {
		return err
	}
	o.Kick()
	return nil
}

// parallelLimit is the limit the scheduler applies now. A store error falls
// back to the server config's value, so a failing read never stops the board.
func (o *Orchestrator) parallelLimit(ctx context.Context) int {
	l, err := o.MaxParallel(ctx)
	if err != nil {
		o.log.Error("read parallel-run limit", "err", err)
	}
	return l.Effective()
}

// browserLimit is the parallel-browser limit the scheduler applies now. A
// store error falls back to the server config's value, as in parallelLimit.
func (o *Orchestrator) browserLimit(ctx context.Context) int {
	l, err := o.MaxBrowsers(ctx)
	if err != nil {
		o.log.Error("read parallel-browser limit", "err", err)
	}
	return l.Effective()
}

// takeBrowser takes a browser for a run that is starting, and reports false
// when the parallel-browser limit leaves none. The run gives it back with
// releaseBrowser.
func (o *Orchestrator) takeBrowser(ctx context.Context) bool {
	limit := o.browserLimit(ctx)
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.browsers >= limit {
		return false
	}
	o.browsers++
	return true
}

// releaseBrowser gives a browser back and wakes the scheduler for the runs
// waiting for one.
func (o *Orchestrator) releaseBrowser() {
	o.mu.Lock()
	o.browsers--
	o.mu.Unlock()
	o.Kick()
}

// SettingQuestionLane is the settings key of the question lane's size: how
// many explore and design runs may work on top of the parallel-run limit.
// Unset means DefaultQuestionLane.
const SettingQuestionLane = "question_lane_runs"

// DefaultQuestionLane is the question lane's size when Settings sets none.
const DefaultQuestionLane = 1

// QuestionLaneCap is the largest question lane Settings accepts.
const QuestionLaneCap = 5

// laneNote is the status note of a ticket whose run works in the question
// lane.
const laneNote = "in the question lane"

// isQuestionStage reports whether t's next run is a question stage: a
// ticket's explore or design run, the only runs the question lane takes.
func isQuestionStage(t domain.Ticket) bool {
	// A CI-failure ticket asks no rounds, so its design is not one.
	return t.Kind == domain.KindTicket && !t.FromCIWatch() && (t.Stage == domain.StageExplore || t.Stage == domain.StageDesign)
}

// QuestionLane returns the question lane's size: the value set in Settings,
// or DefaultQuestionLane when none is.
func (o *Orchestrator) QuestionLane(ctx context.Context) (int, error) {
	v, found, err := o.st.Setting(ctx, SettingQuestionLane)
	if err != nil || !found {
		return DefaultQuestionLane, err
	}
	n, perr := strconv.Atoi(v)
	if perr != nil || CheckQuestionLane(n) != nil {
		return DefaultQuestionLane, nil
	}
	return n, nil
}

// CheckQuestionLane returns an ErrInvalid error naming the allowed range when
// n cannot be given to SetQuestionLane.
func CheckQuestionLane(n int) error {
	if n < 0 || n > QuestionLaneCap {
		return invalid("questionLaneRuns must be 0 (no question lane) to %d", QuestionLaneCap)
	}
	return nil
}

// SetQuestionLane sets the question lane's size (0 turns the lane off). It
// takes effect at once: a raise starts waiting question stages, a cut stops
// no working run. It returns an ErrInvalid error for a value out of range,
// changing nothing, and the store's error when the write fails.
func (o *Orchestrator) SetQuestionLane(ctx context.Context, n int) error {
	if err := CheckQuestionLane(n); err != nil {
		return err
	}
	if err := o.st.SetSetting(ctx, SettingQuestionLane, strconv.Itoa(n)); err != nil {
		return err
	}
	o.Kick()
	return nil
}

// questionLane is the lane size the scheduler applies now. A store error
// falls back to the default, so a failing read never stops the board.
func (o *Orchestrator) questionLane(ctx context.Context) int {
	n, err := o.QuestionLane(ctx)
	if err != nil {
		o.log.Error("read question lane size", "err", err)
	}
	return n
}
