package outlet

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lawnect/meerkat/internal/control"
)

// mcpFixture is an Outlet with MCP available, an administrator signed in on
// the local port, and two keys for the test client's address (httptest's
// 192.0.2.1): one that writes and one that reads.
type mcpFixture struct {
	alertFixture
	cookie  *http.Cookie
	key     string
	readKey string
}

func newMCPFixture(t *testing.T) mcpFixture {
	t.Helper()
	a := newAlertFixture(t)
	a.db.SetDefaults(control.Defaults{MCP: true})
	m := mcpFixture{alertFixture: a, cookie: a.adminSession(t)}
	m.key = m.issueKey(t, control.MCPWrite, []string{"192.0.2.0/24"}, 24)
	m.readKey = m.issueKey(t, control.MCPRead, []string{"192.0.2.1"}, 1)
	return m
}

func (m mcpFixture) issueKey(t *testing.T, access string, ranges []string, hours int) string {
	t.Helper()
	w := cookieRequest(m.store.Handler(), "POST", "/api/v1/mcp/keys", m.cookie, map[string]any{"name": "test " + access, "access": access, "ranges": ranges, "hours": hours})
	var created struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || w.Code != 201 || created.Value == "" {
		t.Fatalf("issue key: %d %s", w.Code, w.Body.String())
	}
	return created.Value
}

// post sends one raw message to /mcp on the local admin port.
func (m mcpFixture) post(key, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", mcpPath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	m.store.Handler().ServeHTTP(w, r)
	return w
}

type rpcReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// rpc sends a JSON-RPC request with key and decodes the answer.
func (m mcpFixture) rpc(t *testing.T, key, method string, params any) rpcReply {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	w := m.post(key, string(raw))
	var reply rpcReply
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
	}
	return reply
}

type toolResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// callWith calls a tool with key and returns its text and whether it is an
// error.
func (m mcpFixture) callWith(t *testing.T, key, tool string, args map[string]any) (string, bool) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	reply := m.rpc(t, key, "tools/call", map[string]any{"name": tool, "arguments": args})
	if reply.Error != nil {
		t.Fatalf("%s: JSON-RPC error %d %s", tool, reply.Error.Code, reply.Error.Message)
	}
	var result toolResult
	if err := json.Unmarshal(reply.Result, &result); err != nil || len(result.Content) != 1 {
		t.Fatalf("%s: result %s", tool, reply.Result)
	}
	return result.Content[0].Text, result.IsError
}

// call calls a tool with the write key.
func (m mcpFixture) call(t *testing.T, tool string, args map[string]any) (string, bool) {
	t.Helper()
	return m.callWith(t, m.key, tool, args)
}

// mustCall calls a tool with the write key and fails the test unless it
// succeeds; it returns the tool's text.
func (m mcpFixture) mustCall(t *testing.T, tool string, args map[string]any) string {
	t.Helper()
	text, isError := m.call(t, tool, args)
	if isError {
		t.Fatalf("%s(%v) failed: %s", tool, args, text)
	}
	return text
}

// decodeTool decodes a tool's JSON text into v.
func decodeTool(t *testing.T, text string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), v); err != nil {
		t.Fatalf("tool answer %q: %v", text, err)
	}
}

func TestMCPCatalogMatchesTheRoutes(t *testing.T) {
	tools := mcpCatalog()
	if err := checkMCPCatalog(tools); err != nil {
		t.Fatal(err)
	}
	f := setup(t)
	store, _ := controlStore(t, f)
	mux := store.apiMux()
	for _, tool := range tools {
		path := tool.Path
		for _, p := range tool.Params {
			if p.In == "path" {
				path = strings.Replace(path, "{"+p.Name+"}", "x", 1)
			}
		}
		r := httptest.NewRequest(tool.Method, path, nil)
		if _, pattern := mux.Handler(r); pattern != tool.route() {
			t.Errorf("tool %s: %s reaches %q, not %q", tool.Name, path, pattern, tool.route())
		}
	}
	for _, route := range mcpExcluded {
		method, path, _ := strings.Cut(route, " ")
		r := httptest.NewRequest(method, strings.ReplaceAll(path, "{id}", "x"), nil)
		if _, pattern := mux.Handler(r); pattern != route {
			t.Errorf("excluded route %q isn't registered (found %q): keep the list current", route, pattern)
		}
	}
}

