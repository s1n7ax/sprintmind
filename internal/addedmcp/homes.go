package addedmcp

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/fsutil"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// home is a local server's own $HOME, which keeps its package cache across
// runs. A project server's is named after its row, not its name: one added
// again under an old name starts clean.
func (m *Manager) home(s domain.AddedMCPServer) string {
	if s.ProjectID == 0 {
		return filepath.Join(m.Dir, s.Name, "home")
	}
	return filepath.Join(m.ProjectDir, homeName(s), "home")
}

// homeName is a project server's folder under ProjectDir.
func homeName(s domain.AddedMCPServer) string {
	return filepath.Join(strconv.FormatInt(s.ProjectID, 10), strconv.FormatInt(s.ID, 10))
}

// inUse reports whether a working run has the project server.
func (m *Manager) inUse(s domain.AddedMCPServer) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.runs {
		if snap := a.servers[s.Name]; snap != nil && snap.server.ID == s.ID {
			return true
		}
	}
	return false
}

// dropHome deletes the folder of a removed project server, unless a working
// run still has the server: its end deletes it then (Detach).
func (m *Manager) dropHome(s domain.AddedMCPServer) {
	if s.ProjectID != 0 && !m.inUse(s) {
		m.removeFolder(homeName(s))
	}
}

// dropHomeIfRemoved deletes the folder of a project server that was removed
// while the run that just ended had it.
func (m *Manager) dropHomeIfRemoved(s domain.AddedMCPServer) {
	if s.ProjectID == 0 {
		return
	}
	if _, err := m.St.AddedMCP(context.Background(), s.Key()); errors.Is(err, store.ErrNotFound) {
		m.dropHome(s)
	}
}

// RemoveProject deletes the folders of a deleted project's servers; their
// rows went with the project's, and its runs have ended.
func (m *Manager) RemoveProject(id int64) {
	m.removeFolder(strconv.FormatInt(id, 10))
}

// SweepHomes deletes the folders of project servers that no longer exist,
// which a stop of the app can leave behind. Call it before any run starts.
func (m *Manager) SweepHomes(ctx context.Context) error {
	projects, err := os.ReadDir(m.ProjectDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, p := range projects {
		id, err := strconv.ParseInt(p.Name(), 10, 64)
		if err != nil {
			continue // not the app's
		}
		own, err := m.St.ProjectMCPs(ctx, id)
		if err != nil {
			return err
		}
		if len(own) == 0 {
			m.RemoveProject(id)
			continue
		}
		keep := map[string]bool{}
		for _, s := range own {
			keep[strconv.FormatInt(s.Server.ID, 10)] = true
		}
		homes, err := os.ReadDir(filepath.Join(m.ProjectDir, p.Name()))
		if err != nil {
			return err
		}
		for _, h := range homes {
			if !keep[h.Name()] {
				m.removeFolder(filepath.Join(p.Name(), h.Name()))
			}
		}
	}
	return nil
}

// removeFolder deletes a folder under ProjectDir that a local server could
// write into: a planted symlink is unlinked, never followed.
func (m *Manager) removeFolder(name string) {
	root, err := os.OpenRoot(m.ProjectDir)
	if errors.Is(err, fs.ErrNotExist) {
		return // no project server ever started
	}
	if err == nil {
		err = fsutil.RemoveAllIn(root, name)
		_ = root.Close()
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.log().Warn("delete a removed mcp server's folder", "folder", name, "err", err)
	}
}
