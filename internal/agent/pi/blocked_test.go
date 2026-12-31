package pi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// A model the user's Cursor team blocks ends the run with what to do about
// it, and Cursor's own words stay in the log line's data.
func TestBlockedModel(t *testing.T) {
	disabled := func(name string) string {
		return "[MODEL_BLOCKED] " + name + " is disabled for your team Your team admin has disabled " + name + ". Choose an allowed Auto mode."
	}
	for _, tc := range []struct{ model, msg, want string }{
		{"cursor/auto-smart@balanced", disabled("Auto Balance"),
			"Your Cursor team has disabled Auto Balance. Pick another Auto mode as the model: Auto Intelligence or Auto Cost. Then try again."},
		{"cursor/auto-smart@intelligence", disabled("Auto Intelligence"),
			"Your Cursor team has disabled Auto Intelligence. Pick another Auto mode as the model: Auto Balance or Auto Cost. Then try again."},
		{"cursor/auto-smart@cost", disabled("Auto Cost"),
			"Your Cursor team has disabled Auto Cost. Pick another Auto mode as the model: Auto Balance or Auto Intelligence. Then try again."},
		{"cursor/auto-smart", disabled("Auto Balance"),
			"Your Cursor team has disabled Auto Balance. Pick another Auto mode as the model: Auto Intelligence or Auto Cost. Then try again."},
		{"cursor/auto-smart", "[MODEL_BLOCKED] Not allowed",
			"Your Cursor team has disabled this Auto mode. Pick another Auto mode as the model: Auto Balance, Auto Intelligence or Auto Cost. Then try again."},
		{"cursor/composer-2.5", "[MODEL_BLOCKED] Composer 2.5 is disabled for your team",
			"Your Cursor team has disabled composer-2.5. Pick another model. Then try again."},
		{"cursor/auto-smart@cost", "Cursor Router mode cursor/auto-smart@cost is unavailable in the current catalog. Run /cursor-refresh-models or choose an available model with /model.",
			"Your Cursor account does not offer Auto Cost. Pick another Auto mode as the model: Auto Balance or Auto Intelligence. Then try again."},
		{"cursor/auto-smart@cost", "connection reset", ""},
		{"openai/gpt-5.5", "[MODEL_BLOCKED] no", ""},
	} {
		platform, _ := domain.PiModel(tc.model)
		p := parser{model: tc.model, platform: platform}
		line, _ := json.Marshal(map[string]any{"type": "message_end", "message": map[string]any{
			"role": "assistant", "content": []any{}, "stopReason": "error", "errorMessage": tc.msg}})
		evs, _, _ := p.handle(line)
		want := tc.want
		if want == "" {
			want = tc.msg
		}
		if len(evs) != 1 || evs[0].Log == nil || evs[0].Log.Text != want {
			t.Errorf("%s, %q: events = %+v, want one error %q", tc.model, tc.msg, evs, want)
			continue
		}
		if kept := strings.Contains(string(evs[0].Log.Data), "cursorError"); kept != (tc.want != "") {
			t.Errorf("%s, %q: data = %s", tc.model, tc.msg, evs[0].Log.Data)
		}
		if err := p.runErr(); err == nil || err.Error() != "pi: "+want {
			t.Errorf("%s, %q: run error = %v, want %q", tc.model, tc.msg, err, want)
		}
		if p.limit != nil {
			t.Errorf("%s, %q: counted as a usage limit", tc.model, tc.msg)
		}
	}
}