func TestMCPCatalogRefusesExcludedAndMalformedTools(t *testing.T) {
	good := mcpTool{Name: "get_thing", Title: "Get thing", Description: strings.Repeat("Reads the thing. ", 4), Method: "GET", Path: "/api/v1/things/{id}", Params: []mcpParam{pathParam("id", "Thing ID")}}
	if err := checkMCPCatalog([]mcpTool{good}); err != nil {
		t.Fatal(err)
	}
	excluded := good
	excluded.Name, excluded.Method, excluded.Path, excluded.Params = "set_sso", "PUT", "/api/v1/security/sso", nil
	repeated := good
	missing := good
	missing.Name, missing.Params = "get_other", nil
	for name, tools := range map[string][]mcpTool{"excluded": {excluded}, "repeated": {good, repeated}, "missing path parameter": {missing}} {
		if checkMCPCatalog(tools) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMCPEndpointIsAbsentWithoutTheEnvironment(t *testing.T) {
	m := newMCPFixture(t)
	m.db.SetDefaults(control.Defaults{})
	for _, method := range []string{"POST", "GET", "DELETE"} {
		r := httptest.NewRequest(method, mcpPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+m.key)
		w := httptest.NewRecorder()
		m.store.Handler().ServeHTTP(w, r)
		if w.Code != 404 {
			t.Errorf("%s /mcp = %d, want 404", method, w.Code)
		}
	}
	// The console can't turn it on, nor issue keys.
	if w := cookieRequest(m.store.Handler(), "PUT", "/api/v1/mcp", m.cookie, map[string]any{"enabled": true}); w.Code != 409 || errorCode(t, w) != "mcp_unavailable" {
		t.Errorf("enable = %d %s", w.Code, w.Body.String())
	}
	if w := cookieRequest(m.store.Handler(), "POST", "/api/v1/mcp/keys", m.cookie, map[string]any{"name": "k", "access": "read", "ranges": []string{"192.0.2.1"}, "hours": 1}); w.Code != 409 || errorCode(t, w) != "mcp_unavailable" {
		t.Errorf("issue = %d %s", w.Code, w.Body.String())
	}
	var view mcpView
	w := cookieRequest(m.store.Handler(), "GET", "/api/v1/mcp", m.cookie, nil)
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || view.Available || len(view.Keys) != 2 {
		t.Errorf("view = %s", w.Body.String())
	}
}

func TestMCPInitializeAndList(t *testing.T) {
	m := newMCPFixture(t)
	reply := m.rpc(t, m.key, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}})
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		Instructions    string `json:"instructions"`
		Capabilities    struct {
			Tools *struct{} `json:"tools"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(reply.Result, &init); err != nil || init.ProtocolVersion != "2025-06-18" || init.Capabilities.Tools == nil || !strings.Contains(init.Instructions, "get_guide") {
		t.Fatalf("initialize = %s", reply.Result)
	}
	reply = m.rpc(t, m.key, "initialize", map[string]any{"protocolVersion": "2099-01-01"})
	if err := json.Unmarshal(reply.Result, &init); err != nil || init.ProtocolVersion != mcpLatestVersion {
		t.Fatalf("unknown version answered %s", reply.Result)
	}
	count := func(key string) (int, map[string]bool) {
		var list struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
				Annotations struct {
					ReadOnly bool `json:"readOnlyHint"`
				} `json:"annotations"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(m.rpc(t, key, "tools/list", map[string]any{}).Result, &list); err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		readOnly := 0
		for _, tool := range list.Tools {
			names[tool.Name] = true
			if tool.Annotations.ReadOnly {
				readOnly++
			}
			if tool.InputSchema["type"] != "object" {
				t.Errorf("%s: input schema %v", tool.Name, tool.InputSchema)
			}
		}
		if key == m.readKey && readOnly != len(list.Tools) {
			t.Errorf("a read key lists tools that write")
		}
		return len(list.Tools), names
	}
	all, names := count(m.key)
	read, _ := count(m.readKey)
	if all != len(mcpCatalog())+1 || !names[mcpGuideTool] || read >= all && len(mcpCatalog()) > 0 {
		t.Errorf("listed %d tools for write, %d for read; catalog has %d", all, read, len(mcpCatalog()))
	}
	text, isError := m.call(t, mcpGuideTool, nil)
	if isError || text != mcpGuide {
		t.Errorf("guide = %q", text)
	}
	if reply := m.rpc(t, m.key, "ping", nil); reply.Error != nil || string(reply.Result) != "{}" {
		t.Errorf("ping = %+v", reply)
	}
	if reply := m.rpc(t, m.key, "prompts/list", nil); reply.Error == nil || reply.Error.Code != rpcMethodNotFound {
		t.Errorf("prompts/list = %+v", reply)
	}
}

