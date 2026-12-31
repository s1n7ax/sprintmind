package api

import (
	"context"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/s1n7ax/sprintmind/internal/addedmcp"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// --- MCP servers added in Settings (ADR 0017, ADR 0024) ---
//
// The same handlers serve the global servers (/api/mcp/servers), a project's
// own (/api/projects/{id}/mcp/servers) and those approved from its MCP file
// (/api/projects/{id}/mcp/file).

// mcpProject is the project a request names, 0 for the global servers.
func (s *Server) mcpProject(r *http.Request) (int64, error) {
	if r.PathValue("id") == "" {
		return 0, nil
	}
	id, err := pathID(r, "id")
	if err != nil {
		return 0, err
	}
	_, err = s.Store.Project(r.Context(), id)
	return id, err
}

// mcpRef is the added MCP server a request names.
func (s *Server) mcpRef(r *http.Request) (addedmcp.Ref, error) {
	id, err := s.mcpProject(r)
	ref := addedmcp.Ref{Project: id, Name: r.PathValue("name")}
	if id != 0 {
		ref.Source = domain.MCPFromApp
		if strings.Contains(r.Pattern, "/mcp/file/") {
			ref.Source = domain.MCPFromFile
		}
	}
	return ref, err
}

// listProjectMCP returns a project's own MCP servers and those of its MCP
// file, which it fetches first.
func (s *Server) listProjectMCP(w http.ResponseWriter, r *http.Request) error {
	id, err := s.mcpProject(r)
	if err != nil {
		return err
	}
	l, err := s.MCP.ListProject(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, l)
}

// approveMCPServer approves one version of a server in the project's MCP
// file: {hash, kind, env, headers, clientId, clientSecret, browser}. 409 when
// the file has another version by now.
func (s *Server) approveMCPServer(w http.ResponseWriter, r *http.Request) error {
	id, err := s.mcpProject(r)
	if err != nil {
		return err
	}
	var in struct {
		addedmcp.Input
		Hash string `json:"hash"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	srv, err := s.MCP.Approve(r.Context(), id, r.PathValue("name"), in.Hash, in.Input)
	if err != nil {
		return err
	}
	return ok(w, srv)
}

func (s *Server) listMCPServers(w http.ResponseWriter, r *http.Request) error {
	l, err := s.MCP.List(r.Context())
	if err != nil {
		return err
	}
	return ok(w, l)
}

func (s *Server) addMCPServer(w http.ResponseWriter, r *http.Request) error {
	project, err := s.mcpProject(r)
	if err != nil {
		return err
	}
	var in addedmcp.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	srv, err := s.MCP.Add(r.Context(), project, in)
	if err != nil {
		return err
	}
	return created(w, srv)
}

func (s *Server) updateMCPServer(w http.ResponseWriter, r *http.Request) error {
	ref, err := s.mcpRef(r)
	if err != nil {
		return err
	}
	var in addedmcp.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	srv, err := s.MCP.Update(r.Context(), ref, in)
	if err != nil {
		return err
	}
	return ok(w, srv)
}

func (s *Server) deleteMCPServer(w http.ResponseWriter, r *http.Request) error {
	ref, err := s.mcpRef(r)
	if err != nil {
		return err
	}
	if err := s.MCP.Remove(r.Context(), ref); err != nil {
		return err
	}
	return ok(w, map[string]bool{"deleted": true})
}

// appOrigin is the address the user opened the app at: the browser's
// Origin header, else the request's own host.
func appOrigin(r *http.Request) string {
	if o := r.Header.Get("Origin"); o != "" && o != "null" {
		return o
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// signInMCPServer starts a sign-in server's browser sign-in and returns the
// provider's URL for the app to open, plus the redirect URL it registered.
func (s *Server) signInMCPServer(w http.ResponseWriter, r *http.Request) error {
	ref, err := s.mcpRef(r)
	if err != nil {
		return err
	}
	origin := appOrigin(r)
	u, err := s.MCP.StartSignIn(r.Context(), ref, origin)
	if err != nil {
		return err
	}
	return ok(w, map[string]string{"url": u, "redirectUrl": addedmcp.RedirectURL(origin)})
}

// mcpOAuthCallback is where the provider sends the browser back after the
// sign-in. It needs no session (the provider's redirect carries no
// SameSite=Strict cookie); the OAuth state of a sign-in the app started is
// the credential. It goes on to the settings that hold the server.
func (s *Server) mcpOAuthCallback(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	ref, err := s.MCP.Callback(ctx, r.URL.Query())
	back := addedmcp.SettingsLink(ref.Project)
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`<!doctype html><meta name="viewport" content="width=device-width"><title>Sign-in failed</title>` +
			`<p>` + html.EscapeString(err.Error()) + `</p><p><a href="` + back + `">Back to Settings</a></p>`))
		return nil
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
	return nil
}
