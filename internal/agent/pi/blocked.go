package pi

import (
	"slices"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// autoModel is the id of Cursor's Auto. "auto-smart@<mode>" asks for one Auto
// mode; without a mode Cursor uses its default one.
const autoModel = "auto-smart"

type autoMode struct{ id, name string }

// autoModes are Cursor's Auto modes, in the order the Model picker lists them.
var autoModes = []autoMode{
	{autoModel + "@balanced", "Auto Balance"},
	{autoModel + "@intelligence", "Auto Intelligence"},
	{autoModel + "@cost", "Auto Cost"},
}

// blockedModel says what to do about a model call that failed because the
// user's Cursor team blocks the run's model, or because pi-cursor-sdk 0.5.72
// does not find the Auto mode in the account's catalog. It returns "" for any
// other error. model is a Pi model value (domain.PiModel).
func blockedModel(model, msg string) string {
	platform, id := domain.PiModel(model)
	if platform != domain.PlatformCursor {
		return ""
	}
	blocked := strings.Contains(msg, "MODEL_BLOCKED")
	if !blocked && !(strings.Contains(msg, "Cursor Router mode") && strings.Contains(msg, "is unavailable")) {
		return ""
	}
	name, fix := id, "Pick another model"
	if id == autoModel || strings.HasPrefix(id, autoModel+"@") {
		// Without a mode in the id, only Cursor's own words name the one it
		// blocked.
		i := slices.IndexFunc(autoModes, func(m autoMode) bool {
			return m.id == id || id == autoModel && strings.Contains(msg, m.name)
		})
		name = "this Auto mode"
		var others []string
		for j, m := range autoModes {
			if j == i {
				name = m.name
			} else {
				others = append(others, m.name)
			}
		}
		last := len(others) - 1
		fix = "Pick another Auto mode as the model: " + strings.Join(others[:last], ", ") + " or " + others[last]
	}
	why := "Your Cursor account does not offer "
	if blocked {
		why = "Your Cursor team has disabled "
	}
	return why + name + ". " + fix + ". Then try again."
}