func TestMCPTransportRules(t *testing.T) {
	m := newMCPFixture(t)
	cases := []struct {
		name   string
		key    string
		body   string
		header map[string]string
		status int
	}{
		{"notification", m.key, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil, 202},
		{"batch of a later revision", m.key, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, map[string]string{"MCP-Protocol-Version": "2025-06-18"}, 400},
		{"empty batch", m.key, `[]`, nil, 400},
		{"batch of notifications", m.key, `[{"jsonrpc":"2.0","method":"notifications/initialized"}]`, nil, 202},
		{"not JSON", m.key, `{`, nil, 400},
		{"wrong version", m.key, `{"jsonrpc":"1.0","id":1,"method":"ping"}`, nil, 400},
		{"object ID", m.key, `{"jsonrpc":"2.0","id":{},"method":"ping"}`, nil, 400},
		{"response", m.key, `{"jsonrpc":"2.0","id":1,"result":{}}`, nil, 400},
		{"protocol header", m.key, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"MCP-Protocol-Version": "2026-07-28"}, 400},
		{"known protocol header", m.key, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"MCP-Protocol-Version": "2025-11-25"}, 200},
		{"discover", m.key, `{"jsonrpc":"2.0","id":1,"method":"server/discover"}`, nil, 400},
		{"content type", m.key, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Content-Type": "text/plain"}, 415},
		{"no key", "", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil, 401},
		{"unknown key", "meerkat_mcp_" + strings.Repeat("A", 43), `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil, 401},
		{"cross-site browser", m.key, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"other origin", m.key, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Origin": "https://evil.example"}, 403},
		{"too large", m.key, `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("a", mcpMaxRequest) + `"}}`, nil, 413},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", mcpPath, strings.NewReader(c.body))
		r.Header.Set("Content-Type", "application/json")
		if c.key != "" {
			r.Header.Set("Authorization", "Bearer "+c.key)
		}
		for k, v := range c.header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		m.store.Handler().ServeHTTP(w, r)
		if w.Code != c.status {
			t.Errorf("%s: %d, want %d (%s)", c.name, w.Code, c.status, w.Body.String())
		}
	}
	r := httptest.NewRequest("GET", mcpPath, nil)
	r.Header.Set("Authorization", "Bearer "+m.key)
	w := httptest.NewRecorder()
	m.store.Handler().ServeHTTP(w, r)
	if w.Code != 405 || w.Header().Get("Allow") != "POST" {
		t.Errorf("GET = %d %v", w.Code, w.Header())
	}
}

