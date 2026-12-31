package addedmcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// FileName is a project's MCP file, at the root of its repository.
const FileName = ".mcp.json"

// parseFile reads an MCP file. It keeps the names of environment values and
// headers only; the values are dropped here and show in no error either.
func (m *Manager) parseFile(raw []byte) ([]domain.MCPFileServer, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		var syn *json.SyntaxError
		if errors.As(err, &syn) {
			line := 1 + bytes.Count(raw[:min(int(syn.Offset), len(raw))], []byte("\n"))
			return nil, fmt.Errorf("%s is not valid JSON (line %d: %v)", FileName, line, syn)
		}
		return nil, fmt.Errorf("%s is not a JSON object", FileName)
	}
	var servers map[string]json.RawMessage
	if list, ok := top["mcpServers"]; ok {
		if err := json.Unmarshal(list, &servers); err != nil {
			return nil, fmt.Errorf("mcpServers in %s is not a JSON object", FileName)
		}
	}
	out := []domain.MCPFileServer{}
	for _, name := range slices.Sorted(maps.Keys(servers)) {
		out = append(out, m.parseServer(name, servers[name]))
	}
	return out, nil
}

// parseServer reads one server of an MCP file; what the app cannot use is
// said in its Reason.
func (m *Manager) parseServer(name string, raw json.RawMessage) domain.MCPFileServer {
	s := domain.MCPFileServer{Name: name, Args: []string{}, Env: []string{}, Headers: []string{}}
	s.Reason = m.readServer(&s, raw)
	b, _ := json.Marshal(s) // the hash is still empty
	sum := sha256.Sum256(b)
	s.Hash = hex.EncodeToString(sum[:])
	return s
}

// readServer fills s from raw and returns why the app cannot use it, or "".
func (m *Manager) readServer(s *domain.MCPFileServer, raw json.RawMessage) string {
	var f map[string]json.RawMessage
	if json.Unmarshal(raw, &f) != nil || f == nil {
		return "it is not a JSON object"
	}
	bad := ""
	field := func(key, want string, dst any) {
		if v, ok := f[key]; ok && json.Unmarshal(v, dst) != nil && bad == "" {
			bad = fmt.Sprintf("its %s is not %s", key, want)
		}
	}
	names := func(key string) []string {
		vals := map[string]json.RawMessage{}
		field(key, "a JSON object", &vals)
		return slices.Sorted(maps.Keys(vals))
	}
	var transport string
	field("type", "a text", &transport)
	field("command", "a text", &s.Command)
	field("args", "a list of texts", &s.Args)
	field("url", "a text", &s.URL)
	s.URL = strings.TrimSpace(s.URL)
	if s.Args == nil {
		s.Args = []string{}
	}
	s.Env = append(s.Env, names("env")...)
	for _, h := range names("headers") {
		// The app sets the reserved ones itself.
		if h = http.CanonicalHeaderKey(h); !slices.Contains(reservedHeaders, strings.ToLower(h)) && !slices.Contains(s.Headers, h) {
			s.Headers = append(s.Headers, h)
		}
	}
	switch {
	case bad != "":
		return bad
	case transport == "stdio" || (transport == "" && s.Command != ""):
		s.Transport, s.URL, s.Headers = domain.MCPTransportCommand, "", []string{}
	case transport == "http" || transport == "streamable-http" || (transport == "" && s.URL != ""):
		s.Transport, s.Command, s.Args, s.Env = domain.MCPTransportHTTP, "", []string{}, []string{}
	case transport == "":
		return "it has neither a command nor a url"
	default:
		return fmt.Sprintf("its transport is %q; the app can use only HTTP servers and local commands", transport)
	}
	if err := m.checkName(s.Name); err != nil {
		return reason(err)
	}
	if _, ok := f["headersHelper"]; ok {
		return "it uses a headersHelper, a command that makes its headers"
	}
	for _, v := range append([]string{s.Command, s.URL}, s.Args...) {
		if strings.Contains(v, "${") {
			return "its command, arguments or URL hold a ${VARIABLE}, which the app does not fill in; add the server in the app instead"
		}
	}
	// The checks every added server passes, with a value for every name.
	in, _ := fromFile(Input{Name: s.Name, Kind: domain.MCPRemote}, *s)
	if s.Transport == domain.MCPTransportCommand {
		in.Kind = domain.MCPCommand
	}
	empty := ""
	for _, n := range s.Env {
		in.Env = append(in.Env, Secret{Name: n, Value: &empty})
	}
	for _, n := range s.Headers {
		in.Headers = append(in.Headers, Secret{Name: n, Value: &empty})
	}
	if _, _, err := m.merge(in, domain.MCPSecrets{}); err != nil {
		return reason(err)
	}
	return ""
}

