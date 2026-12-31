package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// mcpConfig is the part of an added MCP server Settings shows.
type mcpConfig struct {
	Command  string   `json:"command,omitempty"`
	Args     []string `json:"args,omitempty"`
	URL      string   `json:"url,omitempty"`
	ClientID string   `json:"clientId,omitempty"`
	Browser  bool     `json:"browser,omitempty"`
}

// AddedMCP is an added MCP server with its secrets, for the app only.
type AddedMCP struct {
	Server  domain.AddedMCPServer
	Secrets domain.MCPSecrets
	// OAuth is nil until a sign-in server is signed in.
	OAuth *domain.MCPOAuth
	// File is the version approved from the project's MCP file; nil for a
	// server added in the app.
	File *domain.MCPFileServer
}

type scanner interface{ Scan(...any) error }

const mcpCols = `name, kind, config, secrets, oauth, sign_in_error, version, created_at, updated_at`

func scanGlobalMCP(r scanner) (AddedMCP, error) { return scanAddedMCP(r) }

const projectMCPCols = mcpCols + `, id, project_id, source, file_version`

func scanProjectMCP(r scanner) (AddedMCP, error) {
	var id, projectID int64
	var src domain.MCPSource
	var file string
	a, err := scanAddedMCP(r, &id, &projectID, &src, &file)
	if err != nil {
		return a, err
	}
	a.Server.ID, a.Server.ProjectID, a.Server.Source = id, projectID, src
	if file != "" {
		a.File = &domain.MCPFileServer{}
		if err := json.Unmarshal([]byte(file), a.File); err != nil {
			return a, fmt.Errorf("mcp server %s approved version: %w", a.Server.Name, err)
		}
	}
	return a, nil
}

func fileVersionJSON(f *domain.MCPFileServer) (string, error) {
	if f == nil {
		return "", nil
	}
	b, err := json.Marshal(f)
	return string(b), err
}

// scanAddedMCP reads the columns mcpCols, and those after them into more.
func scanAddedMCP(r scanner, more ...any) (AddedMCP, error) {
	var a AddedMCP
	var cfgJSON, secJSON, oauthJSON string
	s := &a.Server
	if err := r.Scan(append([]any{&s.Name, &s.Kind, &cfgJSON, &secJSON, &oauthJSON, &s.SignInError, &s.Version, &s.CreatedAt, &s.UpdatedAt}, more...)...); err != nil {
		return a, err
	}
	var c mcpConfig
	if err := json.Unmarshal([]byte(cfgJSON), &c); err != nil {
		return a, fmt.Errorf("mcp server %s config: %w", s.Name, err)
	}
	if err := json.Unmarshal([]byte(secJSON), &a.Secrets); err != nil {
		return a, fmt.Errorf("mcp server %s secrets: %w", s.Name, err)
	}
	if oauthJSON != "" {
		a.OAuth = &domain.MCPOAuth{}
		if err := json.Unmarshal([]byte(oauthJSON), a.OAuth); err != nil {
			return a, fmt.Errorf("mcp server %s sign-in: %w", s.Name, err)
		}
	}
	s.Command, s.Args, s.URL, s.ClientID, s.Browser = c.Command, c.Args, c.URL, c.ClientID, c.Browser
	if s.Args == nil {
		s.Args = []string{}
	}
	s.Env, s.Headers = secretNames(a.Secrets.Env), secretNames(a.Secrets.Headers)
	s.ClientSecretSet = a.Secrets.ClientSecret != ""
	if s.Kind == domain.MCPSignIn {
		s.SignIn = signInStatus(a.OAuth, s.SignInError, now())
	}
	return a, nil
}

// secretNames lists the names in vals. It is never nil: the API promises a
// list, and nil would be null there.
func secretNames(vals map[string]string) []string {
	names := slices.AppendSeq([]string{}, maps.Keys(vals))
	slices.Sort(names)
	return names
}

// signInStatus is where a sign-in server's login stands at t: expired
// when the last refresh failed, or the access token ran out with no
// refresh token to renew it.
func signInStatus(o *domain.MCPOAuth, signInError string, t time.Time) domain.MCPSignInStatus {
	switch {
	case o == nil || o.AccessToken == "":
		if signInError != "" {
			return domain.MCPSignInExpired
		}
		return domain.MCPNeedsSignIn
	case signInError != "":
		return domain.MCPSignInExpired
	case !o.Expiry.IsZero() && t.After(o.Expiry) && o.RefreshToken == "":
		return domain.MCPSignInExpired
	}
	return domain.MCPSignedIn
}

