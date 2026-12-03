package outlet

import (
	"context"
	"encoding/json"
	"net"
	"reflect"
	"strings"
	"testing"

	"github.com/lawnect/meerkat/internal/control"
)

// tunnelCalls drives the outlet and tunnel tools through MCP and remembers
// which tools it called.
type tunnelCalls struct {
	m    mcpFixture
	used map[string]bool
}

// ok calls a tool that must succeed and returns its text.
func (c tunnelCalls) ok(t *testing.T, tool string, args map[string]any) string {
	t.Helper()
	c.used[tool] = true
	return c.m.mustCall(t, tool, args)
}

// into calls a tool that must succeed and decodes its answer into v, which
// is emptied first so a field of an earlier answer can't linger.
func (c tunnelCalls) into(t *testing.T, v any, tool string, args map[string]any) {
	t.Helper()
	target := reflect.ValueOf(v).Elem()
	target.Set(reflect.Zero(target.Type()))
	decodeTool(t, c.ok(t, tool, args), v)
}

// refused calls a tool that must fail with an API error named code.
func (c tunnelCalls) refused(t *testing.T, code, tool string, args map[string]any) {
	t.Helper()
	c.used[tool] = true
	text, isError := c.m.call(t, tool, args)
	if !isError || !strings.Contains(text, `"code":"`+code+`"`) {
		t.Fatalf("%s(%v) = %q (error %v), want the error %s", tool, args, text, isError, code)
	}
}

func toolBody(fields map[string]any) map[string]any { return map[string]any{"body": fields} }

type outletView struct {
	Domain        string            `json:"domain"`
	Domains       []string          `json:"domains"`
	Modes         map[string]string `json:"modes"`
	AdminHostname string            `json:"admin_hostname"`
	DomainSource  string            `json:"domain_source"`
	Version       string            `json:"version"`
	Tunnel        struct {
		Address        string `json:"address"`
		DefaultAddress string `json:"default_address"`
		Custom         bool   `json:"custom"`
	} `json:"tunnel"`
}