// reason is an ErrInvalid's text without its mark.
func reason(err error) string {
	return strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")
}

// fromFile returns in with everything the MCP file decides as f has it. The
// user picks the rest: the kind of a server with a URL, the values, and
// whether it drives a browser.
func fromFile(in Input, f domain.MCPFileServer) (Input, error) {
	in.Name, in.Command, in.Args, in.URL = f.Name, f.Command, f.Args, f.URL
	if f.Transport == domain.MCPTransportCommand {
		in.Kind = domain.MCPCommand
	} else if in.Kind != domain.MCPRemote && in.Kind != domain.MCPSignIn {
		return in, invalid("%s has a URL: choose a key or header, or a browser sign-in", f.Name)
	}
	return in, nil
}

// inFile returns the server called name in f, or nil.
func inFile(f store.MCPFile, name string) *domain.MCPFileServer {
	i := slices.IndexFunc(f.Servers, func(s domain.MCPFileServer) bool { return s.Name == name })
	if i < 0 {
		return nil
	}
	return &f.Servers[i]
}

// fileLock serialises reads of a project's MCP file, so each change is seen,
// and told to the user, once.
func (m *Manager) fileLock(project int64) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fileMu == nil {
		m.fileMu = map[int64]*sync.Mutex{}
	}
	l := m.fileMu[project]
	if l == nil {
		l = &sync.Mutex{}
		m.fileMu[project] = l
	}
	return l
}

// syncFile reads the project's MCP file as the app's clone has it, stores
// what it says, tells the user about each server that is new or changed and
// not approved, and returns it. A file that cannot be read keeps the servers
// of the last good read, with the error.
func (m *Manager) syncFile(ctx context.Context, p domain.Project) (store.MCPFile, error) {
	l := m.fileLock(p.ID)
	l.Lock()
	defer l.Unlock()
	old, err := m.St.MCPFile(ctx, p.ID)
	if err != nil || m.ReadFile == nil {
		return old, err
	}
	f := store.MCPFile{Servers: []domain.MCPFileServer{}}
	raw, err := m.ReadFile(ctx, p)
	if err == nil && raw != nil {
		f.Servers, err = m.parseFile(raw)
	}
	if err != nil {
		f = store.MCPFile{Servers: old.Servers, Error: err.Error()}
	}
	if old.Error == f.Error && (len(old.Servers)+len(f.Servers) == 0 || reflect.DeepEqual(old.Servers, f.Servers)) {
		return f, nil
	}
	own, err := m.St.ProjectMCPs(ctx, p.ID)
	if err != nil {
		return f, err
	}
	if err := m.St.SetMCPFile(ctx, p.ID, f); err != nil {
		return f, err
	}
	for i := range f.Servers {
		s := &f.Servers[i]
		if was := inFile(old, s.Name); was != nil && was.Hash == s.Hash {
			continue
		}
		approved := approvedOf(own, s.Name)
		if st := fileStatus(s, approved); st != FileApproved {
			m.tellChange(ctx, p, s, approved != nil)
		}
	}
	return f, nil
}

