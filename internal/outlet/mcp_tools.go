package outlet

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// schema is a JSON Schema (2020-12) object, as MCP tools describe their
// arguments.
type schema = map[string]any

// mcpTool is one MCP tool: a call of one admin API route, with arguments the
// AI client fills in. The route's handler does the work exactly as it does
// for the console, with its own checks, answers and audit entries; the tool
// only says which route and how its arguments map to the request.
type mcpTool struct {
	// Name is the tool's name, snake_case and unique.
	Name  string
	Title string
	// Description tells the model what the tool does, what it answers, which
	// errors to expect and what to call before or after. It is the model's
	// only documentation besides the guide, so it names fields and units.
	Description string
	// Method and Path are the route exactly as Handler registers it, such as
	// "GET" and "/api/v1/connectors/{id}/usage".
	Method string
	Path   string
	// Params are the route's path wildcards (all required) and the query
	// parameters it reads.
	Params []mcpParam
	// Body is the JSON request body's schema; nil when the route takes none.
	// The handler checks the body strictly (unknown fields are refused).
	Body schema
	// Destructive marks a call that deletes, replaces or cuts something off
	// (a tunnel, a route, a ban list), as opposed to one that only adds.
	Destructive bool
	// Idempotent marks a call that has no further effect when repeated with
	// the same arguments.
	Idempotent bool
}

// mcpParam is a path wildcard or a query parameter of a tool's route.
type mcpParam struct {
	Name string
	// In is "path" or "query".
	In       string
	Required bool
	Schema   schema
}

// write reports whether the tool changes anything (or acts outside the
// Outlet, such as a DNS or tunnel check): every route but GET. Keys with
// read access call only the others.
func (t mcpTool) write() bool { return t.Method != http.MethodGet }

// route is the pattern ServeMux reports in Request.Pattern for the tool's
// requests.
func (t mcpTool) route() string { return t.Method + " " + t.Path }

