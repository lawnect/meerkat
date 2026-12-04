package outlet

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lawnect/meerkat/internal/control"
)

// observeTools are the tools of the observe and alerts files.
func observeTools() []mcpTool { return append(mcpObserveTools(), mcpAlertTools()...) }

func TestMCPObserveToolsAreWellFormed(t *testing.T) {
	tools := observeTools()
	if err := checkMCPCatalog(tools); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"get_access_metrics":          "GET /api/v1/observe/access-metrics",
		"get_latency":                 "GET /api/v1/observe/latency",
		"list_access_log":             "GET /api/v1/observe/access-log",
		"update_access_log_settings":  "PUT /api/v1/observe/access-log",
		"list_failure_log":            "GET /api/v1/observe/failure-log",
		"update_failure_log_settings": "PUT /api/v1/observe/failure-log",
		"list_request_log":            "GET /api/v1/observe/request-log",
		"update_request_log_settings": "PUT /api/v1/observe/request-log",
		"get_request_top":             "GET /api/v1/observe/request-log/top",
		"list_audit_log":              "GET /api/v1/audit",
		"get_alerts":                  "GET /api/v1/alerts",
		"update_alert_rules":          "PUT /api/v1/alerts/rules",
	}
	if len(tools) != len(want) {
		t.Errorf("%d tools, want %d", len(tools), len(want))
	}
	for _, tool := range tools {
		if route, ok := want[tool.Name]; !ok || tool.route() != route {
			t.Errorf("tool %s is for %q, want %q", tool.Name, tool.route(), route)
		}
		if n := len(tool.Description); n < 300 || n > 2000 {
			t.Errorf("tool %s: description is %d characters, want 300 to 2000", tool.Name, n)
		}
		if tool.write() != tool.Idempotent {
			t.Errorf("tool %s: idempotent %v, but writes %v", tool.Name, tool.Idempotent, tool.write())
		}
		// The three logs' settings turn recording off and cut retention; the rules don't delete anything.
		if tool.Destructive != strings.HasSuffix(tool.Name, "_log_settings") {
			t.Errorf("tool %s: destructive %v", tool.Name, tool.Destructive)
		}
		if tool.write() != (tool.Body != nil) {
			t.Errorf("tool %s: body %v for %s", tool.Name, tool.Body != nil, tool.Method)
		}
		// A download isn't a tool: nothing selects CSV or a zone for one.
		for _, p := range tool.Params {
			if p.Name == "format" || p.Name == "utc_offset" {
				t.Errorf("tool %s takes %q", tool.Name, p.Name)
			}
		}
	}
	// The body schemas name what decode requires.
	if got := fmt.Sprint(mcpToolByName(t, "update_alert_rules").Body["required"]); got != "[tunnel_down route_error dns_failure error_spike login rate_limit]" {
		t.Errorf("rules body requires %s", got)
	}
	if got := fmt.Sprint(mcpToolByName(t, "update_request_log_settings").Body["required"]); got != "[enabled max_mib retention_days]" {
		t.Errorf("settings body requires %s", got)
	}
}