// tellChange notifies the user of a server that is new or changed in the MCP
// file. The link ends in the server's name only so that a device keeps one
// notification per server.
func (m *Manager) tellChange(ctx context.Context, p domain.Project, s *domain.MCPFileServer, approved bool) {
	if m.Notify == nil {
		return
	}
	title, body := "New MCP server in "+p.Name, "No run gets it until you approve it in Settings."
	if approved {
		title, body = "MCP server changed in "+p.Name, "Runs keep the version you approved until you approve the new one in Settings."
	}
	if s.Reason != "" {
		body = "The app cannot use it as the file has it now: " + s.Reason
	}
	m.Notify(ctx, title, s.Name+" in "+FileName+": "+body, SettingsLink(p.ID)+"/"+url.PathEscape(s.Name))
}

// SettingsLink opens the settings that hold the MCP servers of project, or
// the global ones for 0.
func SettingsLink(project int64) string {
	if project == 0 {
		return "/#/settings/runs"
	}
	return fmt.Sprintf("/#/settings/project/%d", project)
}

// fileAtStart reads the MCP file for a starting run, whose start has just
// fetched the repository, and says in the run's log when it cannot be read.
func (m *Manager) fileAtStart(ctx context.Context, project int64, logf func(string)) (store.MCPFile, error) {
	p, err := m.St.Project(ctx, project)
	if err != nil {
		return store.MCPFile{}, err
	}
	f, err := m.syncFile(ctx, p)
	if err == nil && f.Error != "" {
		logf("The repository's MCP file cannot be read, so its servers stay as last approved: " + f.Error)
	}
	return f, err
}

// FileStatus is where a server of a project's MCP file stands.
type FileStatus string

const (
	FileWaiting  FileStatus = "waiting"  // new: no run gets it before the approval
	FileApproved FileStatus = "approved" // the file has the approved version
	FileChanged  FileStatus = "changed"  // runs keep the approved version
	FileGone     FileStatus = "gone"     // approved, but no longer in the file: no run gets it
	FileUnusable FileStatus = "unusable" // new, and the app cannot use it
)

// fileStatus is where a server stands that the file has as now (nil: not at
// all), with approved what the user approved (nil: nothing).
func fileStatus(now *domain.MCPFileServer, approved *store.AddedMCP) FileStatus {
	switch {
	case approved == nil && now.Reason != "":
		return FileUnusable
	case approved == nil:
		return FileWaiting
	case now == nil:
		return FileGone
	case now.Hash == approved.File.Hash:
		return FileApproved
	}
	return FileChanged
}

// approvedOf returns the server called name approved from the MCP file.
func approvedOf(own []store.AddedMCP, name string) *store.AddedMCP {
	i := slices.IndexFunc(own, func(s store.AddedMCP) bool { return s.File != nil && s.Server.Name == name })
	if i < 0 {
		return nil
	}
	return &own[i]
}

// keepsSecrets reports whether the values saved for the approved version may
// go to the new one: a key belongs to the address it was entered for.
func keepsSecrets(approved, now domain.MCPFileServer) bool {
	return approved.Transport == now.Transport && approved.URL == now.URL
}

// FileEntry is one server of a project's MCP file, or one approved from it.
type FileEntry struct {
	Name   string     `json:"name"`
	Status FileStatus `json:"status"`
	// File is the version in the file now; nil when it is gone.
	File *domain.MCPFileServer `json:"file,omitempty"`
	// Approved is what runs get, and ApprovedFile the version of the file it
	// was approved from; nil before the first approval.
	Approved     *domain.AddedMCPServer `json:"approved,omitempty"`
	ApprovedFile *domain.MCPFileServer  `json:"approvedFile,omitempty"`
	// KeepsSecrets says that approving File keeps the saved values.
	KeepsSecrets bool `json:"keepsSecrets"`
	// Overridden: a server added in the app has this name, and runs get that.
	Overridden bool `json:"overridden"`
}

// ProjectList is what Settings shows of one project's own servers, without
// secrets.
type ProjectList struct {
	Added []domain.AddedMCPServer `json:"added"`
	File  []FileEntry             `json:"file"`
	// FileError says why the MCP file could not be read now.
	FileError string `json:"fileError,omitempty"`
	// Global names the global servers.
	Global []string `json:"global"`
}