func (t mcpTool) inputSchema() schema {
	properties := schema{}
	required := []string{}
	for _, p := range t.Params {
		properties[p.Name] = p.Schema
		if p.In == "path" || p.Required {
			required = append(required, p.Name)
		}
	}
	if t.Body != nil {
		properties["body"] = t.Body
		required = append(required, "body")
	}
	s := schema{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// listing is the tool as tools/list shows it.
func (t mcpTool) listing() schema {
	annotations := schema{
		"title":          t.Title,
		"readOnlyHint":   !t.write(),
		"openWorldHint":  false,
		"idempotentHint": !t.write() || t.Idempotent,
	}
	if t.write() {
		annotations["destructiveHint"] = t.Destructive
	}
	return schema{"name": t.Name, "title": t.Title, "description": t.Description, "inputSchema": t.inputSchema(), "annotations": annotations}
}

// Schema helpers for the catalog.

func sObject(description string, properties schema, required ...string) schema {
	s := schema{"type": "object", "properties": properties, "additionalProperties": false}
	if description != "" {
		s["description"] = description
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func sString(description string) schema {
	return schema{"type": "string", "description": description}
}

func sEnum(description string, values ...string) schema {
	return schema{"type": "string", "enum": values, "description": description}
}

func sInteger(description string, minimum, maximum int) schema {
	return schema{"type": "integer", "minimum": minimum, "maximum": maximum, "description": description}
}

func sNumber(description string, minimum, maximum float64) schema {
	return schema{"type": "number", "minimum": minimum, "maximum": maximum, "description": description}
}

func sBoolean(description string) schema {
	return schema{"type": "boolean", "description": description}
}

func sArray(description string, items schema, maxItems int) schema {
	s := schema{"type": "array", "items": items, "description": description}
	if maxItems > 0 {
		s["maxItems"] = maxItems
	}
	return s
}

// pathParam is a required path wildcard.
func pathParam(name, description string) mcpParam {
	return mcpParam{Name: name, In: "path", Required: true, Schema: sString(description)}
}

// queryParam is an optional query parameter.
func queryParam(name string, s schema) mcpParam {
	return mcpParam{Name: name, In: "query", Schema: s}
}

// mcpGuideTool is answered by the MCP server itself, not by a route.
const mcpGuideTool = "get_guide"

var mcpToolName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// mcpCatalog lists every tool. A route that isn't here can't be called over
// MCP: setup, sign-in, the administrators' own sign-in security (single
// sign-on, the login code and the Telegram bot it goes through, the console
// IP limit, ending sessions), where the console lives (the primary domain,
// which moves the management host), MCP itself, and file downloads.
func mcpCatalog() []mcpTool {
	var tools []mcpTool
	for _, section := range [][]mcpTool{mcpOutletTools(), mcpTunnelTools(), mcpAccessTools(), mcpSecurityTools(), mcpObserveTools(), mcpAlertTools()} {
		tools = append(tools, section...)
	}
	return tools
}

// mcpCatalogRoutes are the routes the catalog's tools reach: the only ones a
// tool call may.
var mcpCatalogRoutes = sync.OnceValue(func() map[string]bool {
	routes := map[string]bool{}
	for _, tool := range mcpCatalog() {
		routes[tool.route()] = true
	}
	return routes
})

// mcpExcluded lists routes that must never become tools, whatever a later
// change to the catalog says. checkMCPCatalog refuses a catalog naming one,
// and Store.admin refuses MCP callers on them.
var mcpExcluded = []string{
	"POST /api/v1/setup/admin",
	"POST /api/v1/setup/recover",
	"POST /api/v1/session",
	"POST /api/v1/session/second-factor",
	"DELETE /api/v1/session",
	"POST /api/v1/security/admin/sessions/revoke",
	"PUT /api/v1/security/admin-access",
	"PUT /api/v1/security/sso",
	"DELETE /api/v1/security/sso",
	"POST /api/v1/security/sso/test",
	"PUT /api/v1/security/second-factor",
	"PUT /api/v1/alerts/telegram",
	"POST /api/v1/alerts/telegram/test",
	"DELETE /api/v1/alerts/telegram",
	// Replacing the primary domain moves the management host, and with it the
	// console administrators sign in to.
	"PUT /api/v1/outlet",
	"GET /api/v1/mcp",
	"PUT /api/v1/mcp",
	"POST /api/v1/mcp/keys",
	"DELETE /api/v1/mcp/keys/{id}",
}

// checkMCPCatalog reports the first problem with tools: a bad or repeated
// name, a route listed twice or excluded, a path wildcard without its
// parameter (or the other way round), or an empty description.
func checkMCPCatalog(tools []mcpTool) error {
	names := map[string]bool{mcpGuideTool: true}
	routes := map[string]bool{}
	wildcard := regexp.MustCompile(`\{([a-z_]+)\}`)
	for _, t := range tools {
		if !mcpToolName.MatchString(t.Name) || names[t.Name] {
			return fmt.Errorf("tool name %q is invalid or repeated", t.Name)
		}
		names[t.Name] = true
		if routes[t.route()] || slices.Contains(mcpExcluded, t.route()) {
			return fmt.Errorf("tool %s: route %q is repeated or excluded", t.Name, t.route())
		}
		routes[t.route()] = true
		if t.Title == "" || len(t.Description) < 40 || !strings.HasPrefix(t.Path, "/api/v1/") {
			return fmt.Errorf("tool %s: title, description or path missing", t.Name)
		}
		if t.Method == http.MethodGet && t.Body != nil {
			return fmt.Errorf("tool %s: GET with a body", t.Name)
		}
		var inPath []string
		for _, m := range wildcard.FindAllStringSubmatch(t.Path, -1) {
			inPath = append(inPath, m[1])
		}
		var declared []string
		seen := map[string]bool{"body": t.Body != nil}
		for _, p := range t.Params {
			if seen[p.Name] || p.Schema == nil || (p.In != "path" && p.In != "query") {
				return fmt.Errorf("tool %s: parameter %q is repeated or malformed", t.Name, p.Name)
			}
			seen[p.Name] = true
			if p.In == "path" {
				declared = append(declared, p.Name)
			}
		}
		if !slices.Equal(slices.Sorted(slices.Values(inPath)), slices.Sorted(slices.Values(declared))) {
			return fmt.Errorf("tool %s: path parameters %v don't match %s", t.Name, declared, t.Path)
		}
	}
	return nil
}