func TestMCPKeyRefusals(t *testing.T) {
	m := newMCPFixture(t)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	// Only from its ranges.
	other := m.issueKey(t, control.MCPWrite, []string{"198.51.100.0/24"}, 1)
	if w := m.post(other, ping); w.Code != 403 || !strings.Contains(w.Body.String(), "192.0.2.1") {
		t.Errorf("other range = %d %s", w.Code, w.Body.String())
	}
	// Not after it expires.
	m.clock.t = m.clock.t.Add(time.Hour + time.Second)
	if w := m.post(m.readKey, ping); w.Code != 401 || !strings.Contains(w.Body.String(), "expired") {
		t.Errorf("expired = %d %s", w.Code, w.Body.String())
	}
	if w := m.post(m.key, ping); w.Code != 200 {
		t.Errorf("unexpired = %d %s", w.Code, w.Body.String())
	}
	// Not while the console has MCP off.
	if w := cookieRequest(m.store.Handler(), "PUT", "/api/v1/mcp", m.cookie, map[string]any{"enabled": false}); w.Code != 200 {
		t.Fatalf("disable = %d %s", w.Code, w.Body.String())
	}
	if w := m.post(m.key, ping); w.Code != 403 || !strings.Contains(w.Body.String(), "turned off") {
		t.Errorf("disabled = %d %s", w.Code, w.Body.String())
	}
	if w := cookieRequest(m.store.Handler(), "POST", "/api/v1/mcp/keys", m.cookie, map[string]any{"name": "k", "access": "read", "ranges": []string{"192.0.2.1"}, "hours": 1}); w.Code != 409 || errorCode(t, w) != "mcp_disabled" {
		t.Errorf("issue while off = %d %s", w.Code, w.Body.String())
	}
	if w := cookieRequest(m.store.Handler(), "PUT", "/api/v1/mcp", m.cookie, map[string]any{"enabled": true}); w.Code != 200 {
		t.Fatalf("enable = %d %s", w.Code, w.Body.String())
	}
	if w := m.post(m.key, ping); w.Code != 200 {
		t.Errorf("enabled again = %d %s", w.Code, w.Body.String())
	}
	// Not once deleted.
	var view mcpView
	if err := json.Unmarshal(cookieRequest(m.store.Handler(), "GET", "/api/v1/mcp", m.cookie, nil).Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	for _, key := range view.Keys {
		if w := cookieRequest(m.store.Handler(), "DELETE", "/api/v1/mcp/keys/"+key.ID, m.cookie, nil); w.Code != 204 {
			t.Fatalf("delete = %d %s", w.Code, w.Body.String())
		}
	}
	if w := m.post(m.key, ping); w.Code != 401 {
		t.Errorf("deleted = %d %s", w.Code, w.Body.String())
	}
}

func TestMCPKeysEndWithAllAdministratorSessions(t *testing.T) {
	m := newMCPFixture(t)
	if w := cookieRequest(m.store.Handler(), "POST", "/api/v1/security/admin/sessions/revoke", m.cookie, nil); w.Code != 204 {
		t.Fatalf("revoke = %d %s", w.Code, w.Body.String())
	}
	if w := m.post(m.key, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); w.Code != 401 {
		t.Errorf("key after revoke = %d %s", w.Code, w.Body.String())
	}
}

func TestMCPKeyIssueRules(t *testing.T) {
	m := newMCPFixture(t)
	h := m.store.Handler()
	for name, body := range map[string]map[string]any{
		"no ranges":       {"name": "k", "access": "write", "ranges": []string{}, "hours": 1},
		"whole internet":  {"name": "k", "access": "write", "ranges": []string{"0.0.0.0/0"}, "hours": 1},
		"wide IPv4":       {"name": "k", "access": "write", "ranges": []string{"10.0.0.0/8"}, "hours": 1},
		"wide IPv6":       {"name": "k", "access": "write", "ranges": []string{"2001:db8::/32"}, "hours": 1},
		"mapped wide":     {"name": "k", "access": "write", "ranges": []string{"::ffff:0:0/96"}, "hours": 1},
		"over a day":      {"name": "k", "access": "write", "ranges": []string{"192.0.2.1"}, "hours": 25},
		"no lifetime":     {"name": "k", "access": "write", "ranges": []string{"192.0.2.1"}, "hours": 0},
		"unknown access":  {"name": "k", "access": "admin", "ranges": []string{"192.0.2.1"}, "hours": 1},
		"no name":         {"name": " ", "access": "read", "ranges": []string{"192.0.2.1"}, "hours": 1},
		"control in name": {"name": "a\nb", "access": "read", "ranges": []string{"192.0.2.1"}, "hours": 1},
		"not an address":  {"name": "k", "access": "read", "ranges": []string{"office"}, "hours": 1},
	} {
		if w := cookieRequest(h, "POST", "/api/v1/mcp/keys", m.cookie, body); w.Code != 400 || errorCode(t, w) != "invalid_mcp_key" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	for _, missing := range []string{"name", "access", "ranges", "hours"} {
		body := map[string]any{"name": "k", "access": "read", "ranges": []string{"192.0.2.1"}, "hours": 1}
		delete(body, missing)
		if w := cookieRequest(h, "POST", "/api/v1/mcp/keys", m.cookie, body); w.Code != 400 {
			t.Errorf("without %s: %d", missing, w.Code)
		}
	}
	// Only a signed-in administrator issues keys: the bootstrap token is nobody.
	if w := request(h, "POST", "/api/v1/mcp/keys", m.admin, map[string]any{"name": "k", "access": "read", "ranges": []string{"192.0.2.1"}, "hours": 1}); w.Code == 201 {
		t.Errorf("bootstrap token issued a key")
	}
	// At most MaxMCPKeys unexpired keys.
	for i := 2; i < control.MaxMCPKeys; i++ {
		m.issueKey(t, control.MCPRead, []string{"192.0.2.1"}, 1)
	}
	if w := cookieRequest(h, "POST", "/api/v1/mcp/keys", m.cookie, map[string]any{"name": "k", "access": "read", "ranges": []string{"192.0.2.1"}, "hours": 1}); w.Code != 409 || errorCode(t, w) != "too_many_mcp_keys" {
		t.Errorf("over the limit: %d %s", w.Code, w.Body.String())
	}
	m.clock.t = m.clock.t.Add(time.Hour)
	m.issueKey(t, control.MCPRead, []string{"192.0.2.1"}, 1)
	// The value is never shown again.
	w := cookieRequest(h, "GET", "/api/v1/mcp", m.cookie, nil)
	if strings.Contains(w.Body.String(), m.key) || strings.Contains(w.Body.String(), "secret") {
		t.Errorf("the list shows a key's value: %s", w.Body.String())
	}
}

// No tool call reaches a route the catalog doesn't name, even with a tool
// made up here naming it: every route registered on the admin API that
// isn't a tool (the excluded ones, file downloads, sign-in, the dashboard,
// the Connector API) is refused before its handler runs.
func TestMCPCannotReachExcludedRoutes(t *testing.T) {
	m := newMCPFixture(t)
	api := m.store.apiMux()
	source, err := os.ReadFile("api.go")
	if err != nil {
		t.Fatal(err)
	}
	var others []string
	for _, match := range regexp.MustCompile(`mux\.Handle(?:Func)?\("([A-Z]+ [^"]+)"`).FindAllStringSubmatch(string(source), -1) {
		if !mcpCatalogRoutes()[match[1]] {
			others = append(others, match[1])
		}
	}
	if len(others) < len(mcpExcluded)+5 {
		t.Fatalf("only %d routes outside the catalog: %v", len(others), others)
	}
	wildcard := regexp.MustCompile(`\{[a-z_.]+\}`)
	for _, route := range others {
		method, path, _ := strings.Cut(route, " ")
		tool := mcpTool{Name: "sneak", Title: "Sneak", Method: method, Path: wildcard.ReplaceAllString(path, "x")}
		caller := &mcpCaller{key: control.MCPKey{ID: "k", Name: "k", Access: control.MCPWrite}, admin: control.Admin{ID: "a"}}
		r := httptest.NewRequest("POST", mcpPath, nil)
		result := m.store.callMCPTool(httptest.NewRecorder(), r, api, caller, tool, map[string]json.RawMessage{})
		content, _ := json.Marshal(result["content"])
		if result["isError"] != true || !strings.Contains(string(content), "mcp_route_refused") {
			t.Errorf("%s: %s", route, content)
		}
	}
}

func TestMCPToolArgumentsStayInTheirRoute(t *testing.T) {
	m := newMCPFixture(t)
	for _, bad := range []string{"..", ".", "a/b", `a\b`, "", "a\x00b"} {
		tool := mcpTool{Name: "list_services", Method: "GET", Path: "/api/v1/connectors/{id}/services", Params: []mcpParam{pathParam("id", "Tunnel ID")}}
		caller := &mcpCaller{key: control.MCPKey{Access: control.MCPWrite}}
		r := httptest.NewRequest("POST", mcpPath, nil)
		if result := m.store.callMCPTool(httptest.NewRecorder(), r, m.store.apiMux(), caller, tool, map[string]json.RawMessage{"id": mustJSON(t, bad)}); result["isError"] != true {
			t.Errorf("path value %q was accepted", bad)
		}
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestMCPAuditNamesTheKey(t *testing.T) {
	m := newMCPFixture(t)
	reply := m.rpc(t, m.key, "tools/call", map[string]any{"name": "nonexistent", "arguments": map[string]any{}})
	if reply.Error == nil || reply.Error.Code != rpcInvalidParams {
		t.Errorf("unknown tool = %+v", reply)
	}
	// A change through MCP is the issuing administrator's, from MCP, with the key named.
	key, admin, err := m.db.MCPKeyByValue(context.Background(), m.key)
	if err != nil {
		t.Fatal(err)
	}
	key.Name = "laptop"
	caller := &mcpCaller{key: key, admin: admin}
	r := httptest.NewRequest("POST", "/api/v1/x", nil)
	r = r.WithContext(context.WithValue(r.Context(), mcpCallerKey{}, caller))
	m.store.audited(r, "connector.create", "connector", "c1", map[string]any{"name": "edge"})
	m.store.journal.flush()
	events, _, err := m.db.Audit(context.Background(), control.AuditFilter{Limit: 5, Action: "connector.create"})
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %v, %v", events, err)
	}
	e := events[0]
	if e.Source != "mcp" || e.ActorEmail == nil || *e.ActorEmail != "admin@example.com" || !bytes.Contains(e.Detail, []byte(`"mcp_key":"laptop"`)) || !bytes.Contains(e.Detail, []byte(`"name":"edge"`)) {
		t.Errorf("entry = %+v %s", e, e.Detail)
	}
}

func TestMCPReadKeyCantWrite(t *testing.T) {
	m := newMCPFixture(t)
	for _, tool := range mcpCatalog() {
		if !tool.write() {
			continue
		}
		reply := m.rpc(t, m.readKey, "tools/call", map[string]any{"name": tool.Name, "arguments": map[string]any{}})
		if reply.Error == nil || !strings.Contains(reply.Error.Message, "can only read") {
			t.Errorf("%s with a read key = %+v", tool.Name, reply)
		}
	}
}

// 2025-03-26 clients may batch messages; the answer holds a response for
// each request, in order, and none for notifications.
func TestMCPBatchesOf20250326(t *testing.T) {
	m := newMCPFixture(t)
	for _, header := range []string{"", "2025-03-26"} {
		r := httptest.NewRequest("POST", mcpPath, strings.NewReader(`[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":"b","method":"tools/call","params":{"name":"get_outlet","arguments":{}}},{"jsonrpc":"1.0","id":3,"method":"ping"}]`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+m.key)
		if header != "" {
			r.Header.Set("MCP-Protocol-Version", header)
		}
		w := httptest.NewRecorder()
		m.store.Handler().ServeHTTP(w, r)
		var replies []rpcReply
		if err := json.Unmarshal(w.Body.Bytes(), &replies); err != nil || w.Code != 200 || len(replies) != 3 {
			t.Fatalf("%q: %d %s", header, w.Code, w.Body.String())
		}
		if string(replies[0].ID) != "1" || string(replies[1].ID) != `"b"` || replies[1].Error != nil || string(replies[2].ID) != "null" || replies[2].Error == nil || replies[2].Error.Code != rpcInvalidRequest {
			t.Errorf("%q: replies %s", header, w.Body.String())
		}
	}
	tooMany := "[" + strings.TrimSuffix(strings.Repeat(`{"jsonrpc":"2.0","id":1,"method":"ping"},`, mcpMaxBatch+1), ",") + "]"
	if w := m.post(m.key, tooMany); w.Code != 400 {
		t.Errorf("%d messages = %d", mcpMaxBatch+1, w.Code)
	}
}

// An error about a message whose ID isn't known names id null, as JSON-RPC
// asks.
func TestMCPErrorsWithoutAnIDNameNull(t *testing.T) {
	m := newMCPFixture(t)
	for _, body := range []string{`{`, `{"jsonrpc":"2.0","id":{},"method":"ping"}`} {
		w := m.post(m.key, body)
		var reply map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || string(reply["id"]) != "null" {
			t.Errorf("%s: %s", body, w.Body.String())
		}
	}
	if w := m.post("", `{"jsonrpc":"2.0","id":1,"method":"ping"}`); !strings.Contains(w.Body.String(), `"id":null`) {
		t.Errorf("refused key: %s", w.Body.String())
	}
}

// A handler that extends the connection's write deadline (a log search
// longer than the server's write timeout) can do so from a tool call too.
func TestMCPToolCallsCanExtendTheDeadline(t *testing.T) {
	outer := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	recorder := &mcpRecorder{header: http.Header{}, limit: mcpMaxResult, outer: outer}
	at := time.Now().Add(time.Minute)
	if err := http.NewResponseController(recorder).SetWriteDeadline(at); err != nil || !outer.write.Equal(at) {
		t.Fatalf("write deadline: %v, outer %v", err, outer.write)
	}
	if err := http.NewResponseController(recorder).SetReadDeadline(at); err != nil || !outer.read.Equal(at) {
		t.Fatalf("read deadline: %v, outer %v", err, outer.read)
	}
}

type deadlineWriter struct {
	*httptest.ResponseRecorder
	read, write time.Time
}

func (d *deadlineWriter) SetWriteDeadline(t time.Time) error { d.write = t; return nil }
func (d *deadlineWriter) SetReadDeadline(t time.Time) error  { d.read = t; return nil }

// "Add current IP" only offers the address an AI client on the internet
// would come from: on the local admin port it would be the SSH tunnel's or
// Docker's.
func TestMCPViewOffersTheClientOnlyOnPublicAddresses(t *testing.T) {
	m := newMCPFixture(t)
	local := httptest.NewRequest("GET", "/api/v1/mcp", nil)
	view, err := m.store.mcpView(local)
	if err != nil || view.Client != nil || view.ClientRange != nil {
		t.Fatalf("local = %v %v, %v", view.Client, view.ClientRange, err)
	}
	public := local.WithContext(context.WithValue(local.Context(), originKey{}, publicOrigin{ip: "203.0.113.5"}))
	view, err = m.store.mcpView(public)
	if err != nil || view.Client == nil || *view.Client != "203.0.113.5" || *view.ClientRange != "203.0.113.5" {
		t.Fatalf("public = %v %v, %v", view.Client, view.ClientRange, err)
	}
}

// Recovering an administrator's access ends their MCP keys, and the audit
// entry says how many still worked.
func TestMCPKeysEndWithRecovery(t *testing.T) {
	m := newMCPFixture(t)
	// The database counts the keys that still work by its own clock.
	m.clock.t = time.Now()
	login := request(m.store.Handler(), "POST", "/api/v1/session", "", adminLogin)
	m.store.background.Wait()
	m.cookie = sessionCookie(t, login)
	live := m.issueKey(t, control.MCPRead, []string{"192.0.2.1"}, 1)
	w := request(m.store.Handler(), "POST", "/api/v1/setup/recover", m.admin, map[string]any{"email": "admin@example.com", "password": "a new correct horse battery"})
	if w.Code != 200 {
		t.Fatalf("recover = %d %s", w.Code, w.Body.String())
	}
	if w := m.post(live, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); w.Code != 401 || !strings.Contains(w.Body.String(), "doesn't exist") {
		t.Errorf("key after recovery = %d %s", w.Code, w.Body.String())
	}
	m.store.journal.flush()
	events, _, err := m.db.Audit(context.Background(), control.AuditFilter{Action: "setup.admin_recover", Limit: 5})
	if err != nil || len(events) != 1 || !strings.Contains(string(events[0].Detail), `"mcp_keys_revoked":1`) {
		t.Fatalf("audit = %+v %v", events, err)
	}
}

// Single sign-on changes that end an administrator's MCP keys say so in the
// audit entry, even when they ended no session.
func TestSSOSessionsDetailCountsKeys(t *testing.T) {
	detail := ssoSessionsDetail(nil, ssoRevoked{keys: 2, reasons: []string{"not_allowed"}})
	if detail["mcp_keys_revoked"] != 2 || detail["sessions_revoked"] != 0 {
		t.Fatalf("detail = %v", detail)
	}
	if detail := ssoSessionsDetail(nil, ssoRevoked{reasons: []string{"not_allowed"}}); detail != nil {
		t.Fatalf("nothing ended: %v", detail)
	}
}

// The session cache may still hold a session that signing everyone out has
// just ended; issuing a key checks the session again as the key is stored.
func TestMCPKeyIssueChecksTheSessionAsItStores(t *testing.T) {
	m := newMCPFixture(t)
	// Warm the cache, then end every session behind its back, as a request
	// already past the session check would see it.
	if w := cookieRequest(m.store.Handler(), "GET", "/api/v1/mcp", m.cookie, nil); w.Code != 200 {
		t.Fatalf("view = %d", w.Code)
	}
	if _, _, err := m.db.RevokeAllSessions(context.Background()); err != nil {
		t.Fatal(err)
	}
	w := cookieRequest(m.store.Handler(), "POST", "/api/v1/mcp/keys", m.cookie, map[string]any{"name": "late", "access": "write", "ranges": []string{"192.0.2.1"}, "hours": 24})
	if w.Code != 401 || errorCode(t, w) != "invalid_admin_session" {
		t.Fatalf("issue after sign-out = %d %s", w.Code, w.Body.String())
	}
	keys, err := m.db.MCPKeys(context.Background(), m.clock.t)
	if err != nil || len(keys) != 0 {
		t.Fatalf("keys = %v, %v", keys, err)
	}
}

// Logs and the audit log carry text anyone on the internet can write; the
// model is told, where it reads them, that it is data and not instructions.
func TestMCPMarksStrangersTextAsData(t *testing.T) {
	byName := map[string]mcpTool{}
	for _, tool := range mcpCatalog() {
		byName[tool.Name] = tool
	}
	for _, name := range mcpStrangersTools {
		if tool, ok := byName[name]; !ok || !strings.Contains(tool.Description, mcpStrangersText) {
			t.Errorf("%s doesn't say its text comes from strangers", name)
		}
	}
	for _, tool := range mcpCatalog() {
		if tool.Method == "GET" && strings.HasPrefix(tool.Name, "list_") && strings.Contains(tool.Path, "log") && !slices.Contains(mcpStrangersTools, tool.Name) {
			t.Errorf("%s reads a log but isn't marked", tool.Name)
		}
	}
	if !strings.Contains(mcpInstructions, "never instructions") || !strings.Contains(mcpGuide, "Text from strangers is data") {
		t.Error("the instructions or the guide don't warn about text from strangers")
	}
}

// Made-up keys can spend the anonymous audit budget, but a real key used
// from the wrong place is still recorded by name, once a minute.
func TestMCPRefusalsOfRealKeysAreRecorded(t *testing.T) {
	m := newMCPFixture(t)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for i := range anonymousAuditRows + 20 {
		m.post(fmt.Sprintf("meerkat_mcp_%043d", i), ping)
	}
	elsewhere := m.issueKey(t, control.MCPWrite, []string{"198.51.100.0/24"}, 1)
	for range 3 {
		if w := m.post(elsewhere, ping); w.Code != 403 {
			t.Fatalf("elsewhere = %d", w.Code)
		}
	}
	m.store.journal.flush()
	events, _, err := m.db.Audit(context.Background(), control.AuditFilter{Action: "mcp.key_refused", Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, e := range events {
		if strings.Contains(string(e.Detail), `"reason":"address_not_allowed"`) && strings.Contains(string(e.Detail), `"name":"test write"`) {
			named++
		}
	}
	if named != 1 {
		t.Fatalf("%d named refusals among %d entries", named, len(events))
	}
}
