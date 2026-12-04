package outlet

import (
	"context"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lawnect/meerkat/internal/control"
)

// toolCalls records which tools a test called, so one test can check that
// every tool of the access and security files was.
type toolCalls map[string]bool

// must calls tool with the write key and fails the test unless it succeeds.
func (c toolCalls) must(t *testing.T, m mcpFixture, tool string, args map[string]any) string {
	t.Helper()
	c[tool] = true
	return m.mustCall(t, tool, args)
}

// fails calls tool and expects an error whose text names code.
func (c toolCalls) fails(t *testing.T, m mcpFixture, tool string, args map[string]any, code string) {
	t.Helper()
	c[tool] = true
	if text, isError := m.call(t, tool, args); !isError || !strings.Contains(text, code) {
		t.Errorf("%s(%v) = %q (isError %v), want an error with %q", tool, args, text, isError, code)
	}
}

func body(v any) map[string]any { return map[string]any{"body": v} }

func TestMCPAccessAndSecurityTools(t *testing.T) {
	calls := toolCalls{}

	t.Run("rate limits", func(t *testing.T) {
		m := newMCPFixture(t)
		var settings control.RateLimitSettings
		decodeTool(t, calls.must(t, m, "get_rate_limits", nil), &settings)
		if !settings.Enabled || settings.PerIP.RPS != 300 || len(settings.Endpoints) != 1 || settings.Endpoints[0].Host != m.host || settings.Endpoints[0].PathPrefix != "/api/v1/session" {
			t.Fatalf("defaults = %+v", settings)
		}
		settings.PerIP = control.Limit{RPS: 600, Burst: 2000}
		settings.Endpoints = append(settings.Endpoints, control.EndpointLimit{Host: "app.example.com", PathPrefix: "/login", RPS: 5, Burst: 10, Per: control.RateEndpointIP})
		var saved control.RateLimitSettings
		decodeTool(t, calls.must(t, m, "update_rate_limits", body(settings)), &saved)
		if saved.PerIP.RPS != 600 || len(saved.Endpoints) != 2 {
			t.Fatalf("saved = %+v", saved)
		}
		var again control.RateLimitSettings
		decodeTool(t, calls.must(t, m, "get_rate_limits", nil), &again)
		if !reflect.DeepEqual(again, saved) {
			t.Errorf("get after update = %+v, want %+v", again, saved)
		}
		// What reaches the admin console stays with the console.
		for name, change := range map[string]func(s *control.RateLimitSettings){
			"lower per_ip":   func(s *control.RateLimitSettings) { s.PerIP = control.Limit{RPS: 1, Burst: 1} },
			"lower burst":    func(s *control.RateLimitSettings) { s.PerSubnet.Burst-- },
			"per_address on": func(s *control.RateLimitSettings) { s.PerAddress = control.Limit{RPS: 10, Burst: 10} },
			"off":            func(s *control.RateLimitSettings) { s.Enabled = false },
			"rule for every host": func(s *control.RateLimitSettings) {
				s.Endpoints = append(s.Endpoints, control.EndpointLimit{Host: "*", PathPrefix: "/", RPS: 1, Burst: 1, Per: control.RateEndpointIP})
			},
			"rule for the console": func(s *control.RateLimitSettings) {
				s.Endpoints = append(s.Endpoints, control.EndpointLimit{Host: m.host, PathPrefix: "/api/v1/mcp", RPS: 1, Burst: 1, Per: control.RateEndpointTotal})
			},
			"login rule dropped": func(s *control.RateLimitSettings) { s.Endpoints = s.Endpoints[1:] },
			"login rule raised":  func(s *control.RateLimitSettings) { s.Endpoints[0].RPS, s.Endpoints[0].Burst = 1000, 1000 },
		} {
			changed := saved
			changed.Endpoints = slices.Clone(saved.Endpoints)
			change(&changed)
			if text, isError := m.call(t, "update_rate_limits", body(changed)); !isError || !strings.Contains(text, "mcp_console_limits") {
				t.Errorf("%s: %q", name, text)
			}
		}
		// Turning a bucket off or raising it is fine.
		settings = saved
		settings.PerSubnet = control.Limit{}
		calls.must(t, m, "update_rate_limits", body(settings))
		settings.PerIP = control.Limit{RPS: 50, Burst: 10}
		calls.fails(t, m, "update_rate_limits", body(settings), "invalid_rate_limit")
		calls.fails(t, m, "update_rate_limits", body(map[string]any{"enabled": true}), "invalid_request")
		// A bucket without both values would read as off.
		calls.fails(t, m, "update_rate_limits", body(map[string]any{"enabled": true, "per_ip": map[string]any{}, "per_subnet": saved.PerSubnet, "per_address": saved.PerAddress, "endpoints": saved.Endpoints}), "invalid_request")
	})

	t.Run("connection limits", func(t *testing.T) {
		m := newMCPFixture(t)
		var limits control.ConnectionLimits
		decodeTool(t, calls.must(t, m, "get_connection_limits", nil), &limits)
		if limits.MaxUploadMB != 100 || limits.RequestTimeoutMinutes != 60 {
			t.Fatalf("defaults = %+v", limits)
		}
		limits.MaxUploadMB = 250
		limits.Hosts = append(limits.Hosts, control.HostUpload{Host: "big.example.com", MaxUploadMB: 0})
		limits.ResponseTimeouts = append(limits.ResponseTimeouts, control.HostResponseTimeout{Host: "llm.example.com", Seconds: 300})
		limits.RequestTimeouts = append(limits.RequestTimeouts, control.HostRequestTimeout{Host: "stream.example.com", Minutes: 600})
		var saved control.ConnectionLimits
		decodeTool(t, calls.must(t, m, "update_connection_limits", body(limits)), &saved)
		var again control.ConnectionLimits
		decodeTool(t, calls.must(t, m, "get_connection_limits", nil), &again)
		if again.MaxUploadMB != 250 || !reflect.DeepEqual(again, saved) || len(again.Hosts) != 1 || again.ResponseTimeouts[0].Seconds != 300 || again.RequestTimeouts[0].Minutes != 600 {
			t.Errorf("get after update = %+v", again)
		}
		limits.IdleTimeoutSeconds = 2
		calls.fails(t, m, "update_connection_limits", body(limits), "invalid_connection_limits")
		// What reaches the admin console can be loosened, not tightened.
		limits = saved
		for name, change := range map[string]func(l *control.ConnectionLimits){
			"fewer at once per client": func(l *control.ConnectionLimits) { l.PerIPConcurrent = 1 },
			"shorter idle timeout":     func(l *control.ConnectionLimits) { l.IdleTimeoutSeconds = 5 },
			"faster minimum upload":    func(l *control.ConnectionLimits) { l.MinUploadKBPerSecond = 1000 },
		} {
			changed := limits
			change(&changed)
			if text, isError := m.call(t, "update_connection_limits", body(changed)); !isError || !strings.Contains(text, "mcp_console_limits") {
				t.Errorf("%s: %q", name, text)
			}
		}
		limits.PerIPConcurrent, limits.MinUploadKBPerSecond = 2048, 0
		calls.must(t, m, "update_connection_limits", body(limits))
		raw := map[string]any{"max_upload_mb": 1, "per_ip_concurrent": 1, "total_concurrent": 1, "idle_timeout_seconds": 30, "min_upload_kb_per_second": 1, "hosts": []any{},
			"response_timeout_seconds": 60, "response_timeouts": []any{}, "request_timeout_minutes": 60, "request_timeouts": []any{map[string]any{"host": "a.example.com"}}}
		calls.fails(t, m, "update_connection_limits", body(raw), "invalid_request")
	})

	t.Run("hsts", func(t *testing.T) {
		m := newMCPFixture(t)
		var h control.HSTS
		decodeTool(t, calls.must(t, m, "get_hsts", nil), &h)
		if !h.Enabled {
			t.Fatal("HSTS is off by default")
		}
		decodeTool(t, calls.must(t, m, "update_hsts", body(control.HSTS{Enabled: false})), &h)
		decodeTool(t, calls.must(t, m, "get_hsts", nil), &h)
		if h.Enabled || m.store.hsts.Load() {
			t.Errorf("HSTS is %+v, applied %v", h, m.store.hsts.Load())
		}
		calls.fails(t, m, "update_hsts", body(map[string]any{}), "invalid_request")
	})

	t.Run("tunnel guard", func(t *testing.T) {
		m := newMCPFixture(t)
		var view struct {
			Settings control.TunnelGuardSettings `json:"settings"`
			Stats    map[string]any              `json:"stats"`
		}
		decodeTool(t, calls.must(t, m, "get_tunnel_guard", nil), &view)
		if view.Settings.Mode != "limited" || view.Stats == nil {
			t.Fatalf("defaults = %+v", view)
		}
		view.Settings.Mode, view.Settings.Allowed = "strict", []string{"203.0.113.0/24", "198.51.100.7"}
		var saved struct {
			Settings control.TunnelGuardSettings `json:"settings"`
		}
		decodeTool(t, calls.must(t, m, "update_tunnel_guard", body(view.Settings)), &saved)
		decodeTool(t, calls.must(t, m, "get_tunnel_guard", nil), &view)
		if view.Settings.Mode != "strict" || !slices.Equal(view.Settings.Allowed, []string{"203.0.113.0/24", "198.51.100.7"}) || !reflect.DeepEqual(saved.Settings, view.Settings) {
			t.Errorf("get after update = %+v", view)
		}
		calls.fails(t, m, "update_tunnel_guard", body(control.TunnelGuardSettings{Mode: "paranoid", Allowed: []string{}}), "invalid_tunnel_guard")
		// The whole answer of the get tool is not the body: it is refused.
		calls.fails(t, m, "update_tunnel_guard", body(map[string]any{"settings": view.Settings, "stats": view.Stats}), "invalid_request")
	})

	t.Run("block rules", func(t *testing.T) {
		m := newMCPFixture(t)
		type rulesView struct {
			Rules     []control.BlockRule `json:"rules"`
			Hits      map[string]int64    `json:"hits"`
			Defaults  []control.BlockRule `json:"defaults"`
			Addresses []string            `json:"addresses"`
		}
		var view rulesView
		decodeTool(t, calls.must(t, m, "get_block_rules", nil), &view)
		if len(view.Rules) != 4 || view.Rules[0].ID != control.HoneypotRuleID || !view.Rules[0].Ban || len(view.Defaults) != 4 || view.Hits == nil {
			t.Fatalf("defaults = %+v", view)
		}
		added := control.BlockRule{Name: "Private", Enabled: true, Hosts: []string{"app.example.com", "*.internal.example.com"},
			Conditions: []control.BlockCondition{{Operator: control.BlockStartsWith, Value: "/private/"}, {Operator: control.BlockMatches, Value: `\.bak$`}}}
		rules := append(slices.Clone(view.Rules), added)
		var saved rulesView
		decodeTool(t, calls.must(t, m, "update_block_rules", body(map[string]any{"rules": rules})), &saved)
		if len(saved.Rules) != 5 || saved.Rules[4].ID == "" || saved.Rules[4].Name != "Private" {
			t.Fatalf("saved = %+v", saved.Rules)
		}
		decodeTool(t, calls.must(t, m, "get_block_rules", nil), &view)
		if len(view.Rules) != 5 || !reflect.DeepEqual(view.Rules, saved.Rules) {
			t.Errorf("get after update = %+v", view.Rules)
		}
		// Dropping a rule deletes it: the list is the whole setting.
		decodeTool(t, calls.must(t, m, "update_block_rules", body(map[string]any{"rules": saved.Rules[:4]})), &saved)
		if len(saved.Rules) != 4 {
			t.Errorf("after dropping a rule: %d rules", len(saved.Rules))
		}
		calls.fails(t, m, "update_block_rules", body(map[string]any{"rules": []any{map[string]any{"name": "x", "conditions": []any{map[string]any{"operator": "like", "value": "/x"}}}}}), "invalid_block_rules")
		// What get_block_rules returned, as is, has fields the update refuses.
		calls.fails(t, m, "update_block_rules", body(map[string]any{"rules": saved.Rules, "hits": saved.Hits, "defaults": saved.Defaults, "addresses": saved.Addresses}), "invalid_request")
	})

	t.Run("client bans", func(t *testing.T) {
		m := newMCPFixture(t)
		type bansView struct {
			Settings control.ClientBanSettings `json:"settings"`
			Total    int                       `json:"total"`
			Bans     []struct {
				Client string `json:"client"`
				Rule   string `json:"rule"`
				Host   string `json:"host"`
				Path   string `json:"path"`
			} `json:"bans"`
		}
		var view bansView
		decodeTool(t, calls.must(t, m, "list_client_bans", nil), &view)
		if view.Settings.Minutes != 60 || view.Total != 0 {
			t.Fatalf("defaults = %+v", view)
		}
		decodeTool(t, calls.must(t, m, "update_client_ban_settings", body(control.ClientBanSettings{Minutes: 30, Exempt: []string{"203.0.113.5/32", "198.51.100.0/24"}})), &view)
		if view.Settings.Minutes != 30 || !slices.Equal(view.Settings.Exempt, []string{"203.0.113.5", "198.51.100.0/24"}) {
			t.Errorf("saved = %+v", view.Settings)
		}
		// Bans are made by block rules with ban; two are made here directly.
		now := m.clock.now()
		for i, host := range []string{"app.example.com", "other.example.com"} {
			ip := netip.MustParsePrefix([]string{"192.0.2.7/32", "2001:db8:0:9::/64"}[i])
			m.store.bans.add(ip, control.HoneypotRuleID, host, "/.env", now.Add(time.Duration(i)*time.Second), time.Hour)
		}
		decodeTool(t, calls.must(t, m, "list_client_bans", map[string]any{"per_page": 10}), &view)
		if view.Total != 2 || view.Bans[0].Client != "2001:db8:0:9::/64" || view.Bans[1].Client != "192.0.2.7" || view.Bans[1].Rule != "honeypot" {
			t.Fatalf("bans = %+v", view)
		}
		decodeTool(t, calls.must(t, m, "list_client_bans", map[string]any{"q": "other.example", "page": 1}), &view)
		if view.Total != 1 || view.Bans[0].Host != "other.example.com" {
			t.Errorf("filtered = %+v", view)
		}
		calls.fails(t, m, "list_client_bans", map[string]any{"per_page": 500}, "invalid_ban_query")
		decodeTool(t, calls.must(t, m, "release_client_bans", body(map[string]any{"client": "192.0.2.7"})), &view)
		if view.Total != 1 || view.Bans[0].Client != "2001:db8:0:9::/64" {
			t.Errorf("after releasing one = %+v", view)
		}
		calls.fails(t, m, "release_client_bans", body(map[string]any{"client": "192.0.2.7"}), "ban_not_found")
		calls.fails(t, m, "release_client_bans", body(map[string]any{}), "invalid_request")
		calls.fails(t, m, "release_client_bans", body(map[string]any{"client": "192.0.2.7", "all": true}), "invalid_request")
		decodeTool(t, calls.must(t, m, "release_client_bans", body(map[string]any{"all": true})), &view)
		if view.Total != 0 {
			t.Errorf("after releasing all = %+v", view)
		}
		calls.fails(t, m, "update_client_ban_settings", body(control.ClientBanSettings{Minutes: 0, Exempt: []string{}}), "invalid_client_bans")
	})

	t.Run("access provider", func(t *testing.T) {
		m := newMCPFixture(t)
		idp := newFakeIdP(t)
		m.store.ssoHTTP = idp.server.Client()
		text := calls.must(t, m, "get_access_provider", nil)
		var view map[string]any
		decodeTool(t, text, &view)
		if _, leaked := view["client_secret"]; leaked || view["enabled"] != false || view["client_secret_set"] != false || view["session_hours"] != float64(24) {
			t.Fatalf("defaults = %s", text)
		}
		provider := map[string]any{"enabled": true, "issuer": idp.server.URL, "client_id": "meerkat", "client_secret": "super-secret-value-1234",
			"scopes": []string{"openid", "email", "groups"}, "groups_claim": "groups", "session_hours": 8}
		text = calls.must(t, m, "update_access_provider", body(provider))
		view = nil
		decodeTool(t, text, &view)
		if strings.Contains(text, "super-secret") || view["client_secret_set"] != true || view["client_secret_hint"] != "1234" || view["enabled"] != true || view["redirect_uri"] != "https://"+m.host+accessCallbackPath {
			t.Fatalf("saved = %s", text)
		}
		// Without client_secret the stored one is kept.
		delete(provider, "client_secret")
		provider["session_hours"] = 12
		calls.must(t, m, "update_access_provider", body(provider))
		text = calls.must(t, m, "get_access_provider", nil)
		view = nil
		decodeTool(t, text, &view)
		if strings.Contains(text, "super-secret") || view["client_secret_set"] != true || view["session_hours"] != float64(12) {
			t.Errorf("after the second save = %s", text)
		}
		stored, err := m.db.AccessProvider(context.Background())
		if err != nil || stored.ClientSecret != "super-secret-value-1234" {
			t.Errorf("stored provider = %+v, %v", stored, err)
		}

		var tested map[string]string
		decodeTool(t, calls.must(t, m, "test_access_provider", body(map[string]any{"issuer": idp.server.URL})), &tested)
		if tested["authorization_endpoint"] != idp.server.URL+"/auth" {
			t.Errorf("test = %v", tested)
		}
		gone := newFakeIdP(t)
		goneURL := gone.server.URL
		gone.server.Close()
		calls.fails(t, m, "test_access_provider", body(map[string]any{"issuer": goneURL}), "provider_unreachable")
		calls.fails(t, m, "test_access_provider", body(map[string]any{"issuer": "http://idp.example.com"}), "invalid_issuer")

		calls.fails(t, m, "update_access_provider", body(map[string]any{"enabled": true, "issuer": "", "client_id": "", "scopes": []string{}, "groups_claim": "", "session_hours": 8}), "invalid_access_provider")
		// What get_access_provider returned has read-only fields: refused.
		calls.fails(t, m, "update_access_provider", body(view), "invalid_request")

		// Signing everyone out replaces the session key.
		before, err := m.db.AccessKey(context.Background(), m.clock.now())
		if err != nil {
			t.Fatal(err)
		}
		if text := calls.must(t, m, "revoke_access_sessions", nil); !strings.Contains(text, "204") {
			t.Errorf("revoke = %q", text)
		}
		if after, err := m.db.AccessKey(context.Background(), m.clock.now()); err != nil || slices.Equal(before, after) || !slices.Equal(after, *m.store.access.key.Load()) {
			t.Errorf("the session key was not replaced: %v", err)
		}
	})

	t.Run("access tokens", func(t *testing.T) {
		m := newMCPFixture(t)
		var list struct {
			Tokens    []map[string]any `json:"tokens"`
			Addresses []string         `json:"addresses"`
		}
		decodeTool(t, calls.must(t, m, "list_access_tokens", nil), &list)
		if len(list.Tokens) != 0 {
			t.Fatalf("tokens = %v", list.Tokens)
		}
		var created struct {
			Token struct {
				ID        string   `json:"id"`
				Name      string   `json:"name"`
				Hosts     []string `json:"hosts"`
				Ranges    []string `json:"ranges"`
				ExpiresAt string   `json:"expires_at"`
				LastUsed  string   `json:"last_used_at"`
			} `json:"token"`
			Value string `json:"value"`
		}
		decodeTool(t, calls.must(t, m, "create_access_token", body(map[string]any{"name": "ci", "hosts": []string{"app.example.com"}, "ranges": []string{"203.0.113.0/24", "198.51.100.7"}, "expires_days": 30})), &created)
		token := created.Token
		if token.ID == "" || !strings.HasPrefix(created.Value, token.ID+".") || token.ExpiresAt == "" || token.LastUsed != "" || !slices.Equal(token.Ranges, []string{"203.0.113.0/24", "198.51.100.7/32"}) {
			t.Fatalf("created = %+v", created)
		}
		// The value works as the header of a request the policies take.
		if stored, err := m.db.AccessTokens(context.Background()); err != nil || len(stored) != 1 || stored[0].SecretHash != control.AccessTokenHash(created.Value) {
			t.Errorf("stored = %+v, %v", stored, err)
		}
		if strings.Contains(calls.must(t, m, "list_access_tokens", nil), created.Value) {
			t.Error("the list shows a token's value")
		}
		var updated struct {
			Name   string   `json:"name"`
			Hosts  []string `json:"hosts"`
			Ranges []string `json:"ranges"`
		}
		decodeTool(t, calls.must(t, m, "update_access_token", map[string]any{"id": token.ID, "body": map[string]any{"name": "ci main", "hosts": []string{"app.example.com", "*.example.org"}, "ranges": []string{}}}), &updated)
		if updated.Name != "ci main" || len(updated.Hosts) != 2 || len(updated.Ranges) != 0 {
			t.Errorf("updated = %+v", updated)
		}
		decodeTool(t, calls.must(t, m, "list_access_tokens", nil), &list)
		if len(list.Tokens) != 1 || list.Tokens[0]["name"] != "ci main" || list.Tokens[0]["expires_at"] != token.ExpiresAt {
			t.Errorf("list = %v", list.Tokens)
		}
		calls.fails(t, m, "create_access_token", body(map[string]any{"name": "x", "hosts": []string{"app.example.com"}, "ranges": []string{}, "expires_days": 4000}), "invalid_access_token")
		calls.fails(t, m, "create_access_token", body(map[string]any{"name": "x", "hosts": []string{}, "ranges": []string{}, "expires_days": 0}), "invalid_access_token")
		calls.fails(t, m, "create_access_token", body(map[string]any{"name": "x", "hosts": []string{"app.example.com"}}), "invalid_request")
		calls.fails(t, m, "update_access_token", map[string]any{"id": "nope", "body": map[string]any{"name": "x", "hosts": []string{"app.example.com"}, "ranges": []string{}}}, "access_token_not_found")
		calls.fails(t, m, "delete_access_token", map[string]any{"id": "nope"}, "access_token_not_found")
		if text := calls.must(t, m, "delete_access_token", map[string]any{"id": token.ID}); !strings.Contains(text, "204") {
			t.Errorf("delete = %q", text)
		}
		decodeTool(t, calls.must(t, m, "list_access_tokens", nil), &list)
		if len(list.Tokens) != 0 {
			t.Errorf("after delete = %v", list.Tokens)
		}
	})

	t.Run("ip addresses", func(t *testing.T) {
		m := newMCPFixture(t)
		type book struct {
			Entries []control.IPAddress `json:"entries"`
			Tags    []ipTagUse          `json:"tags"`
			Damaged bool                `json:"damaged"`
		}
		var view book
		decodeTool(t, calls.must(t, m, "list_ip_addresses", nil), &view)
		if len(view.Entries) != 0 || view.Damaged {
			t.Fatalf("book = %+v", view)
		}
		var hq control.IPAddress
		decodeTool(t, calls.must(t, m, "create_ip_address", body(control.IPAddress{Range: "203.0.113.0/24", Note: "HQ", Tags: []string{"office"}})), &hq)
		if hq.ID == "" || hq.Range != "203.0.113.0/24" {
			t.Fatalf("created = %+v", hq)
		}
		calls.must(t, m, "create_ip_address", body(control.IPAddress{Range: "2001:db8::/48", Note: "", Tags: []string{}}))
		decodeTool(t, calls.must(t, m, "list_ip_addresses", nil), &view)
		if len(view.Entries) != 2 || len(view.Tags) != 1 || view.Tags[0].Name != "office" || view.Tags[0].Count != 1 || view.Tags[0].AdminAccess {
			t.Errorf("book = %+v", view)
		}
		var updated control.IPAddress
		decodeTool(t, calls.must(t, m, "update_ip_address", map[string]any{"id": hq.ID, "body": control.IPAddress{Range: "203.0.113.0/24", Note: "Head office", Tags: []string{"office", "vpn"}}}), &updated)
		if updated.ID != hq.ID || updated.Note != "Head office" || !slices.Equal(updated.Tags, []string{"office", "vpn"}) {
			t.Errorf("updated = %+v", updated)
		}
		calls.fails(t, m, "create_ip_address", body(control.IPAddress{Range: "203.0.113.0/24", Note: "again", Tags: []string{}}), "ip_address_taken")
		calls.fails(t, m, "create_ip_address", body(control.IPAddress{Range: "office", Note: "", Tags: []string{}}), "invalid_ip_address")
		calls.fails(t, m, "create_ip_address", body(control.IPAddress{Range: "10.0.0.1", Note: "", Tags: []string{"10.0.0.2"}}), "invalid_ip_address")
		calls.fails(t, m, "create_ip_address", body(map[string]any{"range": "10.0.0.1"}), "invalid_request")
		calls.fails(t, m, "update_ip_address", map[string]any{"id": "nope", "body": control.IPAddress{Range: "10.0.0.1", Note: "", Tags: []string{}}}, "ip_address_not_found")
		calls.fails(t, m, "delete_ip_address", map[string]any{"id": "nope"}, "ip_address_not_found")
		if text := calls.must(t, m, "delete_ip_address", map[string]any{"id": hq.ID}); !strings.Contains(text, "204") {
			t.Errorf("delete = %q", text)
		}
		decodeTool(t, calls.must(t, m, "list_ip_addresses", nil), &view)
		if len(view.Entries) != 1 || len(view.Tags) != 0 {
			t.Errorf("after delete = %+v", view)
		}
	})

	t.Run("access policies", func(t *testing.T) {
		m := newMCPFixture(t)
		hq := control.IPAddress{}
		decodeTool(t, calls.must(t, m, "create_ip_address", body(control.IPAddress{Range: "203.0.113.0/24", Note: "HQ", Tags: []string{"office"}})), &hq)
		var created struct {
			Token struct {
				ID string `json:"id"`
			} `json:"token"`
		}
		decodeTool(t, calls.must(t, m, "create_access_token", body(map[string]any{"name": "ci", "hosts": []string{"app.example.com"}, "ranges": []string{}, "expires_days": 0})), &created)

		type policiesView struct {
			Policies  []control.AccessPolicy `json:"policies"`
			Addresses []string               `json:"addresses"`
			Revision  string                 `json:"revision"`
			Damaged   bool                   `json:"damaged"`
		}
		var view policiesView
		decodeTool(t, calls.must(t, m, "get_access_policies", nil), &view)
		if len(view.Policies) != 0 || view.Revision == "" || view.Damaged {
			t.Fatalf("initial = %+v", view)
		}
		first := view.Revision
		policies := []map[string]any{
			{"name": "CI", "enabled": true, "action": "bypass", "hosts": []string{"app.example.com"}, "conditions": []map[string]any{
				{"field": "path", "operator": "starts_with", "not": false, "values": []string{"/v1/"}},
				{"field": "method", "operator": "in", "not": false, "values": []string{"GET", "POST"}},
				{"field": "token", "operator": "in", "not": false, "values": []string{created.Token.ID}},
			}},
			{"name": "Office", "enabled": true, "action": "bypass", "hosts": []string{"app.example.com"}, "conditions": []map[string]any{
				{"field": "client_ip", "operator": "in", "not": false, "values": []string{"office", "198.51.100.0/24"}},
			}},
			{"name": "Staff", "enabled": true, "action": "allow", "hosts": []string{"*.example.com"}, "conditions": []map[string]any{},
				"allowed_users": []string{"@corp.example.com"}, "allowed_groups": []string{"staff"}, "allow_admins": true},
		}
		decodeTool(t, calls.must(t, m, "update_access_policies", body(map[string]any{"policies": policies, "revision": first})), &view)
		if len(view.Policies) != 3 || view.Revision == first || view.Policies[0].ID == "" || view.Policies[0].Name != "CI" || view.Policies[2].Action != control.AccessAllow || !view.Policies[2].AllowAdmins {
			t.Fatalf("saved = %+v", view)
		}
		saved := view
		decodeTool(t, calls.must(t, m, "get_access_policies", nil), &view)
		if !reflect.DeepEqual(view, saved) || !slices.Equal(view.Policies[1].Conditions[0].Values, []string{"office", "198.51.100.0/24"}) {
			t.Errorf("get after update = %+v, want %+v", view, saved)
		}
		// The policies are in force: the tag's addresses and the token are named.
		var tokens struct {
			Tokens []struct {
				Policies []accessPolicyRef `json:"policies"`
			} `json:"tokens"`
		}
		decodeTool(t, calls.must(t, m, "list_access_tokens", nil), &tokens)
		if len(tokens.Tokens) != 1 || len(tokens.Tokens[0].Policies) != 1 || tokens.Tokens[0].Policies[0].Name != "CI" {
			t.Errorf("tokens = %+v", tokens)
		}
		var book struct {
			Tags []ipTagUse `json:"tags"`
		}
		decodeTool(t, calls.must(t, m, "list_ip_addresses", nil), &book)
		if len(book.Tags) != 1 || !slices.Equal(book.Tags[0].Policies, []string{"Office"}) {
			t.Errorf("tag use = %+v", book.Tags)
		}
		calls.fails(t, m, "delete_access_token", map[string]any{"id": created.Token.ID}, "access_token_in_use")
		calls.fails(t, m, "delete_ip_address", map[string]any{"id": hq.ID}, "ip_tag_in_use")

		// What the get tool returned goes back with a change, and a stale
		// revision is refused.
		view.Policies[2].Name = "Staff and administrators"
		decodeTool(t, calls.must(t, m, "update_access_policies", body(map[string]any{"policies": view.Policies, "revision": view.Revision})), &view)
		if view.Policies[2].Name != "Staff and administrators" || view.Policies[0].ID != saved.Policies[0].ID {
			t.Errorf("after editing a name = %+v", view.Policies)
		}
		calls.fails(t, m, "update_access_policies", body(map[string]any{"policies": policies, "revision": first}), "access_policies_changed")

		nobody := map[string]any{"name": "Nobody", "enabled": true, "action": "allow", "hosts": []string{"app.example.com"}, "conditions": []map[string]any{}}
		calls.fails(t, m, "update_access_policies", body(map[string]any{"policies": []any{nobody}}), "invalid_access_policies")
		unknownTag := map[string]any{"name": "Tag", "enabled": true, "action": "block", "hosts": []string{"app.example.com"}, "conditions": []map[string]any{{"field": "client_ip", "operator": "in", "not": false, "values": []string{"nowhere"}}}}
		calls.fails(t, m, "update_access_policies", body(map[string]any{"policies": []any{unknownTag}}), "invalid_access_policies")
		noNot := map[string]any{"name": "Block", "enabled": true, "action": "block", "hosts": []string{"app.example.com"}, "conditions": []map[string]any{{"field": "path", "operator": "equals", "values": []string{"/x"}}}}
		calls.fails(t, m, "update_access_policies", body(map[string]any{"policies": []any{noNot}}), "invalid_request")
		old := map[string]any{"name": "Old", "enabled": true, "action": "block", "hosts": []string{"app.example.com"}, "all_paths": true}
		calls.fails(t, m, "update_access_policies", body(map[string]any{"policies": []any{old}}), "access_policies_outdated")
		// Every failure above left the policies as they were.
		decodeTool(t, calls.must(t, m, "get_access_policies", nil), &view)
		if len(view.Policies) != 3 {
			t.Errorf("a refused save changed the policies: %+v", view.Policies)
		}

		// Taken out of the policies, the token and the tag can go.
		decodeTool(t, calls.must(t, m, "update_access_policies", body(map[string]any{"policies": []any{}})), &view)
		if len(view.Policies) != 0 {
			t.Errorf("emptied = %+v", view.Policies)
		}
		calls.must(t, m, "delete_access_token", map[string]any{"id": created.Token.ID})
		calls.must(t, m, "delete_ip_address", map[string]any{"id": hq.ID})
	})

	t.Run("admin access and single sign-on", func(t *testing.T) {
		m := newMCPFixture(t)
		var access control.AdminAccess
		text := calls.must(t, m, "get_admin_access", nil)
		decodeTool(t, text, &access)
		if access.Restricted || len(access.Allowed) != 0 || !strings.Contains(text, `"client":null`) {
			t.Fatalf("defaults = %s", text)
		}
		hq := control.IPAddress{}
		decodeTool(t, calls.must(t, m, "create_ip_address", body(control.IPAddress{Range: "203.0.113.0/24", Note: "HQ", Tags: []string{"office"}})), &hq)
		w := cookieRequest(m.store.Handler(), "PUT", "/api/v1/security/admin-access", m.cookie, map[string]any{"restricted": true, "allowed": []string{"198.51.100.7"}, "allowed_tags": []string{"office"}})
		if w.Code != 200 {
			t.Fatalf("limit the console: %d %s", w.Code, w.Body.String())
		}
		decodeTool(t, calls.must(t, m, "get_admin_access", nil), &access)
		if !access.Restricted || !slices.Equal(access.Allowed, []string{"198.51.100.7"}) || !slices.Equal(access.AllowedTags, []string{"office"}) {
			t.Errorf("after limiting = %+v", access)
		}
		var book struct {
			Tags []ipTagUse `json:"tags"`
		}
		decodeTool(t, calls.must(t, m, "list_ip_addresses", nil), &book)
		if len(book.Tags) != 1 || !book.Tags[0].AdminAccess {
			t.Errorf("tags = %+v", book.Tags)
		}

		var sso map[string]any
		text = calls.must(t, m, "get_admin_sso", nil)
		decodeTool(t, text, &sso)
		if sso["enabled"] != false || sso["source"] != "default" {
			t.Fatalf("defaults = %s", text)
		}
		if _, err := m.db.SetSSO(context.Background(), control.SSO{Enabled: true, Label: "Corp", Issuer: "https://login.example.com", ClientID: "meerkat", ClientSecret: "console-secret-value-9876",
			Scopes: []string{"openid", "email"}, GroupsClaim: "groups", AllowedUsers: []string{"@example.com"}, AllowedGroups: []string{}, PasswordLogin: true}, m.clock.now()); err != nil {
			t.Fatal(err)
		}
		text = calls.must(t, m, "get_admin_sso", nil)
		sso = nil
		decodeTool(t, text, &sso)
		if _, leaked := sso["client_secret"]; leaked || strings.Contains(text, "console-secret") || sso["client_secret_set"] != true || sso["client_secret_hint"] != "9876" || sso["issuer"] != "https://login.example.com" || sso["source"] != "database" {
			t.Errorf("sso = %s", text)
		}
	})

	for _, tool := range slices.Concat(mcpAccessTools(), mcpSecurityTools()) {
		if !calls[tool.Name] {
			t.Errorf("tool %s was never called", tool.Name)
		}
	}
}

