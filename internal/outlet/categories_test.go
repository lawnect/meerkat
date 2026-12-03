package outlet

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lawnect/meerkat/internal/control"
)

type connectorList struct {
	Connectors []control.Connector         `json:"connectors"`
	Categories []control.ConnectorCategory `json:"categories"`
}

func (a alertFixture) connectors(t *testing.T) connectorList {
	t.Helper()
	w := request(a.store.Handler(), "GET", "/api/v1/connectors", a.admin, nil)
	var list connectorList
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != 200 || list.Categories == nil || list.Connectors == nil {
		t.Fatalf("list: %d %s (%v)", w.Code, w.Body.String(), err)
	}
	return list
}

func (a alertFixture) listedConnector(t *testing.T, id string) control.Connector {
	t.Helper()
	for _, c := range a.connectors(t).Connectors {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("connector %s is not listed", id)
	return control.Connector{}
}

// refusedWith makes sure a refusal says why.
func refusedWith(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if got := errorCode(t, w); w.Code != status || got != code {
		t.Fatalf("got %d %s, want %d %s", w.Code, w.Body.String(), status, code)
	}
}

func TestConnectorCategoryAPI(t *testing.T) {
	a := newAlertFixture(t)
	h := a.store.Handler()
	call := func(method, path string, body any, status int, code string) []byte {
		t.Helper()
		w := request(h, method, path, a.admin, body)
		if code == "" {
			if w.Code != status {
				t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body.String(), status)
			}
		} else {
			refusedWith(t, w, status, code)
		}
		return w.Body.Bytes()
	}
	if w := request(h, "POST", "/api/v1/connector-categories", "", map[string]any{"name": "Home"}); w.Code != 401 {
		t.Fatalf("unauthenticated create: %d", w.Code)
	}
	if w := request(h, "PATCH", "/api/v1/connector-categories/m_x", "", map[string]any{"name": "Home"}); w.Code != 401 {
		t.Fatalf("unauthenticated rename: %d", w.Code)
	}
	if w := request(h, "DELETE", "/api/v1/connector-categories/m_x", "", nil); w.Code != 401 {
		t.Fatalf("unauthenticated delete: %d", w.Code)
	}

	var home control.ConnectorCategory
	if err := json.Unmarshal(call("POST", "/api/v1/connector-categories", map[string]any{"name": "  Home lab "}, 201, ""), &home); err != nil || home.ID == "" || home.Name != "Home lab" || home.CreatedAt.IsZero() {
		t.Fatalf("created = %+v, %v", home, err)
	}
	call("POST", "/api/v1/connector-categories", map[string]any{"name": "HOME LAB"}, 409, "category_name_taken")
	for _, name := range []string{"", "   ", "tab\there", strings.Repeat("x", control.MaxCategoryNameLength+1)} {
		call("POST", "/api/v1/connector-categories", map[string]any{"name": name}, 400, "invalid_category_name")
	}
	call("POST", "/api/v1/connector-categories", map[string]any{}, 400, "invalid_request")
	call("POST", "/api/v1/connector-categories", map[string]any{"name": "x", "extra": 1}, 400, "invalid_request")

	var office control.ConnectorCategory
	if err := json.Unmarshal(call("POST", "/api/v1/connector-categories", map[string]any{"name": "Office"}, 201, ""), &office); err != nil {
		t.Fatal(err)
	}
	var renamed control.ConnectorCategory
	if err := json.Unmarshal(call("PATCH", "/api/v1/connector-categories/"+office.ID, map[string]any{"name": "Branch"}, 200, ""), &renamed); err != nil || renamed.ID != office.ID || renamed.Name != "Branch" {
		t.Fatalf("renamed = %+v, %v", renamed, err)
	}
	call("PATCH", "/api/v1/connector-categories/"+office.ID, map[string]any{"name": "home lab"}, 409, "category_name_taken")
	call("PATCH", "/api/v1/connector-categories/"+office.ID, map[string]any{"name": ""}, 400, "invalid_category_name")
	call("PATCH", "/api/v1/connector-categories/"+office.ID, map[string]any{}, 400, "invalid_request")
	call("PATCH", "/api/v1/connector-categories/m_missing", map[string]any{"name": "Anything"}, 404, "category_not_found")
	if list := a.connectors(t); len(list.Categories) != 2 || list.Categories[0].Name != "Branch" || list.Categories[1].Name != "Home lab" {
		t.Fatalf("categories = %+v", list.Categories)
	}

	if got := string(call("DELETE", "/api/v1/connector-categories/"+office.ID, nil, 200, "")); strings.TrimSpace(got) != `{"id":"`+office.ID+`"}` {
		t.Fatalf("delete reply = %s", got)
	}
	call("DELETE", "/api/v1/connector-categories/"+office.ID, nil, 404, "category_not_found")

	log := a.auditLog(t)
	if got := actions(log); !slices.Equal(got, []string{"connector.category_create", "connector.category_create", "connector.category_rename", "connector.category_delete"}) {
		t.Fatalf("actions = %v", got)
	}
	for i, want := range []struct{ id, detail string }{
		{home.ID, `{"name":"Home lab"}`}, {office.ID, `{"name":"Office"}`}, {office.ID, `{"name":"Branch"}`}, {office.ID, `{"name":"Branch"}`},
	} {
		if log[i].ResourceType != "connector_category" || log[i].ResourceID != want.id || string(log[i].Detail) != want.detail {
			t.Fatalf("event %d = %+v %s", i, log[i], log[i].Detail)
		}
	}
}

