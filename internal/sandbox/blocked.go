package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// allowNamespaces lifts Ubuntu's limit on user namespaces until the next
// restart of the Linux it runs on.
const allowNamespaces = "sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0"

// BlockedError says that bubblewrap could not start a sandbox because the
// Linux kernel refused it a user namespace. Its text is what the user reads,
// with the command that fixes it.
type BlockedError struct {
	// Line is what bubblewrap said.
	Line string
}

func (e *BlockedError) Error() string {
	return "the sandbox every agent runs in cannot start, because the Linux that runs the app does not let it create a user namespace. " +
		"Ubuntu 24.04 and later block this by default. If your compose.yaml is not the newest one, download it again and run `docker compose up -d`. " +
		"Otherwise run `" + allowNamespaces + "` on that Linux, or with Colima on a Mac `colima ssh -- " + allowNamespaces + "`, and try again. " +
		"This lasts until that Linux restarts. " +
		"More: https://github.com/s1n7ax/sprintmind/blob/main/docs/self-host.md#when-the-sandbox-cannot-start"
}

// blockedLines are the starts of what bubblewrap 0.13.1 prints when it may not
// create a user namespace, or gets one without the rights in it. Its other
// errors have other causes (a missing path, too many namespaces), which the
// command in BlockedError does not fix.
var blockedLines = []string{
	"bwrap: setting up uid map: Permission denied",
	"bwrap: setting up uid map: Operation not permitted",
	"bwrap: setting up gid map: Permission denied",
	"bwrap: setting up gid map: Operation not permitted",
	"bwrap: No permissions to create a new namespace",
}

// Blocked returns the BlockedError that a line of bubblewrap's stderr stands
// for, or nil when it is about something else.
func Blocked(line string) *BlockedError {
	for _, l := range blockedLines {
		if strings.HasPrefix(line, l) {
			return &BlockedError{Line: line}
		}
	}
	return nil
}

// Check runs argv in the sandbox c describes, to see whether one can start
// here. The error is a *BlockedError when the kernel refused it.
func (c Config) Check(ctx context.Context, argv []string) error {
	args, err := c.Command(argv, nil)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = []string{}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	said := strings.TrimSpace(string(out))
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if blocked := Blocked(said); blocked != nil {
			return blocked
		}
	}
	return fmt.Errorf("sandbox: the check failed: %w: %s", err, said)
}