// ListProject fetches the project's MCP file and returns the project's own
// servers and those of the file.
func (m *Manager) ListProject(ctx context.Context, project int64) (ProjectList, error) {
	l := ProjectList{Added: []domain.AddedMCPServer{}, File: []FileEntry{}, Global: []string{}}
	p, err := m.St.Project(ctx, project)
	if err != nil {
		return l, err
	}
	if m.Fetch != nil {
		if err := m.Fetch(ctx, p); err != nil {
			l.FileError = "The app could not fetch the repository, so this is " + FileName + " as it was last read: " + err.Error()
		}
	}
	f, err := m.syncFile(ctx, p)
	if err != nil {
		return l, err
	}
	if l.FileError == "" {
		l.FileError = f.Error
	}
	global, err := m.St.AddedMCPs(ctx)
	if err != nil {
		return l, err
	}
	for _, s := range global {
		l.Global = append(l.Global, s.Server.Name)
	}
	own, err := m.St.ProjectMCPs(ctx, project)
	if err != nil {
		return l, err
	}
	names := map[string]bool{}
	for _, s := range f.Servers {
		names[s.Name] = true
	}
	added := map[string]bool{}
	for _, s := range own {
		if s.File != nil {
			names[s.Server.Name] = true
			continue
		}
		added[s.Server.Name] = true
		l.Added = append(l.Added, s.Server)
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		now, approved := inFile(f, name), approvedOf(own, name)
		e := FileEntry{Name: name, Status: fileStatus(now, approved), File: now, Overridden: added[name]}
		if approved != nil {
			e.Approved, e.ApprovedFile = &approved.Server, approved.File
			e.KeepsSecrets = now != nil && keepsSecrets(*approved.File, *now)
		}
		l.File = append(l.File, e)
	}
	return l, nil
}

// Approve lets runs that start afterwards use the server called name as the
// project's MCP file has it, with the values, the kind and the browser choice
// of in. hash is the version the user saw: when the file has another one now,
// nothing is approved and the error is ErrFileChanged. A value sent without
// one keeps the saved one only while the server's address stays the same.
func (m *Manager) Approve(ctx context.Context, project int64, name, hash string, in Input) (domain.AddedMCPServer, error) {
	var none domain.AddedMCPServer
	p, err := m.St.Project(ctx, project)
	if err != nil {
		return none, err
	}
	if m.Fetch != nil {
		if err := m.Fetch(ctx, p); err != nil {
			return none, invalid("the app could not check that %s still has this version: %v", FileName, err)
		}
	}
	f, err := m.syncFile(ctx, p)
	if err != nil {
		return none, err
	}
	if f.Error != "" {
		return none, invalid("%s", f.Error)
	}
	now := inFile(f, name)
	if now == nil || now.Hash != hash {
		return none, ErrFileChanged
	}
	if now.Reason != "" {
		return none, invalid("the app cannot use %s: %s", name, now.Reason)
	}
	cur, err := m.St.ProjectMCP(ctx, project, domain.MCPFromFile, name)
	isNew := errors.Is(err, store.ErrNotFound)
	if err != nil && !isNew {
		return none, err
	}
	if in, err = fromFile(in, *now); err != nil {
		return none, err
	}
	saved := cur.Secrets
	if isNew || !keepsSecrets(*cur.File, *now) {
		saved = domain.MCPSecrets{}
	}
	srv, sec, err := m.merge(in, saved)
	if err != nil {
		return none, err
	}
	if !isNew {
		return m.replace(ctx, cur, srv, sec, now)
	}
	srv.ProjectID, srv.Source = project, domain.MCPFromFile
	out, err := m.St.CreateAddedMCP(ctx, srv, sec, now)
	if errors.Is(err, store.ErrDuplicate) {
		return out, invalid("%s was approved meanwhile; look at it again", name)
	}
	return out, err
}
