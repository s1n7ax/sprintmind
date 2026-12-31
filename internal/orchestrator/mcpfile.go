package orchestrator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// Settings waits for the fetch when it shows a project's MCP servers. The
// first one clones the repository, which can take long.
const (
	mcpFetchTimeout = time.Minute
	mcpCloneTimeout = 15 * time.Minute
)

// maxMCPFile is the largest .mcp.json the app reads.
const maxMCPFile = 256 << 10

// FetchRepo brings the app's clone of p up to date with GitHub outside a run
// start. It goes on when the caller goes away, so leaving Settings does not
// cut a clone in half. A project delete waits for it, and refuses it once it
// began.
func (o *Orchestrator) FetchRepo(ctx context.Context, p domain.Project) error {
	o.mu.Lock()
	if o.deleting[p.ID] {
		o.mu.Unlock()
		return errProjectDeleting
	}
	o.launching[p.ID]++
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		if o.launching[p.ID]--; o.launching[p.ID] <= 0 {
			delete(o.launching, p.ID)
		}
		o.mu.Unlock()
	}()
	limit := mcpFetchTimeout
	if _, err := os.Lstat(filepath.Join(o.repoDir(p.ID), ".git")); err != nil {
		limit = mcpCloneTimeout
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
	defer cancel()
	if err := os.MkdirAll(o.projectDir(p.ID), 0o750); err != nil {
		return fmt.Errorf("create project dir: %w", err)
	}
	return o.syncRepo(ctx, p)
}

// MCPFile returns the .mcp.json at the root of p's default branch, as the
// app's own clone has it (ADR 0024); nil when there is none. An agent's clone
// is never read.
func (o *Orchestrator) MCPFile(ctx context.Context, p domain.Project) ([]byte, error) {
	repo := o.repoDir(p.ID)
	// "<mode> <type> <object> <size>\t<path>", or nothing.
	out, err := gitOutput(ctx, repo, "ls-tree", "--long", "refs/remotes/origin/"+p.DefaultBranch, "--", ".mcp.json")
	if err != nil {
		return nil, fmt.Errorf("the app cannot read .mcp.json on %s: %w", p.DefaultBranch, err)
	}
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	f := strings.Fields(out)
	if len(f) < 5 || f[1] != "blob" || !strings.HasPrefix(f[0], "100") {
		return nil, fmt.Errorf(".mcp.json on %s is not a regular file", p.DefaultBranch)
	}
	if size, err := strconv.Atoi(f[3]); err != nil || size > maxMCPFile {
		return nil, fmt.Errorf(".mcp.json on %s is larger than %d KB", p.DefaultBranch, maxMCPFile>>10)
	}
	raw, err := gitOutput(ctx, repo, "cat-file", "blob", f[2])
	if err != nil {
		return nil, fmt.Errorf("the app cannot read .mcp.json on %s: %w", p.DefaultBranch, err)
	}
	return []byte(raw), nil
}