// MCP must not change an address book entry whose tags the console IP limit
// uses, nor give an entry such a tag: that limit is changed in the console
// only.
func TestMCPIPAddressesSparesConsoleTags(t *testing.T) {
	m := newMCPFixture(t)
	var office, plain control.IPAddress
	decodeTool(t, m.mustCall(t, "create_ip_address", body(control.IPAddress{Range: "203.0.113.0/24", Note: "HQ", Tags: []string{"office"}})), &office)
	decodeTool(t, m.mustCall(t, "create_ip_address", body(control.IPAddress{Range: "198.51.100.0/24", Note: "lab", Tags: []string{"lab"}})), &plain)
	// From the local admin port, the limit isn't applied to the one saving.
	w := cookieRequest(m.store.Handler(), "PUT", "/api/v1/security/admin-access", m.cookie, map[string]any{"restricted": true, "allowed": []string{}, "allowed_tags": []string{"office"}})
	if w.Code != 200 {
		t.Fatalf("limit the console by tag: %d %s", w.Code, w.Body.String())
	}
	book := func() []control.IPAddress {
		t.Helper()
		var view struct {
			Entries []control.IPAddress `json:"entries"`
		}
		decodeTool(t, m.mustCall(t, "list_ip_addresses", nil), &view)
		return view.Entries
	}
	before := book()

	refused := func(name, tool string, args map[string]any) {
		t.Helper()
		text, isError := m.call(t, tool, args)
		if !isError || !strings.Contains(text, "mcp_console_tag") {
			t.Errorf("%s: %q (isError %v), want mcp_console_tag", name, text, isError)
		}
	}
	refused("create with the tag", "create_ip_address", body(control.IPAddress{Range: "192.0.2.0/24", Note: "new", Tags: []string{"office"}}))
	refused("create with the tag in other case", "create_ip_address", body(control.IPAddress{Range: "192.0.2.0/24", Note: "new", Tags: []string{"lab", "Office"}}))
	refused("update an entry that has it", "update_ip_address", map[string]any{"id": office.ID, "body": control.IPAddress{Range: "203.0.113.0/24", Note: "moved", Tags: []string{"office"}}})
	refused("update an entry to drop it", "update_ip_address", map[string]any{"id": office.ID, "body": control.IPAddress{Range: "203.0.113.0/24", Note: "HQ", Tags: []string{}}})
	refused("update an entry to add it", "update_ip_address", map[string]any{"id": plain.ID, "body": control.IPAddress{Range: "198.51.100.0/24", Note: "lab", Tags: []string{"lab", "office"}}})
	refused("delete an entry that has it", "delete_ip_address", map[string]any{"id": office.ID})
	if after := book(); !reflect.DeepEqual(before, after) {
		t.Errorf("the book changed: %+v, was %+v", after, before)
	}

	// Everything else still works.
	m.mustCall(t, "update_ip_address", map[string]any{"id": plain.ID, "body": control.IPAddress{Range: "198.51.100.0/24", Note: "lab, moved", Tags: []string{"lab", "test"}}})
	var other control.IPAddress
	decodeTool(t, m.mustCall(t, "create_ip_address", body(control.IPAddress{Range: "192.0.2.0/24", Note: "other", Tags: []string{"test"}})), &other)
	m.mustCall(t, "delete_ip_address", map[string]any{"id": other.ID})
}

