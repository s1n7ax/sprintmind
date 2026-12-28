package orchestrator

import (
	"context"
	"slices"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// SettingPlatforms is the settings key of the allowed platforms: a
// comma-separated list of the platforms switched on in Settings. Unset means
// every one, also those a later version adds.
const SettingPlatforms = "platforms"

// Platforms lists the platforms this server may send code to, in the app's
// order.
func (o *Orchestrator) Platforms(ctx context.Context) ([]domain.Platform, error) {
	v, found, err := o.st.Setting(ctx, SettingPlatforms)
	if err != nil {
		return nil, err
	}
	if !found {
		return slices.Clone(domain.Platforms), nil
	}
	return known(strings.Split(v, ",")), nil
}

// known returns the platforms of the app that names lists, in the app's order.
func known[S ~string](names []S) []domain.Platform {
	out := []domain.Platform{}
	for _, p := range domain.Platforms {
		if slices.Contains(names, S(p)) {
			out = append(out, p)
		}
	}
	return out
}

// CheckPlatforms returns an ErrInvalid error when on cannot be given to
// SetPlatforms: it is empty, or names a platform the app does not have.
func CheckPlatforms(on []domain.Platform) error {
	if len(on) == 0 {
		return invalid("at least one AI service must stay on")
	}
	for _, p := range on {
		if !slices.Contains(domain.Platforms, p) {
			return invalid("unknown AI service %q; use any of %v", p, domain.Platforms)
		}
	}
	return nil
}

// SetPlatforms makes on the only platforms this server may send code to. It
// applies to everything created, changed or started from now on; runs that
// work already finish. It returns an ErrInvalid error for a list
// CheckPlatforms refuses, changing nothing, and the store's error when the
// write fails.
func (o *Orchestrator) SetPlatforms(ctx context.Context, on []domain.Platform) error {
	if err := CheckPlatforms(on); err != nil {
		return err
	}
	on = known(on)
	if len(on) == len(domain.Platforms) {
		return o.st.DeleteSetting(ctx, SettingPlatforms)
	}
	names := make([]string, len(on))
	for i, p := range on {
		names[i] = string(p)
	}
	return o.st.SetSetting(ctx, SettingPlatforms, strings.Join(names, ","))
}

// CheckPlatform refuses a choice of agent and model that runs on a platform
// switched off in Settings.
func (o *Orchestrator) CheckPlatform(ctx context.Context, agent domain.AgentKind, model string) error {
	p := domain.PlatformOf(agent, model)
	if p == "" {
		return nil
	}
	return o.CheckAllowed(ctx, p)
}

// CheckAllowed refuses platform p when it is switched off in Settings. It
// returns the store's error when it cannot tell.
func (o *Orchestrator) CheckAllowed(ctx context.Context, p domain.Platform) error {
	on, err := o.Platforms(ctx)
	if err != nil {
		return err
	}
	if slices.Contains(on, p) {
		return nil
	}
	names := make([]string, len(on))
	for i, a := range on {
		names[i] = a.Label()
	}
	return invalid("this server may not use %s, which is switched off in Settings; use %s instead, or switch it on there", p.Label(), strings.Join(names, " or "))
}