func TestConnectorCategoryLimitAPI(t *testing.T) {
	a := newAlertFixture(t)
	h := a.store.Handler()
	for i := range control.MaxCategories {
		if w := request(h, "POST", "/api/v1/connector-categories", a.admin, map[string]any{"name": fmt.Sprintf("folder %02d", i)}); w.Code != 201 {
			t.Fatalf("category %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	w := request(h, "POST", "/api/v1/connector-categories", a.admin, map[string]any{"name": "one too many"})
	refusedWith(t, w, 409, "too_many_categories")
}

func TestConnectorCategoriesInConnectorAPI(t *testing.T) {
	a := newAlertFixture(t)
	h := a.store.Handler()
	var work, other control.ConnectorCategory
	for category, name := range map[*control.ConnectorCategory]string{&work: "Work", &other: "Other"} {
		w := request(h, "POST", "/api/v1/connector-categories", a.admin, map[string]any{"name": name})
		if err := json.Unmarshal(w.Body.Bytes(), category); err != nil || w.Code != 201 {
			t.Fatalf("category: %d %s", w.Code, w.Body.String())
		}
	}

	// A tunnel can be created in a category; an unknown one creates nothing.
	w := request(h, "POST", "/api/v1/connectors", a.admin, map[string]any{"name": "edge-a", "category_id": work.ID})
	var created control.Connector
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || w.Code != 201 || created.CategoryID != work.ID {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	w = request(h, "POST", "/api/v1/connectors", a.admin, map[string]any{"name": "edge-b", "category_id": "m_missing"})
	refusedWith(t, w, 404, "category_not_found")
	w = request(h, "POST", "/api/v1/connectors", a.admin, map[string]any{"name": "edge-b"})
	var plain control.Connector
	if err := json.Unmarshal(w.Body.Bytes(), &plain); err != nil || w.Code != 201 || plain.CategoryID != "" || !strings.Contains(w.Body.String(), `"category_id":""`) {
		t.Fatalf("create without category: %d %s", w.Code, w.Body.String())
	}
	list := a.connectors(t)
	if len(list.Connectors) != 2 || len(list.Categories) != 2 || list.Categories[0].ID != other.ID || list.Categories[1].ID != work.ID {
		t.Fatalf("list = %+v", list)
	}
	if got := a.listedConnector(t, created.ID).CategoryID; got != work.ID {
		t.Fatalf("listed category = %q", got)
	}

	// Moving it, and taking it out.
	path := "/api/v1/connectors/" + created.ID
	w = request(h, "PATCH", path, a.admin, map[string]any{"category_id": other.ID})
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"category_id":"`+other.ID+`","id":"`+created.ID+`"}` {
		t.Fatalf("move: %d %s", w.Code, w.Body.String())
	}
	if got := a.listedConnector(t, created.ID).CategoryID; got != other.ID {
		t.Fatalf("listed category = %q", got)
	}
	w = request(h, "PATCH", path, a.admin, map[string]any{"category_id": ""})
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"category_id":"","id":"`+created.ID+`"}` || a.listedConnector(t, created.ID).CategoryID != "" {
		t.Fatalf("clear: %d %s", w.Code, w.Body.String())
	}
	w = request(h, "PATCH", path, a.admin, map[string]any{"category_id": "m_missing"})
	refusedWith(t, w, 404, "category_not_found")
	w = request(h, "PATCH", "/api/v1/connectors/m_missing", a.admin, map[string]any{"category_id": work.ID})
	refusedWith(t, w, 404, "connector_not_found")
	w = request(h, "PATCH", "/api/v1/connectors/m_missing", a.admin, map[string]any{"category_id": ""})
	refusedWith(t, w, 404, "connector_not_found")
	if w = request(h, "PATCH", path, "", map[string]any{"category_id": work.ID}); w.Code != 401 {
		t.Fatalf("unauthenticated: %d", w.Code)
	}
	if w = request(h, "PATCH", path, a.admin, map[string]any{"category_id": nil}); w.Code != 400 {
		t.Fatalf("null category: %d %s", w.Code, w.Body.String())
	}

	// Fields change together or not at all.
	if w = request(h, "PATCH", path, a.admin, map[string]any{"category_id": work.ID, "display_name": "Named"}); w.Code != 200 {
		t.Fatalf("all fields: %d %s", w.Code, w.Body.String())
	}
	before := a.listedConnector(t, created.ID)
	for name, body := range map[string]map[string]any{
		"bad description":  {"description": "bad\u0007", "category_id": other.ID, "display_name": "Changed"},
		"bad display name": {"display_name": strings.Repeat("x", control.MaxDisplayNameLength+1), "category_id": other.ID, "description": "Changed"},
		"unknown category": {"category_id": "m_missing", "display_name": "Changed", "description": "Changed"},
	} {
		w := request(h, "PATCH", path, a.admin, body)
		if w.Code != 400 && w.Code != 404 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
		if after := a.listedConnector(t, created.ID); after != before {
			t.Fatalf("%s changed the connector:\n before %+v\n after  %+v", name, before, after)
		}
	}

	// Deleting a category keeps its tunnels, uncategorized.
	if w = request(h, "DELETE", "/api/v1/connector-categories/"+work.ID, a.admin, nil); w.Code != 200 {
		t.Fatalf("delete category: %d %s", w.Code, w.Body.String())
	}
	list = a.connectors(t)
	if len(list.Connectors) != 2 || len(list.Categories) != 1 {
		t.Fatalf("list after delete = %+v", list)
	}
	if got := a.listedConnector(t, created.ID).CategoryID; got != "" {
		t.Fatalf("category after its deletion = %q", got)
	}
	// A categorized tunnel can still be deleted.
	if w = request(h, "PATCH", path, a.admin, map[string]any{"category_id": other.ID}); w.Code != 200 {
		t.Fatalf("file again: %d %s", w.Code, w.Body.String())
	}
	if w = request(h, "DELETE", path, a.admin, nil); w.Code != 204 {
		t.Fatalf("delete tunnel: %d %s", w.Code, w.Body.String())
	}
	if list = a.connectors(t); len(list.Connectors) != 1 || len(list.Categories) != 1 {
		t.Fatalf("list after deleting the tunnel = %+v", list)
	}

	log := a.auditLog(t)
	var categorized []control.AuditEvent
	for _, e := range log {
		if e.Action == "connector.categorize" {
			categorized = append(categorized, e)
		}
	}
	// Moved, cleared, then the all-fields request and the filing again.
	want := []string{
		`{"category":"Other","category_id":"` + other.ID + `"}`,
		`{"category":"","category_id":""}`,
		`{"category":"Work","category_id":"` + work.ID + `"}`,
		`{"category":"Other","category_id":"` + other.ID + `"}`,
	}
	if len(categorized) != len(want) {
		t.Fatalf("categorize events = %d, want %d: %v", len(categorized), len(want), actions(log))
	}
	for i, e := range categorized {
		if e.ResourceType != "connector" || e.ResourceID != created.ID || string(e.Detail) != want[i] {
			t.Fatalf("event %d = %+v %s", i, e, e.Detail)
		}
	}
	for _, e := range log {
		if e.Action == "connector.create" && e.ResourceID == created.ID && string(e.Detail) != `{"category_id":"`+work.ID+`","name":"edge-a"}` {
			t.Fatalf("create detail = %s", e.Detail)
		}
		if e.Action == "connector.create" && e.ResourceID == plain.ID && string(e.Detail) != `{"name":"edge-b"}` {
			t.Fatalf("create detail = %s", e.Detail)
		}
	}
}

// A write that fails partway leaves every field as it was, not only a
// request that is refused before writing.
func TestConnectorUpdateIsOneWrite(t *testing.T) {
	a := newAlertFixture(t)
	h := a.store.Handler()
	w := request(h, "POST", "/api/v1/connector-categories", a.admin, map[string]any{"name": "Work"})
	var work control.ConnectorCategory
	if err := json.Unmarshal(w.Body.Bytes(), &work); err != nil || w.Code != 201 {
		t.Fatalf("category: %d %s", w.Code, w.Body.String())
	}
	w = request(h, "POST", "/api/v1/connectors", a.admin, map[string]any{"name": "edge-a"})
	var created control.Connector
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	before := a.listedConnector(t, created.ID)
	raw, err := sql.Open("sqlite", filepath.Join(a.dir, "tunnel-control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`CREATE TRIGGER fail_description BEFORE UPDATE OF description ON connectors BEGIN SELECT RAISE(ABORT, 'disk trouble'); END`); err != nil {
		t.Fatal(err)
	}
	w = request(h, "PATCH", "/api/v1/connectors/"+created.ID, a.admin, map[string]any{"category_id": work.ID, "display_name": "Named", "description": "note"})
	refusedWith(t, w, 503, "persistence_failed")
	if after := a.listedConnector(t, created.ID); after != before {
		t.Fatalf("a failed write changed the connector:\n before %+v\n after  %+v", before, after)
	}
	for _, e := range a.auditLog(t) {
		if e.Action == "connector.categorize" || e.Action == "connector.rename" || e.Action == "connector.describe" {
			t.Fatalf("audited %s for a change that failed", e.Action)
		}
	}
}
