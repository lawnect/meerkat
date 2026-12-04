package outlet

import (
	"errors"
	"net/http"
	"time"

	"github.com/lawnect/meerkat/internal/control"
)

// mcpKeyView is a key as the console shows it; its value never appears
// again after it is made.
type mcpKeyView struct {
	control.MCPKey
	Expired bool `json:"expired"`
}

type mcpView struct {
	// Available says the environment makes MCP available (MEERKAT_MCP=true);
	// without it the console can't turn MCP on.
	Available bool `json:"available"`
	// Enabled is the console's switch. MCP works when both are true.
	Enabled bool `json:"enabled"`
	// Endpoint is the MCP URL on the management host, null before there is one.
	Endpoint *string      `json:"endpoint"`
	Keys     []mcpKeyView `json:"keys"`
	// Client is the address this request came from, and ClientRange what
	// "add current IP" adds (the address, or its /64 for IPv6).
	Client       *string `json:"client"`
	ClientRange  *string `json:"client_range"`
	ClientShared bool    `json:"client_shared"`
	MaxKeys      int     `json:"max_keys"`
	MaxHours     int     `json:"max_hours"`
	// Tools counts the tools a read key and a write key can call.
	Tools struct {
		Read  int `json:"read"`
		Write int `json:"write"`
	} `json:"tools"`
}

func (s *Store) mcpView(r *http.Request) (mcpView, error) {
	ctx := r.Context()
	view := mcpView{Available: s.control.MCPAvailable(), MaxKeys: control.MaxMCPKeys, MaxHours: int(control.MaxMCPKeyLifetime / time.Hour)}
	enabled, err := s.control.MCPEnabled(ctx)
	if err != nil {
		return mcpView{}, err
	}
	view.Enabled = enabled
	if outlet, err := s.control.Outlet(ctx); err == nil && outlet.AdminHostname != "" {
		endpoint := "https://" + outlet.AdminHostname + mcpPath
		view.Endpoint = &endpoint
	}
	now := s.now()
	keys, err := s.control.MCPKeys(ctx, now)
	if err != nil {
		return mcpView{}, err
	}
	view.Keys = make([]mcpKeyView, 0, len(keys))
	for _, key := range keys {
		view.Keys = append(view.Keys, mcpKeyView{MCPKey: key, Expired: key.Expired(now)})
	}
	// On the local admin port the address is the SSH tunnel's or Docker's,
	// not one an AI client would come from.
	if ip, public := requestOrigin(r); public && ip != "" {
		if addRange := clientRange(ip); addRange != "" {
			view.Client, view.ClientRange, view.ClientShared = &ip, &addRange, sharedClient(r, ip)
		}
	}
	view.Tools.Read = 1 // get_guide
	view.Tools.Write = 1
	for _, tool := range mcpCatalog() {
		view.Tools.Write++
		if !tool.write() {
			view.Tools.Read++
		}
	}
	return view, nil
}

func (s *Store) replyMCP(w http.ResponseWriter, r *http.Request, status int) {
	view, err := s.mcpView(r)
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	reply(w, status, view)
}

func (s *Store) getMCP(w http.ResponseWriter, r *http.Request) {
	if s.alertsAdmin(w, r) && ownPage(w, r) {
		s.replyMCP(w, r, 200)
	}
}

// putMCP turns MCP on or off in the console. It can only be turned on when
// the environment makes it available.
func (s *Store) putMCP(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &req, "enabled") {
		return
	}
	if req.Enabled && !s.control.MCPAvailable() {
		fail(w, r, 409, "mcp_unavailable")
		return
	}
	if err := s.control.SetMCPEnabled(r.Context(), req.Enabled, s.now()); err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	s.audited(r, "mcp.update", "mcp", "mcp", map[string]any{"enabled": req.Enabled})
	s.replyMCP(w, r, 200)
}

// createMCPKey issues a key for the administrator of the session and
// answers with its value, the only time it is shown.
func (s *Store) createMCPKey(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	var req struct {
		Name   string   `json:"name"`
		Access string   `json:"access"`
		Ranges []string `json:"ranges"`
		Hours  int      `json:"hours"`
	}
	if !decode(w, r, &req, "name", "access", "ranges", "hours") {
		return
	}
	// A key acts for an administrator; the bootstrap token is nobody.
	if _, ok := s.sessionAdmin(r); !ok {
		fail(w, r, 403, "admin_session_required")
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		fail(w, r, 403, "admin_session_required")
		return
	}
	if !s.control.MCPAvailable() {
		fail(w, r, 409, "mcp_unavailable")
		return
	}
	enabled, err := s.control.MCPEnabled(r.Context())
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	if !enabled {
		fail(w, r, 409, "mcp_disabled")
		return
	}
	if req.Hours < 1 || req.Hours > int(control.MaxMCPKeyLifetime/time.Hour) {
		fail(w, r, 400, "invalid_mcp_key")
		return
	}
	// The session is checked again as the key is stored: the cache above may
	// still hold one that was just ended.
	key, value, err := s.control.CreateMCPKey(r.Context(), cookie.Value, control.MCPKeySpec{Name: req.Name, Access: req.Access, Ranges: req.Ranges, Lifetime: time.Duration(req.Hours) * time.Hour}, s.now())
	switch {
	case errors.Is(err, control.ErrInvalidMCPKey):
		fail(w, r, 400, "invalid_mcp_key")
		return
	case errors.Is(err, control.ErrTooManyMCPKeys):
		fail(w, r, 409, "too_many_mcp_keys")
		return
	case errors.Is(err, control.ErrInvalidCredentials):
		s.sessions.drop(cookie.Value)
		fail(w, r, 401, "invalid_admin_session")
		return
	case err != nil:
		fail(w, r, 503, "persistence_failed")
		return
	}
	s.audited(r, "mcp.key_create", "mcp_key", key.ID, map[string]any{"name": key.Name, "access": key.Access, "ranges": key.Ranges, "expires_at": key.ExpiresAt})
	reply(w, 201, map[string]any{"key": mcpKeyView{MCPKey: key}, "value": value})
}

// deleteMCPKey deletes a key, which stops working at once. It works whether
// or not MCP is available, so keys can always be cleaned up.
func (s *Store) deleteMCPKey(w http.ResponseWriter, r *http.Request) {
	if !s.alertsAdmin(w, r) {
		return
	}
	key, err := s.control.DeleteMCPKey(r.Context(), r.PathValue("id"))
	if errors.Is(err, control.ErrMCPKeyNotFound) {
		fail(w, r, 404, "mcp_key_not_found")
		return
	}
	if err != nil {
		fail(w, r, 503, "persistence_failed")
		return
	}
	s.audited(r, "mcp.key_delete", "mcp_key", key.ID, map[string]any{"name": key.Name})
	w.WriteHeader(http.StatusNoContent)
}
