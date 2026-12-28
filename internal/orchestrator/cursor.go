package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/cursor"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// Cursor checks the keys of Cursor accounts (cursor.Service).
type Cursor interface {
	// Recheck asks Cursor about the account's key now: cursor.ErrRejected
	// (and the account marked) when Cursor rejects it.
	Recheck(ctx context.Context, accountID int64) error
}

// CheckPlatform refuses a choice of agent and model that runs on a platform
// this server may not send code to (config allowedPlatforms).
func (o *Orchestrator) CheckPlatform(agent domain.AgentKind, model string) error {
	p := domain.PlatformOf(agent, model)
	if p == "" {
		return nil
	}
	return o.CheckAllowed(p)
}

// CheckAllowed refuses platform p when this server may not use it.
func (o *Orchestrator) CheckAllowed(p domain.Platform) error {
	if o.cfg.Allows(p) {
		return nil
	}
	var names []string
	for _, a := range o.cfg.Allowed() {
		names = append(names, a.Label())
	}
	return invalid("this server may not use %s; its setup allows only %s", p.Label(), strings.Join(names, ", "))
}

// Platforms lists the platforms this server may use.
func (o *Orchestrator) Platforms() []domain.Platform { return o.cfg.Allowed() }

// cursorEnv adds what a Pi run on Cursor needs to env. The run stays on this
// computer even when the repository's own settings ask for Cursor's cloud,
// and it takes Cursor rules from the repository and the user's company, not
// from a personal Cursor account.
func cursorEnv(env map[string]string, key string) {
	env["CURSOR_API_KEY"] = key
	env["PI_CURSOR_RUNTIME"] = "local"
	env["PI_CURSOR_SETTING_SOURCES"] = "project,team,mdm"
}

// cursorKeyLost reports whether a run on Cursor failed because Cursor now
// rejects its key, which marks the account.
func (o *Orchestrator) cursorKeyLost(ctx context.Context, ar *activeRun, runErr error) bool {
	if o.cursor == nil || runErr == nil || !cursorAuthError(runErr.Error()) {
		return false
	}
	if !errors.Is(o.cursor.Recheck(ctx, ar.run.AccountID), cursor.ErrRejected) {
		return false
	}
	o.event(ctx, ar, domain.EventSystem, fmt.Sprintf("Cursor rejects the key of the account %s; replace it in Settings", o.accountLabel(ctx, ar.run.AccountID)))
	return true
}

// cursorAuthError reports whether a run's error reads like a rejected key, in
// the words of pi-cursor-sdk 0.5.72 (cursor-provider-errors.ts).
func cursorAuthError(msg string) bool {
	return strings.Contains(msg, "API key may be invalid") || strings.Contains(msg, "Cursor SDK authentication failed")
}

func (o *Orchestrator) accountLabel(ctx context.Context, id int64) string {
	a, err := o.st.Account(ctx, id)
	if err != nil {
		return fmt.Sprint(id)
	}
	return a.Label
}