func mcpJSON(s domain.AddedMCPServer, sec domain.MCPSecrets) (cfg, secrets string, err error) {
	c, err := json.Marshal(mcpConfig{Command: s.Command, Args: s.Args, URL: s.URL, ClientID: s.ClientID, Browser: s.Browser})
	if err != nil {
		return "", "", err
	}
	x, err := json.Marshal(sec)
	if err != nil {
		return "", "", err
	}
	return string(c), string(x), nil
}

// mcpWhere is the table holding the server k names, and the condition (with
// its argument) that picks its row.
func mcpWhere(k domain.MCPKey) (table, cond string, arg any) {
	if k.ID != 0 {
		return "project_mcp_servers", "id = ?", k.ID
	}
	return "mcp_servers", "name = ?", k.Name
}

// AddedMCPs lists the global MCP servers by name, with their secrets.
func (s *Store) AddedMCPs(ctx context.Context) ([]AddedMCP, error) {
	return s.queryMCPs(ctx, scanGlobalMCP, `SELECT `+mcpCols+` FROM mcp_servers ORDER BY name`)
}

// ProjectMCPs lists a project's own MCP servers by name, with their secrets:
// those added in the app and the approved ones of its MCP file.
func (s *Store) ProjectMCPs(ctx context.Context, projectID int64) ([]AddedMCP, error) {
	return s.queryMCPs(ctx, scanProjectMCP, `SELECT `+projectMCPCols+` FROM project_mcp_servers WHERE project_id = ? ORDER BY name, source`, projectID)
}