// fieldsOf lists the JSON field names of a struct, sorted.
func fieldsOf(v any) []string {
	var names []string
	typ := reflect.TypeOf(v)
	for i := range typ.NumField() {
		if name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ","); name != "" && name != "-" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// propertiesAt lists the property names of the schema at path under s,
// stepping into the items of arrays.
func propertiesAt(t *testing.T, s schema, path ...string) []string {
	t.Helper()
	for _, key := range path {
		next, ok := s["properties"].(schema)[key].(schema)
		if !ok {
			t.Fatalf("no property %q in %v", key, s)
		}
		if items, ok := next["items"].(schema); ok {
			next = items
		}
		s = next
	}
	names := []string{}
	for name := range s["properties"].(schema) {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// A tool's body names exactly the fields its handler's struct decodes, so
// the schema can't drift from the code.
func TestMCPAccessAndSecuritySchemasMatchTheirStructs(t *testing.T) {
	tools := map[string]mcpTool{}
	for _, tool := range slices.Concat(mcpAccessTools(), mcpSecurityTools()) {
		tools[tool.Name] = tool
	}
	without := func(names []string, drop string) []string {
		return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == drop })
	}
	for _, c := range []struct {
		tool string
		path []string
		want []string
	}{
		{"update_access_provider", nil, fieldsOf(control.AccessProvider{})},
		{"update_access_policies", nil, []string{"policies", "revision"}},
		{"update_access_policies", []string{"policies"}, fieldsOf(control.AccessPolicy{})},
		{"update_access_policies", []string{"policies", "conditions"}, fieldsOf(control.AccessCondition{})},
		{"create_access_token", nil, append(fieldsOf(control.AccessTokenScope{}), "expires_days")},
		{"update_access_token", nil, fieldsOf(control.AccessTokenScope{})},
		{"create_ip_address", nil, without(fieldsOf(control.IPAddress{}), "id")},
		{"update_ip_address", nil, without(fieldsOf(control.IPAddress{}), "id")},
		{"update_rate_limits", nil, fieldsOf(control.RateLimitSettings{})},
		{"update_rate_limits", []string{"per_ip"}, fieldsOf(control.Limit{})},
		{"update_rate_limits", []string{"endpoints"}, fieldsOf(control.EndpointLimit{})},
		{"update_connection_limits", nil, fieldsOf(control.ConnectionLimits{})},
		{"update_connection_limits", []string{"hosts"}, fieldsOf(control.HostUpload{})},
		{"update_connection_limits", []string{"response_timeouts"}, fieldsOf(control.HostResponseTimeout{})},
		{"update_connection_limits", []string{"request_timeouts"}, fieldsOf(control.HostRequestTimeout{})},
		{"update_hsts", nil, fieldsOf(control.HSTS{})},
		{"update_tunnel_guard", nil, fieldsOf(control.TunnelGuardSettings{})},
		{"update_block_rules", nil, []string{"rules"}},
		{"update_block_rules", []string{"rules"}, fieldsOf(control.BlockRule{})},
		{"update_block_rules", []string{"rules", "conditions"}, fieldsOf(control.BlockCondition{})},
		{"update_client_ban_settings", nil, fieldsOf(control.ClientBanSettings{})},
		{"release_client_bans", nil, []string{"all", "client"}},
	} {
		tool, ok := tools[c.tool]
		if !ok {
			t.Errorf("no tool %s", c.tool)
			continue
		}
		want := slices.Clone(c.want)
		slices.Sort(want)
		if got := propertiesAt(t, tool.Body, c.path...); !slices.Equal(got, want) {
			t.Errorf("%s %v: body has %v, the code decodes %v", c.tool, c.path, got, want)
		}
	}
	for _, tool := range tools {
		checkSchema(t, tool.Name, tool.Body)
		if len(tool.Description) < 300 {
			t.Errorf("%s: a description of %d characters", tool.Name, len(tool.Description))
		}
		if tool.Method == "DELETE" && !tool.Destructive || tool.Method == "GET" && (tool.Destructive || tool.Idempotent) {
			t.Errorf("%s: annotations %v/%v don't fit %s", tool.Name, tool.Destructive, tool.Idempotent, tool.Method)
		}
	}
}

// checkSchema fails for a required property a schema doesn't have, an array
// without items, an enum without values and a property without a description.
func checkSchema(t *testing.T, name string, s schema) {
	t.Helper()
	if s == nil {
		return
	}
	if props, ok := s["properties"].(schema); ok {
		required, _ := s["required"].([]string)
		for _, r := range required {
			if _, ok := props[r]; !ok {
				t.Errorf("%s: %q is required but not a property", name, r)
			}
		}
		for key, p := range props {
			child, ok := p.(schema)
			if !ok {
				t.Errorf("%s.%s isn't a schema", name, key)
				continue
			}
			if child["description"] == nil {
				t.Errorf("%s.%s has no description", name, key)
			}
			checkSchema(t, name+"."+key, child)
		}
	}
	if s["type"] == "array" {
		items, ok := s["items"].(schema)
		if !ok {
			t.Errorf("%s: an array without items", name)
		}
		checkSchema(t, name+"[]", items)
	}
	if values, ok := s["enum"].([]string); ok && len(values) == 0 {
		t.Errorf("%s: an enum without values", name)
	}
}