func TestMCPOutletAndTunnelTools(t *testing.T) {
	m := newMCPFixture(t)
	c := tunnelCalls{m: m, used: map[string]bool{}}

	t.Run("outlet", func(t *testing.T) {
		var outlet outletView
		c.into(t, &outlet, "get_outlet", nil)
		if outlet.Domain != "example.com" || len(outlet.Domains) != 1 || outlet.AdminHostname != m.host || outlet.Version == "" || outlet.Tunnel.Address != "outlet:2333" || outlet.Tunnel.Custom {
			t.Fatalf("outlet = %+v", outlet)
		}

		// Domains. extra.invalid never resolves, and check_domain_dns is
		// only run in per-host mode, where a domain without addresses needs no lookup.
		c.into(t, &outlet, "add_domain", toolBody(map[string]any{"domain": "extra.invalid"}))
		if len(outlet.Domains) != 2 || outlet.Modes["extra.invalid"] != "wildcard" {
			t.Fatalf("after add_domain = %+v", outlet)
		}
		c.refused(t, "domain_exists", "add_domain", toolBody(map[string]any{"domain": "sub.extra.invalid"}))
		c.refused(t, "invalid_domain_mode", "add_domain", toolBody(map[string]any{"domain": "other.invalid", "mode": "dns"}))
		c.into(t, &outlet, "set_domain_mode", map[string]any{"domain": "extra.invalid", "body": map[string]any{"mode": "hosts"}})
		if outlet.Modes["extra.invalid"] != "hosts" {
			t.Fatalf("after set_domain_mode = %+v", outlet)
		}
		c.refused(t, "domain_not_found", "set_domain_mode", map[string]any{"domain": "missing.invalid", "body": map[string]any{"mode": "hosts"}})
		var dns domainDNSCheck
		c.into(t, &dns, "check_domain_dns", map[string]any{"domain": "extra.invalid"})
		if dns.CheckedAt.IsZero() || len(dns.Records) != 0 {
			t.Fatalf("dns check = %+v", dns)
		}
		c.refused(t, "domain_not_found", "check_domain_dns", map[string]any{"domain": "missing.invalid"})
		c.into(t, &outlet, "remove_domain", map[string]any{"domain": "extra.invalid"})
		if len(outlet.Domains) != 1 {
			t.Fatalf("after remove_domain = %+v", outlet)
		}
		c.refused(t, "primary_domain", "remove_domain", map[string]any{"domain": "example.com"})
		c.refused(t, "domain_not_found", "remove_domain", map[string]any{"domain": "extra.invalid"})

		// The primary domain keeps its management host when only its mode changes.
		c.into(t, &outlet, "set_primary_domain", toolBody(map[string]any{"domain": "example.com", "mode": "wildcard"}))
		if outlet.Domain != "example.com" || outlet.AdminHostname != m.host || outlet.Modes["example.com"] != "wildcard" {
			t.Fatalf("after set_primary_domain = %+v", outlet)
		}
		c.refused(t, "invalid_domain", "set_primary_domain", toolBody(map[string]any{"domain": "Not A Domain"}))

		// The tunnel address: test it, set one of our own, go back to the default.
		m.store.dialTCP = func(context.Context, string) (net.Conn, error) {
			client, server := net.Pipe()
			server.Close()
			return client, nil
		}
		var check tunnelCheck
		c.into(t, &check, "check_tunnel_address", toolBody(map[string]any{}))
		if !check.Reachable || check.Address != "outlet:2333" || len(check.Results) != 1 {
			t.Fatalf("check of the current address = %+v", check)
		}
		c.into(t, &check, "check_tunnel_address", toolBody(map[string]any{"address": "tunnel.example.com:2444"}))
		if !check.Reachable || check.Address != "tunnel.example.com:2444" {
			t.Fatalf("check of a candidate = %+v", check)
		}
		c.refused(t, "invalid_tunnel_address", "check_tunnel_address", toolBody(map[string]any{"address": "localhost:2333"}))
		c.into(t, &outlet, "set_tunnel_address", toolBody(map[string]any{"address": "tunnel.example.com:2444"}))
		if outlet.Tunnel.Address != "tunnel.example.com:2444" || !outlet.Tunnel.Custom || outlet.Tunnel.DefaultAddress != "outlet:2333" {
			t.Fatalf("after set_tunnel_address = %+v", outlet.Tunnel)
		}
		c.refused(t, "invalid_tunnel_address", "set_tunnel_address", toolBody(map[string]any{"address": "127.0.0.1:2333"}))
		c.into(t, &outlet, "set_tunnel_address", toolBody(map[string]any{"address": ""}))
		if outlet.Tunnel.Address != "outlet:2333" || outlet.Tunnel.Custom {
			t.Fatalf("after resetting the tunnel address = %+v", outlet.Tunnel)
		}

		// Outlet-wide traffic: one bucket per hour of the range.
		var series struct {
			Unit    string `json:"unit"`
			Buckets []struct {
				Start string `json:"start"`
			} `json:"buckets"`
			Connectors []any `json:"connectors"`
		}
		c.into(t, &series, "get_outlet_usage", map[string]any{"unit": "hour", "from": "2026-10-26T00:00:00Z", "to": "2026-10-27T00:00:00Z", "tz": "Asia/Seoul"})
		if series.Unit != "hour" || len(series.Buckets) != 24 || series.Connectors == nil {
			t.Fatalf("usage = %+v", series)
		}
		c.refused(t, "invalid_usage_range", "get_outlet_usage", map[string]any{"unit": "week", "from": "2026-10-26T00:00:00Z", "to": "2026-10-27T00:00:00Z"})
		if text, isError := m.call(t, "get_outlet_usage", map[string]any{"unit": "hour", "from": "2026-10-26T00:00:00Z"}); !isError || !strings.Contains(text, "to") {
			t.Fatalf("usage without to = %q, %v", text, isError)
		}
	})

	var tunnel control.Connector
	var category control.ConnectorCategory
	var web, api control.Service
	var webRoute, apiRoute control.Route

	t.Run("tunnel, category and services", func(t *testing.T) {
		c.into(t, &category, "create_tunnel_category", toolBody(map[string]any{"name": "  Home lab "}))
		if category.ID == "" || category.Name != "Home lab" {
			t.Fatalf("category = %+v", category)
		}
		c.refused(t, "category_name_taken", "create_tunnel_category", toolBody(map[string]any{"name": "HOME LAB"}))
		c.refused(t, "invalid_category_name", "create_tunnel_category", toolBody(map[string]any{"name": "  "}))
		c.into(t, &category, "rename_tunnel_category", map[string]any{"id": category.ID, "body": map[string]any{"name": "Lab"}})
		if category.Name != "Lab" {
			t.Fatalf("renamed = %+v", category)
		}
		c.refused(t, "category_not_found", "rename_tunnel_category", map[string]any{"id": "missing", "body": map[string]any{"name": "Lab"}})

		c.into(t, &tunnel, "create_tunnel", toolBody(map[string]any{"name": "edge-a", "description": "first tunnel"}))
		if tunnel.ID == "" || tunnel.Name != "edge-a" || tunnel.Status != "draft" || tunnel.Description != "first tunnel" {
			t.Fatalf("tunnel = %+v", tunnel)
		}
		c.refused(t, "connector_name_taken", "create_tunnel", toolBody(map[string]any{"name": "edge-a"}))
		c.refused(t, "invalid_connector", "create_tunnel", toolBody(map[string]any{"name": "not a name"}))
		c.refused(t, "category_not_found", "create_tunnel", toolBody(map[string]any{"name": "edge-b", "category_id": "missing"}))

		var changed map[string]string
		c.into(t, &changed, "update_tunnel", map[string]any{"id": tunnel.ID, "body": map[string]any{"category_id": category.ID, "display_name": "Edge A"}})
		if changed["category_id"] != category.ID || changed["display_name"] != "Edge A" {
			t.Fatalf("update_tunnel = %v", changed)
		}
		c.refused(t, "invalid_request", "update_tunnel", map[string]any{"id": tunnel.ID, "body": map[string]any{}})
		c.refused(t, "connector_not_found", "update_tunnel", map[string]any{"id": "missing", "body": map[string]any{"description": "x"}})

		var list connectorList
		c.into(t, &list, "list_tunnels", nil)
		if len(list.Connectors) != 1 || list.Connectors[0].ID != tunnel.ID || list.Connectors[0].CategoryID != category.ID || list.Connectors[0].DisplayName != "Edge A" || len(list.Categories) != 1 || list.Categories[0].Name != "Lab" {
			t.Fatalf("list = %+v", list)
		}

		c.into(t, &web, "create_service", map[string]any{"id": tunnel.ID, "body": map[string]any{"name": "web", "protocol": "http", "target": map[string]any{"host": "app", "port": 3000}}})
		c.into(t, &api, "create_service", map[string]any{"id": tunnel.ID, "body": map[string]any{"name": "api", "protocol": "http", "target": map[string]any{"host": "api", "port": 8080}}})
		if web.ID == "" || web.ConnectorID != tunnel.ID || web.Target.Host != "app" || api.ID == "" {
			t.Fatalf("services = %+v, %+v", web, api)
		}
		c.refused(t, "service_name_taken", "create_service", map[string]any{"id": tunnel.ID, "body": map[string]any{"name": "web", "protocol": "http", "target": map[string]any{"host": "other", "port": 1}}})
		c.refused(t, "service_target_taken", "create_service", map[string]any{"id": tunnel.ID, "body": map[string]any{"name": "web2", "protocol": "http", "target": map[string]any{"host": "APP", "port": 3000}}})
		c.refused(t, "invalid_service", "create_service", map[string]any{"id": tunnel.ID, "body": map[string]any{"name": "bad", "protocol": "http", "target": map[string]any{"host": "8.8.8.8", "port": 53}}})
		c.refused(t, "connector_not_found", "create_service", map[string]any{"id": "missing", "body": map[string]any{"name": "web", "protocol": "http", "target": map[string]any{"host": "app", "port": 3000}}})

		var services struct {
			Services []control.Service `json:"services"`
		}
		c.into(t, &services, "list_services", map[string]any{"id": tunnel.ID})
		if len(services.Services) != 2 || services.Services[0].ID != api.ID || services.Services[1].ID != web.ID {
			t.Fatalf("services = %+v", services)
		}
		c.into(t, &web, "update_service_target", map[string]any{"id": tunnel.ID, "service_id": web.ID, "body": map[string]any{"target": map[string]any{"host": "app", "port": 3001}}})
		if web.Target.Port != 3001 || web.Name != "web" {
			t.Fatalf("updated service = %+v", web)
		}
		c.refused(t, "service_target_taken", "update_service_target", map[string]any{"id": tunnel.ID, "service_id": web.ID, "body": map[string]any{"target": map[string]any{"host": "api", "port": 8080}}})
		c.refused(t, "service_not_found", "update_service_target", map[string]any{"id": tunnel.ID, "service_id": "missing", "body": map[string]any{"target": map[string]any{"host": "app", "port": 1}}})
	})

	t.Run("public addresses", func(t *testing.T) {
		c.into(t, &webRoute, "create_route", map[string]any{"id": web.ID, "body": map[string]any{"hostname": "app.example.com"}})
		if webRoute.ID == "" || webRoute.Hostname != "app.example.com" || webRoute.AddressBackends != 1 || webRoute.AddressMode != "failover" {
			t.Fatalf("route = %+v", webRoute)
		}
		c.refused(t, "hostname_taken", "create_route", map[string]any{"id": api.ID, "body": map[string]any{"hostname": "app.example.com"}})
		c.refused(t, "hostname_taken", "create_route", map[string]any{"id": web.ID, "body": map[string]any{"hostname": "app.example.com", "shared": true}})
		c.refused(t, "invalid_route", "create_route", map[string]any{"id": api.ID, "body": map[string]any{"hostname": "app.elsewhere.org"}})
		c.refused(t, "invalid_route", "create_route", map[string]any{"id": api.ID, "body": map[string]any{"hostname": m.host}})
		c.refused(t, "service_not_found", "create_route", map[string]any{"id": "missing", "body": map[string]any{"hostname": "x.example.com"}})
		c.into(t, &apiRoute, "create_route", map[string]any{"id": api.ID, "body": map[string]any{"hostname": "app.example.com", "shared": true}})
		if apiRoute.AddressBackends != 2 || apiRoute.Priority <= webRoute.Priority {
			t.Fatalf("shared route = %+v", apiRoute)
		}

		var routes struct {
			Routes []control.Route `json:"routes"`
		}
		c.into(t, &routes, "list_routes", map[string]any{"id": web.ID})
		if len(routes.Routes) != 1 || routes.Routes[0].ID != webRoute.ID || routes.Routes[0].AddressBackends != 2 {
			t.Fatalf("routes = %+v", routes)
		}
		c.refused(t, "service_not_found", "list_routes", map[string]any{"id": "missing"})

		// Put the api first and spread requests, guarded by what was read.
		policy := map[string]any{"mode": "balance", "sticky": true, "order": []string{apiRoute.ID, webRoute.ID}, "current": map[string]any{"mode": "failover", "sticky": false, "order": []string{webRoute.ID, apiRoute.ID}}}
		c.ok(t, "update_address_policy", map[string]any{"hostname": "app.example.com", "body": policy})
		c.into(t, &routes, "list_routes", map[string]any{"id": web.ID})
		if got := routes.Routes[0]; got.AddressMode != "balance" || !got.AddressSticky || got.Priority != 1 {
			t.Fatalf("route after the policy = %+v", got)
		}
		// The same guard is stale now.
		c.refused(t, "address_changed", "update_address_policy", map[string]any{"hostname": "app.example.com", "body": policy})
		c.refused(t, "invalid_address_policy", "update_address_policy", map[string]any{"hostname": "app.example.com", "body": map[string]any{"mode": "failover", "order": []string{webRoute.ID}}})
		c.refused(t, "invalid_address_policy", "update_address_policy", map[string]any{"hostname": "app.example.com", "body": map[string]any{"mode": "random", "order": []string{webRoute.ID, apiRoute.ID}}})
		c.refused(t, "address_not_found", "update_address_policy", map[string]any{"hostname": "none.example.com", "body": map[string]any{"mode": "failover", "order": []string{}}})
		c.ok(t, "update_address_policy", map[string]any{"hostname": "app.example.com", "body": map[string]any{"mode": "failover", "order": []string{webRoute.ID, apiRoute.ID}}})
	})

	t.Run("token and usage", func(t *testing.T) {
		var issued struct {
			Token    string            `json:"token"`
			Services []control.Service `json:"services"`
		}
		c.into(t, &issued, "issue_tunnel_token", map[string]any{"id": tunnel.ID})
		if len(issued.Token) < 32 || len(issued.Services) != 2 {
			t.Fatalf("issued = %+v", issued)
		}
		// Until the Connector enrolls, a second call replaces the token.
		first := issued.Token
		c.into(t, &issued, "issue_tunnel_token", map[string]any{"id": tunnel.ID})
		if issued.Token == first {
			t.Fatal("the second token is the first")
		}
		if w := request(m.store.Handler(), "POST", "/connector/v1/enrollment", first, enrollment("edge-a")); w.Code != 401 {
			t.Fatalf("the replaced token enrolled: %d %s", w.Code, w.Body.String())
		}
		if w := request(m.store.Handler(), "POST", "/connector/v1/enrollment", issued.Token, enrollment("edge-a")); w.Code != 201 {
			t.Fatalf("enrollment: %d %s", w.Code, w.Body.String())
		}
		c.refused(t, "already_enrolled", "issue_tunnel_token", map[string]any{"id": tunnel.ID})
		var list connectorList
		c.into(t, &list, "list_tunnels", nil)
		if list.Connectors[0].Status != "disconnected" {
			t.Fatalf("an enrolled tunnel without a heartbeat is %q", list.Connectors[0].Status)
		}
		before := issued.Token
		c.into(t, &issued, "issue_tunnel_token", map[string]any{"id": tunnel.ID, "reset": true})
		if issued.Token == before {
			t.Fatal("a reset kept the token")
		}
		c.into(t, &list, "list_tunnels", nil)
		if list.Connectors[0].Status != "draft" {
			t.Fatalf("a reset tunnel is %q, want draft until its Connector enrolls again", list.Connectors[0].Status)
		}
		c.refused(t, "connector_not_found", "issue_tunnel_token", map[string]any{"id": "missing"})

		var usage control.ConnectorUsage
		c.into(t, &usage, "get_tunnel_usage", map[string]any{"id": tunnel.ID})
		if usage.PeriodHours != 24 || len(usage.Hours) != 24 || len(usage.Services) != 2 {
			t.Fatalf("usage = %+v", usage)
		}
		c.into(t, &usage, "get_tunnel_usage", map[string]any{"id": tunnel.ID, "hours": 168, "service_id": web.ID})
		if usage.PeriodHours != 168 || len(usage.Hours) != 168 || len(usage.Services) != 2 {
			t.Fatalf("weekly usage = %+v", usage)
		}
		c.refused(t, "invalid_usage_period", "get_tunnel_usage", map[string]any{"id": tunnel.ID, "hours": 5})
		c.refused(t, "connector_not_found", "get_tunnel_usage", map[string]any{"id": "missing"})
	})

	t.Run("deletion", func(t *testing.T) {
		// A service with an address can't go; the routes are removed first.
		c.refused(t, "service_has_routes", "delete_service", map[string]any{"id": tunnel.ID, "service_id": api.ID})
		c.ok(t, "delete_route", map[string]any{"id": api.ID, "route_id": apiRoute.ID})
		c.refused(t, "route_not_found", "delete_route", map[string]any{"id": api.ID, "route_id": apiRoute.ID})
		c.ok(t, "delete_service", map[string]any{"id": tunnel.ID, "service_id": api.ID})
		c.refused(t, "service_not_found", "delete_service", map[string]any{"id": tunnel.ID, "service_id": api.ID})

		c.ok(t, "delete_tunnel_category", map[string]any{"id": category.ID})
		c.refused(t, "category_not_found", "delete_tunnel_category", map[string]any{"id": category.ID})
		var list connectorList
		c.into(t, &list, "list_tunnels", nil)
		if len(list.Categories) != 0 || list.Connectors[0].CategoryID != "" {
			t.Fatalf("after deleting the category = %+v", list)
		}

		// Deleting the tunnel takes its remaining service and address along.
		c.ok(t, "delete_tunnel", map[string]any{"id": tunnel.ID})
		c.refused(t, "connector_not_found", "delete_tunnel", map[string]any{"id": tunnel.ID})
		c.into(t, &list, "list_tunnels", nil)
		if len(list.Connectors) != 0 {
			t.Fatalf("after delete_tunnel = %+v", list)
		}
		c.refused(t, "service_not_found", "list_routes", map[string]any{"id": web.ID})
	})

	t.Run("audit", func(t *testing.T) {
		m.store.journal.flush()
		// The newest entry of each action.
		for action, resource := range map[string]string{"connector.create": tunnel.ID, "route.create": apiRoute.ID, "connector.token_reset": tunnel.ID} {
			events, _, err := m.db.Audit(context.Background(), control.AuditFilter{Limit: 5, Action: action})
			if err != nil || len(events) == 0 {
				t.Fatalf("%s: events = %v, %v", action, events, err)
			}
			e := events[0]
			if e.Source != "mcp" || e.ResourceID != resource || e.ActorEmail == nil || *e.ActorEmail != "admin@example.com" || !strings.Contains(string(e.Detail), `"mcp_key":"test write"`) {
				t.Errorf("%s: entry = %+v %s", action, e, e.Detail)
			}
		}
	})

	for _, tool := range append(mcpOutletTools(), mcpTunnelTools()...) {
		if !c.used[tool.Name] {
			t.Errorf("%s was never called", tool.Name)
		}
	}
}

func TestMCPOutletAndTunnelToolsAreDescribed(t *testing.T) {
	tools := append(mcpOutletTools(), mcpTunnelTools()...)
	if len(tools) != 26 {
		t.Errorf("%d tools, want 26", len(tools))
	}
	for _, tool := range tools {
		if n := len(tool.Description); n < 300 || n > 1500 {
			t.Errorf("%s: description is %d characters, want 300 to 1500", tool.Name, n)
		}
		if tool.Destructive && !tool.write() {
			t.Errorf("%s: a read is marked destructive", tool.Name)
		}
		// The listing must be valid JSON a client can parse.
		raw, err := json.Marshal(tool.listing())
		if err != nil {
			t.Errorf("%s: listing: %v", tool.Name, err)
		}
		var back map[string]any
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Errorf("%s: listing: %v", tool.Name, err)
		}
	}
}