func mcpToolByName(t *testing.T, name string) mcpTool {
	t.Helper()
	for _, tool := range mcpCatalog() {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("no tool %s", name)
	return mcpTool{}
}

// decodeLogView decodes the text of a log tool.
func decodeLogView[E any](t *testing.T, text string) logView[E] {
	t.Helper()
	var view logView[E]
	decodeTool(t, text, &view)
	if view.Entries == nil {
		t.Fatalf("entries is null: %s", text)
	}
	return view
}

// observedRequest is a public request from ip to host and path.
func observedRequest(ip, host, path string) *http.Request {
	r := httptest.NewRequest("GET", "https://"+host+path, nil)
	r.RemoteAddr = net.JoinHostPort(ip, "4000")
	return r
}

// newObserveFixture is newMCPFixture with the clock at the start of the
// current hour. The logs delete entries older than their retention by the
// wall clock, so entries stamped months ago, as the fixture's clock has them,
// would be gone before the test reads them. The keys and the session are
// issued again at the new time.
func newObserveFixture(t *testing.T) mcpFixture {
	t.Helper()
	m := newMCPFixture(t)
	m.clock.t = time.Now().UTC().Truncate(time.Hour)
	m.cookie = sessionCookie(t, request(m.store.Handler(), "POST", "/api/v1/session", "", adminLogin))
	m.store.background.Wait()
	m.key = m.issueKey(t, control.MCPWrite, []string{"192.0.2.0/24"}, 24)
	m.readKey = m.issueKey(t, control.MCPRead, []string{"192.0.2.1"}, 1)
	return m
}

func TestMCPObserveAndAlertTools(t *testing.T) {
	m := newObserveFixture(t)
	ctx := context.Background()
	now := m.clock.now()
	called := map[string]bool{}
	call := func(tool string, args map[string]any) (string, bool) {
		t.Helper()
		called[tool] = true
		return m.call(t, tool, args)
	}
	must := func(tool string, args map[string]any) string {
		t.Helper()
		called[tool] = true
		return m.mustCall(t, tool, args)
	}
	// refused calls a tool that must fail with an API error code.
	refused := func(what, tool string, args map[string]any, code string) {
		t.Helper()
		text, isError := call(tool, args)
		if !isError || !strings.Contains(text, `"code":"`+code+`"`) || !strings.HasPrefix(text, "HTTP 400") {
			t.Errorf("%s: %s = %q (error %v), want HTTP 400 %s", what, tool, text, isError, code)
		}
	}
	today := now.Truncate(24 * time.Hour)
	day := map[string]any{"unit": "day", "from": today.Format(time.RFC3339), "to": today.Add(24 * time.Hour).Format(time.RFC3339)}
	settings := func(enabled bool, mib, days int) map[string]any {
		return map[string]any{"body": map[string]any{"enabled": enabled, "max_mib": mib, "retention_days": days}}
	}
	logs := []struct {
		name         string
		list, update string
	}{
		{control.LogAccess, "list_access_log", "update_access_log_settings"},
		{control.LogFailures, "list_failure_log", "update_failure_log_settings"},
		{control.LogRequests, "list_request_log", "update_request_log_settings"},
	}

	// Every log is off until it is turned on, with its defaults.
	for _, l := range logs {
		var view logView[json.RawMessage]
		text := must(l.list, nil)
		decodeTool(t, text, &view)
		if view.Settings != control.DefaultLogSettings(l.name) || view.Settings.Enabled || !view.Available || view.Total != 0 || len(view.Entries) != 0 || !strings.Contains(text, `"entries":[]`) {
			t.Errorf("%s at first: %s", l.list, text)
		}
	}

	// Turning each log on saves and applies it, and reads back.
	updates := 0
	for i, l := range logs {
		mib, days := 32+i*16, 7+i
		var view logView[json.RawMessage]
		decodeTool(t, must(l.update, settings(true, mib, days)), &view)
		updates++
		if want := (control.LogSettings{Enabled: true, MaxMiB: mib, RetentionDays: days}); view.Settings != want || !view.Available {
			t.Errorf("%s answered %+v", l.update, view.Settings)
		}
		decodeTool(t, must(l.list, nil), &view)
		saved, err := m.db.LogSettings(ctx, l.name)
		if err != nil || saved != view.Settings || !saved.Enabled || saved.MaxMiB != mib || saved.RetentionDays != days {
			t.Errorf("%s: saved %+v (%v), listed %+v", l.name, saved, err, view.Settings)
		}
	}

	// What the logs keep, as the Outlet adds it.
	req := func(ip, host, path string) *http.Request {
		return m.store.evidenceRequest(observedRequest(ip, host, path))
	}
	m.store.logAccess(req("198.51.100.1", "app.example.com", "/a"), "app.example.com", "pol-1", accessDenied, "not_allowed", "alice@corp.example.com", "")
	m.store.logAccess(req("198.51.100.2", "app.example.com", "/b"), "app.example.com", "pol-1", accessChallenged, "no_session", "", "")
	m.store.logAccess(req("198.51.100.3", "app.example.com", "/c"), "app.example.com", "pol-2", accessPassed, "session", "bob@corp.example.com", "")
	m.store.logFailure(req("198.51.100.1", "app.example.com", "/boom"), "app.example.com", time.Time{}, failAppError, 500, "web")
	m.store.logFailure(req("198.51.100.2", "app.example.com", "/.env"), "app.example.com", time.Time{}, failBlocked, 403, "")
	m.store.logFailure(req("198.51.100.3", "other.example.com", "/"), "other.example.com", time.Time{}, failNoService, 503, "")
	for _, r := range []struct {
		ip, host, path, cause string
		status                int
	}{
		{"198.51.100.1", "app.example.com", "/x", "", 200},
		{"198.51.100.2", "app.example.com", "/x", "", 200},
		{"198.51.100.2", "app.example.com", "/missing", "", 404},
		{"198.51.100.1", "app.example.com", "/boom", failAppError, 500},
		{"198.51.100.3", "other.example.com", "/", "", 200},
	} {
		request := req(r.ip, r.host, r.path)
		record := recordOf(request)
		record.status, record.cause, record.service, record.bytes, record.outletUS, record.upstreamUS = r.status, r.cause, "web", 123, 200, 5000
		m.store.logRequest(request, r.host, time.Time{}, record)
	}

	t.Run("access log", func(t *testing.T) {
		list := func(args map[string]any) logView[accessEntry] {
			t.Helper()
			return decodeLogView[accessEntry](t, must("list_access_log", args))
		}
		all := list(nil)
		if all.Total != 3 || len(all.Entries) != 3 || all.SizeBytes <= 0 || all.Dropped != 0 || all.Suppressed != 0 {
			t.Fatalf("all: %+v", all)
		}
		newest := all.Entries[0]
		if newest.Host != "app.example.com" || newest.Policy != "pol-2" || newest.Decision != "passed" || newest.Reason != "session" || newest.Email != "bob@corp.example.com" || newest.Routine || newest.RequestID == "" || newest.Client != "198.51.100.3" || !newest.At.Equal(now) || newest.Method != "GET" {
			t.Errorf("newest = %+v", newest)
		}
		for filter, want := range map[string]struct {
			args  map[string]any
			total int
		}{
			"denied":    {map[string]any{"decision": "denied"}, 1},
			"policy":    {map[string]any{"policy": "pol-1"}, 2},
			"anonymous": {map[string]any{"who": "anonymous"}, 1},
			"named":     {map[string]any{"who": "named"}, 2},
			"search":    {map[string]any{"q": "ALICE"}, 1},
			"none":      {map[string]any{"q": "nobody"}, 0},
			"combined":  {map[string]any{"policy": "pol-1", "who": "named", "decision": "denied"}, 1},
		} {
			if view := list(want.args); view.Total != want.total || len(view.Entries) != want.total {
				t.Errorf("%s: total %d, %d entries, want %d", filter, view.Total, len(view.Entries), want.total)
			}
		}
		if view := list(map[string]any{"who": "anonymous"}); view.Entries[0].Decision != "challenged" || !view.Entries[0].Routine || view.Entries[0].Email != "" {
			t.Errorf("anonymous entry: %+v", view.Entries[0])
		}
		// Pages come newest first, and total counts them all.
		first, second := list(map[string]any{"per_page": 2}), list(map[string]any{"per_page": 2, "page": 2})
		if first.Total != 3 || len(first.Entries) != 2 || len(second.Entries) != 1 || second.Entries[0].ID >= first.Entries[1].ID || first.Entries[0].ID <= first.Entries[1].ID {
			t.Errorf("pages: %+v %+v", first.Entries, second.Entries)
		}
	})

	t.Run("failure log", func(t *testing.T) {
		list := func(args map[string]any) logView[failureEntry] {
			t.Helper()
			return decodeLogView[failureEntry](t, must("list_failure_log", args))
		}
		if all := list(nil); all.Total != 3 || all.Entries[0].Cause != failNoService || all.Entries[0].Status != 503 || all.Entries[0].Host != "other.example.com" || all.Entries[0].Routine {
			t.Errorf("all: %+v", all)
		}
		for filter, want := range map[string]struct {
			args  map[string]any
			total int
		}{
			"refused":     {map[string]any{"cause": "refused"}, 1},
			"service":     {map[string]any{"cause": "service"}, 2},
			"one cause":   {map[string]any{"cause": "app_error"}, 1},
			"host":        {map[string]any{"host": "other.example.com"}, 1},
			"cause, host": {map[string]any{"cause": "service", "host": "app.example.com"}, 1},
			"search":      {map[string]any{"q": "/boom"}, 1},
		} {
			if view := list(want.args); view.Total != want.total || len(view.Entries) != want.total {
				t.Errorf("%s: total %d, %d entries, want %d", filter, view.Total, len(view.Entries), want.total)
			}
		}
		if blocked := list(map[string]any{"cause": "blocked"}).Entries[0]; !blocked.Routine || blocked.Status != 403 || blocked.Path != "/.env" || blocked.Client != "198.51.100.2" {
			t.Errorf("blocked: %+v", blocked)
		}
		if appError := list(map[string]any{"cause": "app_error"}).Entries[0]; appError.Routine || appError.Service != "web" || appError.Status != 500 {
			t.Errorf("app error: %+v", appError)
		}
	})

	t.Run("request log", func(t *testing.T) {
		list := func(args map[string]any) logView[requestEntry] {
			t.Helper()
			return decodeLogView[requestEntry](t, must("list_request_log", args))
		}
		all := list(nil)
		if all.Total != 5 || len(all.Entries) != 5 || all.Entries[0].Host != "other.example.com" {
			t.Fatalf("all: %+v", all)
		}
		missing := list(map[string]any{"class": "4xx"})
		if missing.Total != 1 || missing.Entries[0].Path != "/missing" || missing.Entries[0].Status != 404 || missing.Entries[0].Class != "4xx" || !missing.Entries[0].Routine ||
			missing.Entries[0].Source != "198.51.100.2" || missing.Entries[0].Bytes != 123 || missing.Entries[0].OutletUS != 200 || missing.Entries[0].UpstreamUS != 5000 || missing.Entries[0].Service != "web" {
			t.Errorf("4xx: %+v", missing)
		}
		for filter, want := range map[string]struct {
			args  map[string]any
			total int
		}{
			"5xx":      {map[string]any{"class": "5xx"}, 1},
			"2xx":      {map[string]any{"class": "2xx"}, 3},
			"host":     {map[string]any{"host": "other.example.com"}, 1},
			"path":     {map[string]any{"path": "/x"}, 2},
			"source":   {map[string]any{"source": "198.51.100.2"}, 2},
			"search":   {map[string]any{"q": "boom"}, 1},
			"combined": {map[string]any{"class": "2xx", "source": "198.51.100.2"}, 1},
		} {
			if view := list(want.args); view.Total != want.total || len(view.Entries) != want.total {
				t.Errorf("%s: total %d, %d entries, want %d", filter, view.Total, len(view.Entries), want.total)
			}
		}
		if last := list(map[string]any{"per_page": 2, "page": 3}); last.Total != 5 || len(last.Entries) != 1 || last.Entries[0].Path != "/x" {
			t.Errorf("last page: %+v", last)
		}
	})

	t.Run("request top", func(t *testing.T) {
		type topView struct {
			Settings  control.LogSettings `json:"settings"`
			Available bool                `json:"available"`
			From      *time.Time          `json:"from"`
			Total     int                 `json:"total"`
			Rows      []requestTopRow     `json:"rows"`
		}
		top := func(args map[string]any) topView {
			t.Helper()
			var view topView
			decodeTool(t, must("get_request_top", args), &view)
			if view.Rows == nil || !view.Available || !view.Settings.Enabled {
				t.Fatalf("top %v: %+v", args, view)
			}
			return view
		}
		endpoints := top(nil)
		if endpoints.Total != 4 || len(endpoints.Rows) != 4 || endpoints.From == nil || !endpoints.From.Equal(now.Add(-24*time.Hour)) {
			t.Fatalf("endpoints: %+v", endpoints)
		}
		if first := endpoints.Rows[0]; first.Host != "app.example.com" || first.Path != "/x" || first.Requests != 2 || first.Distinct != 2 || first.ClientErrors != 0 || first.ServerErrors != 0 || first.Client != "" || !first.LastAt.Equal(now) {
			t.Errorf("first endpoint: %+v", first)
		}
		boom := top(map[string]any{"sort": "server_errors.desc", "period": "1h"}).Rows[0]
		if boom.Path != "/boom" || boom.ServerErrors != 1 || boom.Requests != 1 {
			t.Errorf("most 5xx: %+v", boom)
		}
		clients := top(map[string]any{"by": "client", "period": "7d", "sort": "distinct.desc"})
		if clients.Total != 3 || clients.Rows[0].Client == "" || clients.Rows[0].Host != "" || clients.Rows[0].Distinct != 2 {
			t.Errorf("clients: %+v", clients)
		}
		if view := top(map[string]any{"by": "client", "period": "all", "sort": "requests.desc", "per_page": 1, "page": 3}); view.From != nil || view.Total != 3 || len(view.Rows) != 1 || view.Rows[0].Client != "198.51.100.3" || view.Rows[0].Requests != 1 {
			t.Errorf("all, last page: %+v", view)
		}
		if view := top(map[string]any{"host": "other.example.com", "period": "30d"}); view.Total != 1 || view.Rows[0].Host != "other.example.com" {
			t.Errorf("host filter: %+v", view)
		}
		if view := top(map[string]any{"q": "nothing like this"}); view.Total != 0 || len(view.Rows) != 0 {
			t.Errorf("search: %+v", view)
		}
	})

	t.Run("access metrics and latency", func(t *testing.T) {
		m.store.countAccess("pol-1", accessDenied)
		m.store.countAccess("pol-1", accessDenied)
		m.store.countAccess("pol-2", accessPassed)
		m.store.countAccess("pol-2", accessChallenged)
		var series control.AccessSeries
		decodeTool(t, must("get_access_metrics", day), &series)
		if series.Unit != "day" || len(series.Buckets) != 1 || series.Buckets[0].Start != today.Format(time.RFC3339) ||
			series.Buckets[0].AccessCounts != (control.AccessCounts{Passed: 1, Challenged: 1, Denied: 2}) ||
			series.Policies["pol-1"] != (control.AccessCounts{Denied: 2}) || series.Policies["pol-2"] != (control.AccessCounts{Passed: 1, Challenged: 1}) {
			t.Errorf("day series: %+v", series)
		}
		// By hour in the zone asked for: the starts carry its offset.
		seoul, err := time.LoadLocation("Asia/Seoul")
		if err != nil {
			t.Skipf("no time zone data: %v", err)
		}
		decodeTool(t, must("get_access_metrics", map[string]any{"unit": "hour", "from": now.Add(-30 * time.Minute).Format(time.RFC3339), "to": now.Add(2 * time.Hour).Format(time.RFC3339), "tz": "Asia/Seoul"}), &series)
		if len(series.Buckets) != 3 || series.Buckets[1].Start != now.In(seoul).Format(time.RFC3339) || series.Buckets[1].Denied != 2 || series.Buckets[0].Denied != 0 || series.Buckets[2].Passed != 0 {
			t.Errorf("hour series: %+v", series)
		}

		m.store.countLatencies(20*time.Millisecond, 100*time.Millisecond)
		m.store.countLatencies(40*time.Millisecond, 300*time.Millisecond)
		var latency control.LatencySeries
		decodeTool(t, must("get_latency", day), &latency)
		if latency.Unit != "day" || len(latency.Buckets) != 1 || latency.Outlet.Count != 2 || latency.Outlet.AvgMS != 30 || latency.Upstream.Count != 2 || latency.Upstream.AvgMS != 200 ||
			latency.Upstream.P95MS <= latency.Upstream.P50MS || latency.Buckets[0].Outlet != latency.Outlet || latency.Buckets[0].Upstream != latency.Upstream {
			t.Errorf("latency: %+v", latency)
		}
		earlier := today.AddDate(-1, 0, 0)
		decodeTool(t, must("get_latency", map[string]any{"unit": "month", "from": earlier.Format(time.RFC3339), "to": earlier.Add(24 * time.Hour).Format(time.RFC3339), "tz": "UTC"}), &latency)
		if len(latency.Buckets) != 1 || latency.Outlet != (control.LatencyStats{}) || latency.Buckets[0].Start != time.Date(earlier.Year(), earlier.Month(), 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339) {
			t.Errorf("an earlier month: %+v", latency)
		}
	})

	t.Run("log settings", func(t *testing.T) {
		for _, l := range logs {
			// Turning a log off keeps what it holds listed, and the other limits as saved.
			var view logView[json.RawMessage]
			decodeTool(t, must(l.update, settings(false, 64, 30)), &view)
			updates++
			if want := (control.LogSettings{MaxMiB: 64, RetentionDays: 30}); view.Settings != want || view.Total == 0 {
				t.Errorf("%s off: %+v", l.update, view)
			}
			saved, err := m.db.LogSettings(ctx, l.name)
			if err != nil || saved != view.Settings {
				t.Errorf("%s saved %+v (%v)", l.name, saved, err)
			}
			// The limits are the console's: 16 MiB to 4 GiB, 1 to 365 days.
			for what, body := range map[string]map[string]any{
				"too small":   settings(true, 15, 30)["body"].(map[string]any),
				"too large":   settings(true, 4097, 30)["body"].(map[string]any),
				"no days":     settings(true, 64, 0)["body"].(map[string]any),
				"over a year": settings(true, 64, 366)["body"].(map[string]any),
				"missing":     {"enabled": true, "max_mib": 64},
				"nothing":     {},
				"unknown":     {"enabled": true, "max_mib": 64, "retention_days": 30, "format": "csv"},
				"wrong type":  {"enabled": "yes", "max_mib": 64, "retention_days": 30},
			} {
				code := "invalid_log_settings"
				if len(body) != 3 || what == "unknown" || what == "wrong type" {
					code = "invalid_request"
				}
				refused(l.name+" "+what, l.update, map[string]any{"body": body}, code)
			}
			if kept, err := m.db.LogSettings(ctx, l.name); err != nil || kept != saved {
				t.Errorf("%s: a refused change left %+v (%v)", l.name, kept, err)
			}
		}
		// The settings can be read back as they were left.
		if view := decodeLogView[accessEntry](t, must("list_access_log", nil)); view.Settings != (control.LogSettings{MaxMiB: 64, RetentionDays: 30}) || view.Total != 3 {
			t.Errorf("access log after: %+v", view)
		}
	})

	t.Run("alerts", func(t *testing.T) {
		m.configureTelegram(t, true)
		text := must("get_alerts", nil)
		var view alertsResponse
		decodeTool(t, text, &view)
		if view.Rules != control.DefaultAlertRules() || !view.Telegram.Configured || !view.Telegram.Enabled || view.Telegram.ChatID != "123456" || view.Telegram.VerifiedAt == nil || view.Events == nil || view.LoginSecondFactor {
			t.Fatalf("alerts: %s", text)
		}
		// The bot token never leaves; only its last four characters do.
		if view.Telegram.TokenHint != testBotToken[len(testBotToken)-4:] || strings.Contains(text, testBotToken) || strings.Contains(text, "bot_token") || strings.Contains(text, "AAExample") {
			t.Errorf("alerts show the token: %s", text)
		}
		// Change one threshold, send the whole rules back.
		rules := view.Rules
		rules.ErrorSpike.ThresholdPercent = 2.5
		rules.RouteError.Enabled = false
		var updated alertsResponse
		decodeTool(t, must("update_alert_rules", map[string]any{"body": rules}), &updated)
		if updated.Rules != rules || updated.Rules.ErrorSpike.ThresholdPercent != 2.5 || updated.Rules.RouteError.Enabled || updated.Rules.TunnelDown != control.DefaultAlertRules().TunnelDown {
			t.Errorf("updated: %+v", updated.Rules)
		}
		decodeTool(t, must("get_alerts", nil), &view)
		if view.Rules != rules {
			t.Errorf("read back: %+v", view.Rules)
		}
		if stored, err := m.db.AlertRules(ctx); err != nil || stored != rules {
			t.Errorf("stored: %+v (%v)", stored, err)
		}
		changes := 1

		// A script that only knows the first six rules leaves the others as saved.
		var older map[string]any
		raw, _ := json.Marshal(rules)
		_ = json.Unmarshal(raw, &older)
		for _, key := range []string{"service_down", "latency", "outlet_restart", "disk_low", "memory_low", "tunnel_unstable"} {
			delete(older, key)
		}
		older["tunnel_down"] = map[string]any{"enabled": true, "after_minutes": 7}
		decodeTool(t, must("update_alert_rules", map[string]any{"body": older}), &updated)
		changes++
		rules.TunnelDown.AfterMinutes = 7
		if updated.Rules != rules {
			t.Errorf("without the later rules: %+v", updated.Rules)
		}

		// Refused: a rule taken whole with a field missing, a key out of range, a key left out.
		bad := func(what, code string, mutate func(map[string]any)) {
			t.Helper()
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mutate(body)
			refused(what, "update_alert_rules", map[string]any{"body": body}, code)
		}
		bad("partial rule", "invalid_alert_rules", func(b map[string]any) { b["tunnel_down"] = map[string]any{"enabled": true} })
		bad("minutes over a day", "invalid_alert_rules", func(b map[string]any) {
			b["service_down"] = map[string]any{"enabled": true, "after_minutes": 1441}
		})
		bad("percent over 100", "invalid_alert_rules", func(b map[string]any) {
			b["error_spike"] = map[string]any{"enabled": true, "threshold_percent": 101, "min_requests": 50}
		})
		bad("reconnects under two", "invalid_alert_rules", func(b map[string]any) {
			b["tunnel_unstable"] = map[string]any{"enabled": false, "min_reconnects": 1}
		})
		// The sign-in alert stays with the console.
		var off map[string]any
		_ = json.Unmarshal(raw, &off)
		off["login"] = map[string]any{"enabled": false}
		if text, isError := call("update_alert_rules", map[string]any{"body": off}); !isError || !strings.HasPrefix(text, "HTTP 403") || !strings.Contains(text, "mcp_sign_in_alert") {
			t.Errorf("sign-in alert off: %q", text)
		}
		bad("a required key left out", "invalid_request", func(b map[string]any) { delete(b, "rate_limit") })
		bad("a required key null", "invalid_request", func(b map[string]any) { b["login"] = nil })
		bad("an unknown rule", "invalid_request", func(b map[string]any) { b["telegram"] = map[string]any{"enabled": true} })
		if stored, err := m.db.AlertRules(ctx); err != nil || stored != rules {
			t.Errorf("a refused change left %+v (%v)", stored, err)
		}
		if text, isError := call("update_alert_rules", map[string]any{}); !isError || !strings.Contains(text, `missing argument "body"`) {
			t.Errorf("no body: %q %v", text, isError)
		}

		// What the Outlet recorded for the rules and for the logs, through MCP.
		m.store.journal.flush()
		audit := func(args map[string]any) auditPage {
			t.Helper()
			var page auditPage
			decodeTool(t, must("list_audit_log", args), &page)
			if page.Events == nil {
				t.Fatalf("events is null for %v", args)
			}
			return page
		}
		ruleEvents := audit(map[string]any{"action": "alert_rules.update"})
		if ruleEvents.Total != changes || len(ruleEvents.Events) != changes {
			t.Fatalf("rule changes: %+v", ruleEvents)
		}
		e := ruleEvents.Events[0]
		if e.Source != "mcp" || e.ActorEmail == nil || *e.ActorEmail != "admin@example.com" || e.IP != nil || e.ResourceType != "alert_rules" || e.ResourceID != "rules" ||
			!strings.Contains(string(e.Detail), `"mcp_key":"test write"`) || !strings.Contains(string(e.Detail), `"mcp_key_id":"`) || !strings.Contains(string(e.Detail), `"threshold_percent":2.5`) {
			t.Errorf("rule change entry: %+v %s", e, e.Detail)
		}
		logEvents := audit(map[string]any{"action": "observe.", "limit": 100})
		if logEvents.Total != updates || len(logEvents.Events) != updates {
			t.Fatalf("log settings changes: want %d, got %+v", updates, logEvents)
		}
		for _, e := range logEvents.Events {
			if e.Action != "observe.log_settings" || e.Source != "mcp" || !strings.Contains(string(e.Detail), `"mcp_key":"test write"`) || !strings.Contains(string(e.Detail), `"max_mib"`) {
				t.Errorf("log settings entry: %+v %s", e, e.Detail)
			}
		}
		// Search finds what was done through MCP, and the pages add up.
		if found := audit(map[string]any{"q": "mcp_key", "limit": 2}); found.Total < changes+updates || len(found.Events) != 2 {
			t.Errorf("search: %d of %d", len(found.Events), found.Total)
		}
		one, next := audit(map[string]any{"limit": 1}), audit(map[string]any{"limit": 1, "offset": 1})
		if len(one.Events) != 1 || len(next.Events) != 1 || one.Events[0].ID == next.Events[0].ID || one.Total != next.Total || one.Total < changes+updates {
			t.Errorf("paging: %+v %+v", one, next)
		}
		if none := audit(map[string]any{"action": "no.such.action"}); none.Total != 0 || len(none.Events) != 0 {
			t.Errorf("no such action: %+v", none)
		}
		if none := audit(map[string]any{"action": "observe.", "q": "nothing like this"}); none.Total != 0 {
			t.Errorf("action and search: %+v", none)
		}
		// Nothing in the answers carries a key's value.
		if text := must("list_audit_log", map[string]any{"limit": 200}); strings.Contains(text, m.key) || strings.Contains(text, "meerkat_mcp_") {
			t.Errorf("the audit log shows a key's value")
		}
	})

	t.Run("refusals", func(t *testing.T) {
		refused("a decision that isn't one", "list_access_log", map[string]any{"decision": "maybe"}, "invalid_log_filter")
		refused("who", "list_access_log", map[string]any{"who": "everyone"}, "invalid_log_filter")
		refused("a page of none", "list_access_log", map[string]any{"page": 0}, "invalid_log_filter")
		refused("a page of 500", "list_failure_log", map[string]any{"per_page": 500}, "invalid_log_filter")
		refused("a cause that isn't one", "list_failure_log", map[string]any{"cause": "oops"}, "invalid_log_filter")
		refused("a class that isn't one", "list_request_log", map[string]any{"class": "6xx"}, "invalid_log_filter")
		refused("a long search", "list_request_log", map[string]any{"q": strings.Repeat("a", 129)}, "invalid_log_filter")
		refused("a page that isn't a number", "list_request_log", map[string]any{"page": "next"}, "invalid_log_filter")
		refused("a tally by nothing", "get_request_top", map[string]any{"by": "agent"}, "invalid_log_filter")
		refused("a tally of a fortnight", "get_request_top", map[string]any{"period": "14d"}, "invalid_log_filter")
		refused("a sort with no direction", "get_request_top", map[string]any{"sort": "requests"}, "invalid_log_filter")
		refused("a sort by nothing", "get_request_top", map[string]any{"sort": "agent.asc"}, "invalid_log_filter")
		refused("minutes", "get_access_metrics", map[string]any{"unit": "minute", "from": "2026-10-26T00:00:00Z", "to": "2026-10-26T01:00:00Z"}, "invalid_usage_range")
		refused("a reversed range", "get_access_metrics", map[string]any{"unit": "day", "from": "2026-10-27T00:00:00Z", "to": "2026-10-26T00:00:00Z"}, "invalid_usage_range")
		refused("a range that isn't a time", "get_latency", map[string]any{"unit": "day", "from": "yesterday", "to": "2026-10-26T00:00:00Z"}, "invalid_usage_range")
		refused("a zone that isn't one", "get_latency", map[string]any{"unit": "day", "from": "2026-10-26T00:00:00Z", "to": "2026-10-27T00:00:00Z", "tz": "Nowhere/Land"}, "invalid_usage_range")
		refused("too many buckets", "get_latency", map[string]any{"unit": "hour", "from": "2026-01-01T00:00:00Z", "to": "2026-12-31T00:00:00Z"}, "invalid_usage_range")
		for what, args := range map[string]map[string]any{"limit zero": {"limit": 0}, "limit over 200": {"limit": 201}, "limit not a number": {"limit": "many"}, "offset below zero": {"offset": -1}, "long action": {"action": strings.Repeat("a", 65)}, "long search": {"q": strings.Repeat("a", 129)}} {
			refused(what, "list_audit_log", args, "invalid_audit_query")
		}
		// An argument the tool doesn't have, or doesn't have yet, is refused before any call.
		for tool, args := range map[string]map[string]any{
			"get_latency":      {"from": "2026-10-26T00:00:00Z", "to": "2026-10-27T00:00:00Z"},
			"list_access_log":  {"format": "csv"},
			"get_request_top":  {"format": "csv"},
			"list_audit_log":   {"utc_offset": 540},
			"get_alerts":       {"limit": 5},
			"list_request_log": {"body": map[string]any{}},
		} {
			if text, isError := call(tool, args); !isError || !strings.Contains(text, "argument") || strings.HasPrefix(text, "HTTP") {
				t.Errorf("%s(%v) = %q, %v", tool, args, text, isError)
			}
		}
	})

	t.Run("a read key", func(t *testing.T) {
		for _, tool := range observeTools() {
			if tool.write() {
				continue
			}
			args := map[string]any{}
			if tool.Name == "get_access_metrics" || tool.Name == "get_latency" {
				args = day
			}
			if text, isError := m.callWith(t, m.readKey, tool.Name, args); isError {
				t.Errorf("%s with a read key: %s", tool.Name, text)
			}
			called[tool.Name] = true
		}
	})

	for _, tool := range observeTools() {
		if !called[tool.Name] {
			t.Errorf("tool %s was never called", tool.Name)
		}
	}
}