func (s *Store) queryMCPs(ctx context.Context, scan func(scanner) (AddedMCP, error), q string, args ...any) ([]AddedMCP, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list mcp servers: %w", err)
	}
	defer rows.Close()
	out := []AddedMCP{}
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AddedMCP returns one added MCP server with its secrets.
func (s *Store) AddedMCP(ctx context.Context, k domain.MCPKey) (AddedMCP, error) {
	table, cond, arg := mcpWhere(k)
	cols, scan := mcpCols, scanGlobalMCP
	if k.ID != 0 {
		cols, scan = projectMCPCols, scanProjectMCP
	}
	a, err := scan(s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM `+table+` WHERE `+cond, arg))
	if err != nil {
		return a, notFound(err, "mcp server")
	}
	return a, nil
}

// ProjectMCP returns a project's own MCP server by its name.
func (s *Store) ProjectMCP(ctx context.Context, projectID int64, src domain.MCPSource, name string) (AddedMCP, error) {
	a, err := scanProjectMCP(s.db.QueryRowContext(ctx, `SELECT `+projectMCPCols+` FROM project_mcp_servers
		WHERE project_id = ? AND source = ? AND name = ?`, projectID, src, name))
	if err != nil {
		return a, notFound(err, "mcp server")
	}
	return a, nil
}

// CreateAddedMCP stores a new added MCP server: a global one, or with
// srv.ProjectID set a project's from srv.Source. file is the version approved
// from the project's MCP file, nil for a server added in the app.
// ErrDuplicate when the name is taken there.
func (s *Store) CreateAddedMCP(ctx context.Context, srv domain.AddedMCPServer, sec domain.MCPSecrets, file *domain.MCPFileServer) (domain.AddedMCPServer, error) {
	cfg, secrets, err := mcpJSON(srv, sec)
	if err != nil {
		return srv, err
	}
	version, err := fileVersionJSON(file)
	if err != nil {
		return srv, err
	}
	t := now()
	var res sql.Result
	if srv.ProjectID != 0 {
		res, err = s.db.ExecContext(ctx, `INSERT INTO project_mcp_servers(project_id, source, name, kind, config, secrets, file_version, version, created_at, updated_at)
			VALUES(?,?,?,?,?,?,?,1,?,?) ON CONFLICT(project_id, source, name) DO NOTHING`, srv.ProjectID, srv.Source, srv.Name, srv.Kind, cfg, secrets, version, t, t)
	} else {
		res, err = s.db.ExecContext(ctx, `INSERT INTO mcp_servers(name, kind, config, secrets, version, created_at, updated_at)
			VALUES(?,?,?,?,1,?,?) ON CONFLICT(name) DO NOTHING`, srv.Name, srv.Kind, cfg, secrets, t, t)
	}
	if err != nil {
		return srv, fmt.Errorf("create mcp server: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return srv, fmt.Errorf("mcp server %q: %w", srv.Name, ErrDuplicate)
	}
	if srv.ProjectID != 0 {
		if srv.ID, err = res.LastInsertId(); err != nil {
			return srv, fmt.Errorf("create mcp server: %w", err)
		}
	}
	a, err := s.AddedMCP(ctx, srv.Key())
	return a.Server, err
}

// UpdateAddedMCP replaces the settings and secrets of the added MCP server
// srv.Key() names and raises its version; clearSignIn drops its OAuth login
// too. A file version replaces the approved one; nil keeps it.
func (s *Store) UpdateAddedMCP(ctx context.Context, srv domain.AddedMCPServer, sec domain.MCPSecrets, file *domain.MCPFileServer, clearSignIn bool) (domain.AddedMCPServer, error) {
	cfg, secrets, err := mcpJSON(srv, sec)
	if err != nil {
		return srv, err
	}
	table, cond, arg := mcpWhere(srv.Key())
	set, args := `kind=?, config=?, secrets=?, version=version+1, updated_at=?`, []any{srv.Kind, cfg, secrets, now()}
	if clearSignIn {
		set += `, oauth='', sign_in_error=''`
	}
	if file != nil {
		version, err := fileVersionJSON(file)
		if err != nil {
			return srv, err
		}
		set, args = set+`, file_version=?`, append(args, version)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE `+table+` SET `+set+` WHERE `+cond, append(args, arg)...)
	if err != nil {
		return srv, fmt.Errorf("update mcp server: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return srv, fmt.Errorf("mcp server %q: %w", srv.Name, ErrNotFound)
	}
	a, err := s.AddedMCP(ctx, srv.Key())
	return a.Server, err
}

// SetMCPSignIn stores a sign-in server's OAuth state and the reason its
// last sign-in or refresh failed (empty when it worked), only while the
// server is still at version: an edit in between wins. It reports whether
// it stored them.
func (s *Store) SetMCPSignIn(ctx context.Context, k domain.MCPKey, version int64, o *domain.MCPOAuth, signInError string) (bool, error) {
	oauth := ""
	if o != nil {
		b, err := json.Marshal(o)
		if err != nil {
			return false, err
		}
		oauth = string(b)
	}
	table, cond, arg := mcpWhere(k)
	res, err := s.db.ExecContext(ctx, `UPDATE `+table+` SET oauth=?, sign_in_error=? WHERE `+cond+` AND version=?`, oauth, signInError, arg, version)
	if err != nil {
		return false, fmt.Errorf("save mcp sign-in: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetMCPSignInError records why a sign-in server's login no longer works,
// keeping its tokens, while the server is still at version.
func (s *Store) SetMCPSignInError(ctx context.Context, k domain.MCPKey, version int64, signInError string) error {
	table, cond, arg := mcpWhere(k)
	_, err := s.db.ExecContext(ctx, `UPDATE `+table+` SET sign_in_error=? WHERE `+cond+` AND version=?`, signInError, arg, version)
	if err != nil {
		return fmt.Errorf("save mcp sign-in error: %w", err)
	}
	return nil
}

// DeleteAddedMCP removes an added MCP server.
func (s *Store) DeleteAddedMCP(ctx context.Context, k domain.MCPKey) error {
	table, cond, arg := mcpWhere(k)
	res, err := s.db.ExecContext(ctx, `DELETE FROM `+table+` WHERE `+cond, arg)
	if err != nil {
		return fmt.Errorf("delete mcp server: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("mcp server %q: %w", k.Name, ErrNotFound)
	}
	return nil
}

// MCPFile is what a project's MCP file said when it was last read.
type MCPFile struct {
	Servers []domain.MCPFileServer
	// Error says why the last read failed; Servers are then those of the
	// last read that worked.
	Error string
}

// MCPFile returns what the project's MCP file said when it was last read;
// empty when it never was.
func (s *Store) MCPFile(ctx context.Context, projectID int64) (MCPFile, error) {
	var f MCPFile
	var servers string
	err := s.db.QueryRowContext(ctx, `SELECT servers, error FROM project_mcp_files WHERE project_id = ?`, projectID).Scan(&servers, &f.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("read the mcp file's servers: %w", err)
	}
	if err := json.Unmarshal([]byte(servers), &f.Servers); err != nil {
		return f, fmt.Errorf("read the mcp file's servers: %w", err)
	}
	return f, nil
}

// SetMCPFile stores what the project's MCP file says now.
func (s *Store) SetMCPFile(ctx context.Context, projectID int64, f MCPFile) error {
	servers := f.Servers
	if servers == nil {
		servers = []domain.MCPFileServer{}
	}
	b, err := json.Marshal(servers)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO project_mcp_files(project_id, servers, error) VALUES(?,?,?)
		ON CONFLICT(project_id) DO UPDATE SET servers=excluded.servers, error=excluded.error`, projectID, string(b), f.Error)
	if err != nil {
		return fmt.Errorf("save the mcp file's servers: %w", err)
	}
	return nil
}
