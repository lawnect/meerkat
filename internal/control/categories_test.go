package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// A database from before categories keeps its tunnels, all uncategorized, and
// an older release can still write to the migrated tables.
func TestCategoryMigrationKeepsConnectors(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "control.db")
	all := migrations
	categories := slices.IndexFunc(all, func(m migration) bool { return m.version == 19 })
	if categories < 0 {
		t.Fatal("no categories migration")
	}
	migrations = all[:categories]
	db, err := Open(ctx, path)
	if err != nil {
		migrations = all
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.db.ExecContext(ctx, `INSERT INTO connectors(id, name, description, status, created_at) VALUES ('c1', 'edge-a', 'note', 'active', ?), ('c2', 'edge-b', '', 'draft', ?)`, now, now)
	if version, versionErr := db.Version(ctx); err == nil && (versionErr != nil || version != 18) {
		err = fmt.Errorf("version before = %d, %v", version, versionErr)
	}
	db.Close()
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if version, err := db.Version(ctx); err != nil || version != all[len(all)-1].version {
		t.Fatalf("version = %d, %v", version, err)
	}
	connectors, err := db.ListConnectors(ctx)
	if err != nil || len(connectors) != 2 {
		t.Fatalf("connectors = %+v, %v", connectors, err)
	}
	for _, c := range connectors {
		if c.CategoryID != "" || (c.ID == "c1" && c.Description != "note") {
			t.Fatalf("connector = %+v", c)
		}
	}
	if categories, err := db.ListConnectorCategories(ctx); err != nil || categories == nil || len(categories) != 0 {
		t.Fatalf("categories = %#v, %v", categories, err)
	}
	// What 0.9.0 would run: it knows neither the table nor the column.
	if _, err := db.db.ExecContext(ctx, `INSERT INTO connectors(id, name, status, created_at) VALUES ('c3', 'edge-c', 'draft', ?)`, now); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeCategoryName(t *testing.T) {
	for raw, want := range map[string]string{"  Home lab ": "Home lab", "집": "집", strings.Repeat("가", MaxCategoryNameLength): strings.Repeat("가", MaxCategoryNameLength)} {
		if got, ok := NormalizeCategoryName(raw); !ok || got != want {
			t.Errorf("NormalizeCategoryName(%q) = %q, %v", raw, got, ok)
		}
	}
	if got, ok := NormalizeCategoryName("e\u0301quipe \u2764\ufe0f"); !ok || got != "\u00e9quipe \u2764\ufe0f" {
		t.Errorf("marks after a letter, composed = %q, %v", got, ok)
	}
	// Decomposed Hangul, as macOS keeps it in file names, is three code
	// points a syllable: counted after composing, the longest name fits.
	long := strings.Repeat("한", MaxCategoryNameLength)
	if got, ok := NormalizeCategoryName(" " + norm.NFD.String(long) + " "); !ok || got != long {
		t.Errorf("decomposed Hangul = %q, %v", got, ok)
	}
	if got, ok := NormalizeCategoryName("가\u3164나"); !ok || got != "가\u3164나" {
		t.Errorf("a filler between visible letters = %q, %v", got, ok)
	}
	if got, ok := NormalizeCategoryName("dev \U0001F468\u200d\U0001F4BB"); !ok || got != "dev \U0001F468\u200d\U0001F4BB" {
		t.Errorf("an emoji joined with U+200D = %q, %v", got, ok)
	}
	for _, raw := range []string{"", "   ", "tab\there", "line\nbreak", "bell\a", strings.Repeat("a", MaxCategoryNameLength+1), "bad\xffutf8",
		"\u200b", "\ufeff\u200b", "a\u2028b", "a\u2029b", "work\u202e", "\u2066home\u2069", "a\u200fb", "\u2060", "\u3164", "\u3164\u3164", "\uffa0", "\u115f\u1160", "\u2800", "\u0301", "\ufe0f", "\u0301\ufe0f"} {
		if got, ok := NormalizeCategoryName(raw); ok {
			t.Errorf("NormalizeCategoryName(%q) = %q, want refused", raw, got)
		}
	}
}

func TestConnectorCategoryLifecycle(t *testing.T) {
	ctx := context.Background()
	db := openRouting(t)
	if categories, err := db.ListConnectorCategories(ctx); err != nil || categories == nil || len(categories) != 0 {
		t.Fatalf("empty = %#v, %v", categories, err)
	}
	work, err := db.CreateConnectorCategory(ctx, "  work ")
	if err != nil || work.Name != "work" || work.ID == "" || work.CreatedAt.IsZero() {
		t.Fatalf("work = %+v, %v", work, err)
	}
	if _, err := db.CreateConnectorCategory(ctx, "WORK"); !errors.Is(err, ErrCategoryExists) {
		t.Fatalf("duplicate = %v", err)
	}
	// Case is ignored in every script, not only ASCII as COLLATE NOCASE does.
	for _, pair := range [][2]string{{"Ärzte", "äRZTE"}, {"Équipe", "équipe"}, {"Работа", "работа"}} {
		first, err := db.CreateConnectorCategory(ctx, pair[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.CreateConnectorCategory(ctx, pair[1]); !errors.Is(err, ErrCategoryExists) {
			t.Fatalf("%q after %q = %v", pair[1], pair[0], err)
		}
		if _, err := db.DeleteConnectorCategory(ctx, first.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"", "  ", "tab\there", strings.Repeat("x", MaxCategoryNameLength+1)} {
		if _, err := db.CreateConnectorCategory(ctx, bad); !errors.Is(err, ErrInvalidCategoryName) {
			t.Fatalf("create %q = %v", bad, err)
		}
	}
	home, err := db.CreateConnectorCategory(ctx, "Home")
	if err != nil {
		t.Fatal(err)
	}
	apple, err := db.CreateConnectorCategory(ctx, "apple")
	if err != nil {
		t.Fatal(err)
	}
	categories, err := db.ListConnectorCategories(ctx)
	if err != nil || len(categories) != 3 || categories[0].ID != apple.ID || categories[1].ID != home.ID || categories[2].ID != work.ID {
		t.Fatalf("ordered by name, ignoring case: %+v, %v", categories, err)
	}

	renamed, err := db.RenameConnectorCategory(ctx, work.ID, " Office ")
	if err != nil || renamed.ID != work.ID || renamed.Name != "Office" || !renamed.CreatedAt.Equal(work.CreatedAt) {
		t.Fatalf("renamed = %+v, %v", renamed, err)
	}
	if renamed, err = db.RenameConnectorCategory(ctx, renamed.ID, "OFFICE"); err != nil || renamed.Name != "OFFICE" {
		t.Fatalf("changing only the case of its own name = %+v, %v", renamed, err)
	}
	if _, err := db.RenameConnectorCategory(ctx, work.ID, "home"); !errors.Is(err, ErrCategoryExists) {
		t.Fatalf("rename onto another = %v", err)
	}
	if _, err := db.RenameConnectorCategory(ctx, work.ID, ""); !errors.Is(err, ErrInvalidCategoryName) {
		t.Fatalf("rename to empty = %v", err)
	}
	if _, err := db.RenameConnectorCategory(ctx, "m_missing", "Anything"); !errors.Is(err, ErrCategoryNotFound) {
		t.Fatalf("rename missing = %v", err)
	}
	if categories, err = db.ListConnectorCategories(ctx); err != nil || len(categories) != 3 || categories[1].Name != "Home" || categories[2].Name != "OFFICE" {
		t.Fatalf("after failed renames: %+v, %v", categories, err)
	}

	deleted, err := db.DeleteConnectorCategory(ctx, home.ID)
	if err != nil || deleted.ID != home.ID || deleted.Name != "Home" {
		t.Fatalf("deleted = %+v, %v", deleted, err)
	}
	if _, err := db.DeleteConnectorCategory(ctx, home.ID); !errors.Is(err, ErrCategoryNotFound) {
		t.Fatalf("delete again = %v", err)
	}
	// The name is free again.
	if _, err := db.CreateConnectorCategory(ctx, "home"); err != nil {
		t.Fatal(err)
	}
}

// Names that read the same are one name: composed or decomposed, in a
// compatibility form, folded case, with characters that draw nothing, or
// with spaces a page shows as one.
func TestCategoryNamesThatReadTheSame(t *testing.T) {
	ctx := context.Background()
	db := openRouting(t)
	for _, pair := range [][2]string{
		{"한글 팀", norm.NFD.String("한글 팀")}, {norm.NFD.String("Équipe"), "équipe"}, {"Dev", "Ｄｅｖ"}, {"Straße", "STRASSE"},
		{"Ops", "Ops\u200b"}, {"Ops", "O\u00adps"}, {"Dev Ops", "Dev  Ops"}, {"Dev Ops", "Dev\u00a0Ops"}, {"Dev Ops", "Dev\u3000Ops"},
		{"\u2764 Team", "\u2764\ufe0f Team"}, {"가 나", "가\u3164나"}, {"가 나", "가\u2800나"}, {"가나", "가\u115f나"}, {"Ops", "Ops\ufff9"}, {"Ops", "Ops\U000E0041"},
		{"DevOps", "Dev\u200dOps"}, {"\U0001F3F4 Team", "\U0001F3F4\U000E0067\U000E0062 Team"}, {"\U0001F3F3\ufe0f\u200d\U0001F308", "\U0001F3F3\u200d\U0001F308"},
		{"ᏣᎳᎩ", strings.ToLower("ᏣᎳᎩ")}, {"テスト", "ﾃｽﾄ"}, {"ㄱ팀", "\uffa1팀"},
	} {
		first, err := db.CreateConnectorCategory(ctx, pair[0])
		if err != nil {
			t.Fatalf("%q: %v", pair[0], err)
		}
		if _, err := db.CreateConnectorCategory(ctx, pair[1]); !errors.Is(err, ErrCategoryExists) {
			t.Errorf("%q after %q = %v", pair[1], pair[0], err)
		}
		if _, err := db.RenameConnectorCategory(ctx, first.ID, pair[1]); err != nil {
			t.Errorf("renaming %q to %q, its own name read the same = %v", pair[0], pair[1], err)
		}
		if _, err := db.DeleteConnectorCategory(ctx, first.ID); err != nil {
			t.Fatal(err)
		}
	}
	// Nor are names that read differently, which NFKC would join.
	england, scotland := "\U0001F3F4\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", "\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F"
	for _, pair := range [][2]string{{"한글", "한굴"}, {"1팀", "2팀"}, {"Ops", "Ops 2"}, {"Dev", "De v"}, {"ㄱㅏ", "가"}, {"①번", "1번"}, {england, scotland},
		{"나다", "나\u3164다"}, {"\U0001F469\u200d\U0001F680", "\U0001F469\U0001F680"}, {"\U0001F3F4 깃발", england + " 깃발"}} {
		for _, name := range pair {
			if _, err := db.CreateConnectorCategory(ctx, name); err != nil {
				t.Fatalf("%q: %v", name, err)
			}
		}
	}
	team, err := db.CreateConnectorCategory(ctx, norm.NFD.String("한글 팀"))
	if err != nil || team.Name != "한글 팀" {
		t.Fatalf("stored composed = %q, %v", team.Name, err)
	}
	if renamed, err := db.RenameConnectorCategory(ctx, team.ID, norm.NFD.String("새 팀")); err != nil || renamed.Name != "새 팀" {
		t.Fatalf("renamed composed = %q, %v", renamed.Name, err)
	}
}

// Categories an older release saved as typed and keyed by strings.ToLower
// (0.10.0, also again after a rollback) are brought to NFC and today's
// keys. Of names that now read the same, the one already stored that way
// keeps it, else the oldest, and the others get a number that fits the
// limit without splitting a flag, written to the audit log as the Outlet's.
// A failed run changes nothing, and a settled database is only read.
// Tunnels keep their categories.
func TestNormalizeCategoryNames(t *testing.T) {
	ctx := context.Background()
	db := openRouting(t)
	nukta := strings.Repeat("\u0958", MaxCategoryNameLength) // composing doubles its length
	korea := strings.Repeat("a", 27) + "\U0001F1F0\U0001F1F7"
	saved := []struct{ id, name, created string }{
		{"a", norm.NFD.String("한글"), "2026-12-01T00:00:00.5Z"},
		// t1 was created after t0, though its time sorts first as text.
		{"t0", "Ｑ", "2026-12-01T00:00:00.1Z"},
		{"t1", "Ｑ\u200b", "2026-12-01T00:00:00.12Z"},
		{"b", "Dev", "2026-12-01T00:00:01Z"},
		{"c", "Ｄｅｖ", "2026-12-01T00:00:02Z"},
		{"d", "Straße", "2026-12-01T00:00:03Z"},
		{"e", "Plain", "2026-12-01T00:00:04Z"},
		{"f", "한글", "2026-12-01T00:00:05Z"},
		{"g", "Ｉ", "2026-12-01T00:00:06Z"},
		{"h", "İ", "2026-12-01T00:00:07Z"},
		{"x", nukta, "2026-12-01T00:00:08Z"},
		{"y", strings.Repeat("Ｚ", MaxCategoryNameLength), "2026-12-01T00:00:09Z"},
		{"z", strings.Repeat("Z", MaxCategoryNameLength), "2026-12-01T00:00:10Z"},
		{"m", "Team", "2026-12-01T00:00:10.5Z"},
		{"k", "Team (2)", "2026-12-01T00:00:11Z"},
		{"l", "ＴＥＡＭ (2)", "2026-12-01T00:00:12Z"},
		{"q1", korea, "2026-12-01T00:00:13Z"},
		{"q2", strings.Repeat("ａ", 27) + "\U0001F1F0\U0001F1F7", "2026-12-01T00:00:14Z"},
		{"u1", strings.Repeat("\u0958", MaxCategoryNameLength-1) + "a", "2026-12-01T00:00:15Z"},
		{"u2", strings.Repeat("\u0958", MaxCategoryNameLength-1) + "ａ", "2026-12-01T00:00:16Z"},
		// No "Floor" is stored, so (12) is the name's own number.
		{"fl1", "Floor (12)", "2026-12-01T00:00:17Z"},
		{"fl2", "ＦＬＯＯＲ (12)", "2026-12-01T00:00:18Z"},
	}
	for _, row := range saved {
		_, err := db.db.ExecContext(ctx, "INSERT INTO connector_categories(id, name, name_key, created_at) VALUES (?, ?, ?, ?)", row.id, row.name, strings.ToLower(row.name), row.created)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.db.ExecContext(ctx, `INSERT INTO connectors(id, name, status, created_at, category_id) VALUES ('c1', 'edge-a', 'draft', ?, 'a')`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	stored := func() map[string][2]string {
		t.Helper()
		rows, err := db.db.QueryContext(ctx, "SELECT id, name, name_key FROM connector_categories")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string][2]string{}
		for rows.Next() {
			var id, name, key string
			if err := rows.Scan(&id, &name, &key); err != nil {
				t.Fatal(err)
			}
			got[id] = [2]string{name, key}
		}
		return got
	}
	audits := func() []AuditEvent {
		t.Helper()
		events, _, err := db.Audit(ctx, AuditFilter{Limit: 50, Action: "connector.category"})
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
	before := stored()
	readOnly := func() func() {
		if _, err := db.db.ExecContext(ctx, "CREATE TRIGGER read_only BEFORE UPDATE ON connector_categories BEGIN SELECT RAISE(ABORT, 'read only'); END"); err != nil {
			t.Fatal(err)
		}
		return func() {
			if _, err := db.db.ExecContext(ctx, "DROP TRIGGER read_only"); err != nil {
				t.Fatal(err)
			}
		}
	}
	done := readOnly()
	if renamed, err := db.NormalizeCategoryNames(ctx, time.Now()); err == nil {
		t.Fatalf("with writes refused = %+v, nil", renamed)
	}
	done()
	if got := stored(); fmt.Sprint(got) != fmt.Sprint(before) || len(audits()) != 0 {
		t.Fatalf("a failed run changed %q, %d audit entries", got, len(audits()))
	}

	renamed, err := db.NormalizeCategoryNames(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"a":   "한글 (2)", // f was stored right
		"b":   "Dev",
		"c":   "Ｄｅｖ (2)",
		"d":   "Straße",
		"e":   "Plain",
		"f":   "한글",
		"g":   "Ｉ", // h gave its key up in the same run
		"h":   "İ",
		"x":   nukta, // too long once composed
		"y":   strings.Repeat("Ｚ", MaxCategoryNameLength-4) + " (2)",
		"z":   strings.Repeat("Z", MaxCategoryNameLength),
		"m":   "Team",
		"k":   "Team (2)",
		"l":   "ＴＥＡＭ (3)",
		"q1":  korea,
		"q2":  strings.Repeat("ａ", 27) + " (2)", // not half a flag
		"u1":  strings.Repeat("\u0958", MaxCategoryNameLength-1) + "a",
		"u2":  strings.Repeat("\u0915\u093c", 14) + " (2)", // composed, then cut
		"t0":  "Ｑ",
		"t1":  "Ｑ\u200b (2)",
		"fl1": "Floor (12)",
		"fl2": "ＦＬＯＯＲ (12) (2)",
	}
	got := stored()
	for id, name := range want {
		if got[id][0] != name || got[id][1] != categoryKey(name) {
			t.Errorf("%s = %q, want %q keyed %q", id, got[id], name, categoryKey(name))
		}
		if strings.HasSuffix(name, ")") && utf8.RuneCountInString(name) > MaxCategoryNameLength {
			t.Errorf("%s numbered past the limit: %q", id, name)
		}
	}
	if got["h"][1] != "i\u0307" || got["g"][1] != "i" {
		t.Errorf("g, h = %q, %q", got["g"], got["h"])
	}
	var renamedIDs []string
	for _, r := range renamed {
		renamedIDs = append(renamedIDs, r.ID)
		if r.To != want[r.ID] || r.From == r.To {
			t.Errorf("renamed %+v", r)
		}
	}
	slices.Sort(renamedIDs)
	if fmt.Sprint(renamedIDs) != "[a c fl2 l q2 t1 u2 y]" {
		t.Fatalf("renamed = %v", renamedIDs)
	}
	events := audits()
	if len(events) != len(renamed) {
		t.Fatalf("audit = %+v", events)
	}
	for _, e := range events {
		var detail map[string]string
		if err := json.Unmarshal(e.Detail, &detail); err != nil || e.Action != "connector.category_rename" || e.ActorEmail != nil || e.Source != "system" ||
			detail["name"] != want[e.ResourceID] || detail["previous"] == "" || detail["reason"] != "name_rules" {
			t.Fatalf("audit entry = %+v, %s", e, e.Detail)
		}
	}

	done = readOnly()
	if renamed, err := db.NormalizeCategoryNames(ctx, time.Now()); err != nil || renamed != nil {
		t.Fatalf("settled = %+v, %v", renamed, err)
	}
	done()
	for _, name := range []string{"한글", "한글 (2)", "STRASSE", "I", "ＤＥＶ (2)", "team (3)", "q"} {
		if _, err := db.CreateConnectorCategory(ctx, name); !errors.Is(err, ErrCategoryExists) {
			t.Errorf("%q = %v", name, err)
		}
	}
	if connectors, err := db.ListConnectors(ctx); err != nil || len(connectors) != 1 || connectors[0].CategoryID != "a" {
		t.Fatalf("connectors = %+v, %v", connectors, err)
	}
}

// Keying a key changes nothing, and a joiner between an emoji and an arrow
// draws one glyph, so that name differs from its parts.
func TestCategoryKeyIsStable(t *testing.T) {
	for _, name := range []string{"Dev", "가\u3164나", "\u2605\u200d\u2800x", "\U0001F600\u200d\U0001F600", "\U0001F642\u200d\u2194\ufe0f", "Ｔｅａｍ\u00a0 (2)", "\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F", "ß\u200dẞ", "\u0958\u2800\u200d"} {
		if key := categoryKey(name); categoryKey(key) != key {
			t.Errorf("key of %q = %q, keyed again %q", name, key, categoryKey(key))
		}
	}
	if categoryKey("\U0001F642\u200d\u2194\ufe0f") == categoryKey("\U0001F642\u2194\ufe0f") {
		t.Error("a joined emoji and arrow read the same as the two apart")
	}
}

func TestConnectorCategoryLimit(t *testing.T) {
	ctx := context.Background()
	db := openRouting(t)
	var first ConnectorCategory
	for i := range MaxCategories {
		c, err := db.CreateConnectorCategory(ctx, fmt.Sprintf("folder %02d", i))
		if err != nil {
			t.Fatalf("category %d: %v", i, err)
		}
		if i == 0 {
			first = c
		}
	}
	if _, err := db.CreateConnectorCategory(ctx, "one too many"); !errors.Is(err, ErrTooManyCategories) {
		t.Fatalf("past the limit = %v", err)
	}
	if categories, err := db.ListConnectorCategories(ctx); err != nil || len(categories) != MaxCategories {
		t.Fatalf("categories = %d, %v", len(categories), err)
	}
	if _, err := db.DeleteConnectorCategory(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateConnectorCategory(ctx, "one too many"); err != nil {
		t.Fatalf("after a delete: %v", err)
	}
}

func TestConnectorCategoryAssignment(t *testing.T) {
	ctx := context.Background()
	db := openRouting(t)
	fresh(t, db, "empty")
	work, err := db.CreateConnectorCategory(ctx, "work")
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateConnectorCategory(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.CreateConnector(ctx, "edge-a")
	if err != nil || a.CategoryID != "" {
		t.Fatalf("a = %+v, %v", a, err)
	}
	b, err := db.CreateConnector(ctx, "edge-b")
	if err != nil {
		t.Fatal(err)
	}
	categoryOf := func(step, id string) string {
		t.Helper()
		fresh(t, db, step)
		connectors, err := db.ListConnectors(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range connectors {
			if c.ID == id {
				return c.CategoryID
			}
		}
		t.Fatalf("%s: connector %s is gone", step, id)
		return ""
	}

	if err := db.SetConnectorCategory(ctx, a.ID, work.ID); err != nil {
		t.Fatal(err)
	}
	if got := categoryOf("assign", a.ID); got != work.ID {
		t.Fatalf("category = %q, want %q", got, work.ID)
	}
	if got := categoryOf("assign", b.ID); got != "" {
		t.Fatalf("the other connector moved to %q", got)
	}
	if err := db.SetConnectorCategory(ctx, a.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if got := categoryOf("move", a.ID); got != other.ID {
		t.Fatalf("category = %q, want %q", got, other.ID)
	}
	if err := db.SetConnectorCategory(ctx, a.ID, ""); err != nil {
		t.Fatal(err)
	}
	if got := categoryOf("clear", a.ID); got != "" {
		t.Fatalf("category = %q after clearing", got)
	}

	if err := db.SetConnectorCategory(ctx, a.ID, work.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.SetConnectorCategory(ctx, a.ID, "m_missing"); !errors.Is(err, ErrCategoryNotFound) {
		t.Fatalf("unknown category = %v", err)
	}
	if got := categoryOf("unknown category", a.ID); got != work.ID {
		t.Fatalf("a refused move changed the category to %q", got)
	}
	if err := db.SetConnectorCategory(ctx, "m_missing", work.ID); !errors.Is(err, ErrConnectorNotFound) {
		t.Fatalf("unknown connector = %v", err)
	}
	if err := db.SetConnectorCategory(ctx, "m_missing", ""); !errors.Is(err, ErrConnectorNotFound) {
		t.Fatalf("clearing an unknown connector = %v", err)
	}
	if _, err := db.db.ExecContext(ctx, "UPDATE connectors SET revoked_at = ? WHERE id = ?", time.Now().UTC().Format(time.RFC3339Nano), b.ID); err != nil {
		t.Fatal(err)
	}
	db.routingChanged()
	if err := db.SetConnectorCategory(ctx, b.ID, work.ID); !errors.Is(err, ErrConnectorNotFound) {
		t.Fatalf("revoked connector = %v", err)
	}
}

// The database itself refuses a category that is not there, which is what
// the writes rely on when a category is deleted while they run.
func TestConnectorCategoryForeignKey(t *testing.T) {
	ctx := context.Background()
	db := openRouting(t)
	c, err := db.CreateConnector(ctx, "edge-a")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.db.ExecContext(ctx, "UPDATE connectors SET category_id = 'm_missing' WHERE id = ?", c.ID)
	if !constraintFailed(err, sqliteForeignKey) {
		t.Fatalf("dangling category = %v", err)
	}
}

func TestDeletingACategoryKeepsItsConnectors(t *testing.T) {
	ctx := context.Background()
	db := openRouting(t)
	work, err := db.CreateConnectorCategory(ctx, "work")
	if err != nil {
		t.Fatal(err)
	}
	keep, err := db.CreateConnectorCategory(ctx, "keep")
	if err != nil {
		t.Fatal(err)
	}
	var inWork, alsoInWork, inKeep Connector
	for connector, name := range map[*Connector]string{&inWork: "edge-a", &alsoInWork: "edge-b", &inKeep: "edge-c"} {
		category := work.ID
		if name == "edge-c" {
			category = keep.ID
		}
		if *connector, err = db.CreateConnectorIn(ctx, name, "", category); err != nil {
			t.Fatal(err)
		}
	}
	fresh(t, db, "filed")
	if _, err := db.DeleteConnectorCategory(ctx, work.ID); err != nil {
		t.Fatal(err)
	}
	fresh(t, db, "deleted category")
	listed, err := db.ListConnectors(ctx)
	if err != nil || len(listed) != 3 {
		t.Fatalf("connectors = %+v, %v", listed, err)
	}
	for _, c := range listed {
		want := ""
		if c.ID == inKeep.ID {
			want = keep.ID
		}
		if c.CategoryID != want {
			t.Fatalf("%s is in %q, want %q", c.Name, c.CategoryID, want)
		}
	}

	// The connectors are cleared by the delete itself, not only by the
	// foreign key's ON DELETE SET NULL.
	if _, err := db.db.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatal(err)
	}
	defer db.db.ExecContext(ctx, "PRAGMA foreign_keys = ON")
	if err := db.SetConnectorCategory(ctx, inWork.ID, keep.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DeleteConnectorCategory(ctx, keep.ID); err != nil {
		t.Fatal(err)
	}
	fresh(t, db, "deleted without foreign keys")
	var dangling int
	if err := db.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM connectors WHERE category_id IS NOT NULL").Scan(&dangling); err != nil || dangling != 0 {
		t.Fatalf("connectors still filed under a deleted category: %d, %v", dangling, err)
	}
}

func TestDeletingACategorizedConnector(t *testing.T) {
	ctx := context.Background()
	db := openRouting(t)
	work, err := db.CreateConnectorCategory(ctx, "work")
	if err != nil {
		t.Fatal(err)
	}
	c, err := db.CreateConnectorIn(ctx, "edge-a", "", work.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteConnector(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if listed, err := db.ListConnectors(ctx); err != nil || len(listed) != 0 {
		t.Fatalf("connectors = %+v, %v", listed, err)
	}
	// The category stays, empty.
	if categories, err := db.ListConnectorCategories(ctx); err != nil || len(categories) != 1 {
		t.Fatalf("categories = %+v, %v", categories, err)
	}
	fresh(t, db, "deleted connector")
}

func TestCreateConnectorInCategory(t *testing.T) {
	ctx := context.Background()
	db := openRouting(t)
	work, err := db.CreateConnectorCategory(ctx, "work")
	if err != nil {
		t.Fatal(err)
	}
	c, err := db.CreateConnectorIn(ctx, "edge-a", "  NAS ", work.ID)
	if err != nil || c.CategoryID != work.ID || c.Description != "NAS" || c.Status != "draft" {
		t.Fatalf("created = %+v, %v", c, err)
	}
	listed, err := db.ListConnectors(ctx)
	if err != nil || len(listed) != 1 || listed[0].CategoryID != work.ID || listed[0].ID != c.ID {
		t.Fatalf("listed = %+v, %v", listed, err)
	}
	fresh(t, db, "created in category")

	if _, err := db.CreateConnectorIn(ctx, "edge-b", "", "m_missing"); !errors.Is(err, ErrCategoryNotFound) {
		t.Fatalf("unknown category = %v", err)
	}
	if _, err := db.CreateConnectorIn(ctx, "edge-a", "", work.ID); !errors.Is(err, ErrConnectorExists) {
		t.Fatalf("duplicate name = %v", err)
	}
	if _, err := db.CreateConnectorIn(ctx, "edge-b", "bad\a", work.ID); !errors.Is(err, ErrInvalidDescription) {
		t.Fatalf("bad description = %v", err)
	}
	if _, err := db.CreateConnectorIn(ctx, "not a label!", "", work.ID); !errors.Is(err, ErrInvalidConnector) {
		t.Fatalf("bad name = %v", err)
	}
	// Nothing was created by the refusals, and the name was not used up.
	if listed, err = db.ListConnectors(ctx); err != nil || len(listed) != 1 {
		t.Fatalf("listed = %+v, %v", listed, err)
	}
	if b, err := db.CreateConnectorIn(ctx, "edge-b", "", ""); err != nil || b.CategoryID != "" {
		t.Fatalf("uncategorized = %+v, %v", b, err)
	}
}
