package control

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func mcpDatabase(t *testing.T) (*Database, Admin) {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	code := "bootstrap"
	admin, err := db.Setup(context.Background(), hashToken(code), code, "admin@example.com", "correct horse battery staple", false)
	if err != nil {
		t.Fatal(err)
	}
	return db, admin
}

// signIn starts a session for admin and returns its token.
func signIn(t *testing.T, db *Database, admin Admin) string {
	t.Helper()
	session, err := db.StartSession(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	return session.Token
}

func TestNormalizeMCPRanges(t *testing.T) {
	ranges, ok := NormalizeMCPRanges([]string{" 192.0.2.7 ", "198.51.100.9/24", "2001:db8::1/64", "::ffff:203.0.113.5", "::ffff:203.0.113.0/120", "192.0.2.7/32", "10.1.0.0/16"})
	want := []string{"192.0.2.7/32", "198.51.100.0/24", "2001:db8::/64", "203.0.113.5/32", "203.0.113.0/24", "10.1.0.0/16"}
	if !ok || !slices.Equal(ranges, want) {
		t.Fatalf("ranges = %v, %v", ranges, ok)
	}
	for _, bad := range [][]string{
		nil, {}, {"0.0.0.0/0"}, {"10.0.0.0/15"}, {"::/0"}, {"2001:db8::/47"}, {"::ffff:0.0.0.0/96"}, {"::ffff:10.0.0.0/110"},
		{"fe80::1%eth0"}, {"example.com"}, {"192.0.2.1", ""}, {"192.0.2.300"},
		slices.Repeat([]string{"192.0.2.1"}, maxMCPKeyRanges+1),
	} {
		if _, ok := NormalizeMCPRanges(bad); ok {
			t.Errorf("%v accepted", bad)
		}
	}
	if !MCPRangesAllow([]string{"192.0.2.0/24"}, "192.0.2.200") || !MCPRangesAllow([]string{"192.0.2.0/24"}, "::ffff:192.0.2.9") || MCPRangesAllow([]string{"192.0.2.0/24"}, "192.0.3.1") || MCPRangesAllow([]string{"192.0.2.0/24"}, "") || !MCPRangesAllow([]string{"2001:db8::/64"}, "2001:db8::5") {
		t.Error("MCPRangesAllow")
	}
}

func TestMCPKeys(t *testing.T) {
	ctx := context.Background()
	db, admin := mcpDatabase(t)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	if enabled, err := db.MCPEnabled(ctx); err != nil || !enabled {
		t.Fatalf("enabled by default = %v, %v", enabled, err)
	}
	if db.MCPAvailable() {
		t.Fatal("available without the environment")
	}
	db.SetDefaults(Defaults{MCP: true})
	if !db.MCPAvailable() {
		t.Fatal("not available with the environment")
	}
	if err := db.SetMCPEnabled(ctx, false, now); err != nil {
		t.Fatal(err)
	}
	if enabled, _ := db.MCPEnabled(ctx); enabled {
		t.Fatal("still enabled")
	}

	spec := MCPKeySpec{Name: " laptop ", Access: MCPWrite, Ranges: []string{"192.0.2.1"}, Lifetime: 8 * time.Hour}
	session := signIn(t, db, admin)
	key, value, err := db.CreateMCPKey(ctx, session, spec, now)
	if err != nil {
		t.Fatal(err)
	}
	if key.Name != "laptop" || key.AdminEmail != "admin@example.com" || !strings.HasPrefix(value, mcpKeyPrefix) || len(value) != len(mcpKeyPrefix)+43 || key.ExpiresAt != "2026-12-04T17:00:00.000Z" {
		t.Fatalf("key = %+v, value %q", key, value)
	}
	// The database never holds the value.
	var stored string
	if err := db.db.QueryRowContext(ctx, "SELECT secret_hash FROM mcp_keys WHERE id = ?", key.ID).Scan(&stored); err != nil || stored == value || stored != MCPKeyHash(value) {
		t.Fatalf("stored %q", stored)
	}
	found, who, err := db.MCPKeyByValue(ctx, value)
	if err != nil || found.ID != key.ID || who.ID != admin.ID || who.SSOOnly || found.Expired(now.Add(8*time.Hour-time.Second)) || !found.Expired(now.Add(8*time.Hour)) {
		t.Fatalf("by value = %+v %+v %v", found, who, err)
	}
	for _, wrong := range []string{"", value + "x", strings.TrimPrefix(value, mcpKeyPrefix), mcpKeyPrefix + strings.Repeat("A", 200)} {
		if _, _, err := db.MCPKeyByValue(ctx, wrong); !errors.Is(err, ErrMCPKeyNotFound) {
			t.Errorf("%q: %v", wrong, err)
		}
	}
	if err := db.TouchMCPKey(ctx, key.ID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	for name, bad := range map[string]MCPKeySpec{
		"no name":       {Name: "  ", Access: MCPRead, Ranges: []string{"192.0.2.1"}, Lifetime: time.Hour},
		"long name":     {Name: strings.Repeat("가", maxMCPKeyName+1), Access: MCPRead, Ranges: []string{"192.0.2.1"}, Lifetime: time.Hour},
		"bidi name":     {Name: "a‮b", Access: MCPRead, Ranges: []string{"192.0.2.1"}, Lifetime: time.Hour},
		"access":        {Name: "k", Access: "admin", Ranges: []string{"192.0.2.1"}, Lifetime: time.Hour},
		"no ranges":     {Name: "k", Access: MCPRead, Lifetime: time.Hour},
		"over a day":    {Name: "k", Access: MCPRead, Ranges: []string{"192.0.2.1"}, Lifetime: 24*time.Hour + time.Second},
		"no lifetime":   {Name: "k", Access: MCPRead, Ranges: []string{"192.0.2.1"}},
		"wide range":    {Name: "k", Access: MCPRead, Ranges: []string{"0.0.0.0/1"}, Lifetime: time.Hour},
		"invalid UTF-8": {Name: "k\xff", Access: MCPRead, Ranges: []string{"192.0.2.1"}, Lifetime: time.Hour},
	} {
		if _, _, err := db.CreateMCPKey(ctx, session, bad, now); !errors.Is(err, ErrInvalidMCPKey) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := db.CreateMCPKey(ctx, "nobody", spec, now); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("unknown session: %v", err)
	}

	// Only unexpired keys count toward the limit.
	short := MCPKeySpec{Name: "short", Access: MCPRead, Ranges: []string{"192.0.2.1"}, Lifetime: time.Hour}
	for i := 1; i < MaxMCPKeys; i++ {
		if _, _, err := db.CreateMCPKey(ctx, session, short, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := db.CreateMCPKey(ctx, session, short, now); !errors.Is(err, ErrTooManyMCPKeys) {
		t.Fatalf("over the limit: %v", err)
	}
	later := now.Add(time.Hour)
	if _, _, err := db.CreateMCPKey(ctx, session, short, later); err != nil {
		t.Fatalf("after the short keys expired: %v", err)
	}
	keys, err := db.MCPKeys(ctx, later)
	if err != nil || len(keys) != MaxMCPKeys+1 || keys[0].CreatedAt != stampNano(later) {
		t.Fatalf("keys = %d %v", len(keys), err)
	}
	// Expired keys leave the list a week after they expire, and the
	// database with it.
	// The short keys expired an hour after now; the last one and the
	// laptop's later.
	if keys, _ := db.MCPKeys(ctx, now.Add(7*24*time.Hour+90*time.Minute)); len(keys) != 2 {
		t.Fatalf("a week after the short keys expired = %d keys", len(keys))
	}
	var rows int
	if err := db.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mcp_keys").Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("rows a week later = %d, %v", rows, err)
	}

	deleted, err := db.DeleteMCPKey(ctx, key.ID)
	if err != nil || deleted.Name != "laptop" {
		t.Fatalf("delete = %+v %v", deleted, err)
	}
	if _, err := db.DeleteMCPKey(ctx, key.ID); !errors.Is(err, ErrMCPKeyNotFound) {
		t.Fatalf("delete again = %v", err)
	}
	if _, _, err := db.MCPKeyByValue(ctx, value); !errors.Is(err, ErrMCPKeyNotFound) {
		t.Fatalf("deleted key found: %v", err)
	}
}

func TestMCPKeysTableIsCreatedOnUpgrade(t *testing.T) {
	ctx := context.Background()
	db, _ := mcpDatabase(t)
	var version int
	if err := db.db.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&version); err != nil || version < 20 {
		t.Fatalf("migrated to %d, %v", version, err)
	}
	// The access column only takes the two values.
	if _, err := db.db.ExecContext(ctx, `INSERT INTO mcp_keys(id, admin_id, name, secret_hash, access, ranges, created_at, expires_at) SELECT 'x', id, 'n', 'h', 'admin', '[]', 'c', 'e' FROM admins LIMIT 1`); err == nil {
		t.Fatal("an unknown access was stored")
	}
}

// Whatever ends an administrator's sessions ends their MCP keys: recovery
// with the bootstrap token, single sign-on settings that drop them, and
// signing everyone out.
func TestMCPKeysEndWithTheirAdministratorsSessions(t *testing.T) {
	ctx := context.Background()
	db, admin := mcpDatabase(t)
	now := time.Now()
	other, _, err := db.RecoverAdmin(ctx, hashToken("bootstrap"), "bootstrap", "other@example.com", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	issue := func(a Admin) string {
		t.Helper()
		_, value, err := db.CreateMCPKey(ctx, signIn(t, db, a), MCPKeySpec{Name: "k", Access: MCPRead, Ranges: []string{"192.0.2.1"}, Lifetime: time.Hour}, now)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	works := func(value string) bool {
		_, _, err := db.MCPKeyByValue(ctx, value)
		return err == nil
	}
	mine, theirs := issue(admin), issue(other)
	if _, keys, err := db.RevokeAdminSessions(ctx, []string{other.ID}); err != nil || keys != 1 {
		t.Fatalf("ended %d keys, %v", keys, err)
	}
	if !works(mine) || works(theirs) {
		t.Fatalf("after ending the other's sessions: mine %v, theirs %v", works(mine), works(theirs))
	}
	theirs = issue(other)
	if _, keys, err := db.RecoverAdmin(ctx, hashToken("bootstrap"), "bootstrap", "admin@example.com", "another horse battery staple"); err != nil || keys != 1 {
		t.Fatalf("recovery ended %d keys, %v", keys, err)
	}
	if works(mine) || !works(theirs) {
		t.Fatalf("after recovery: mine %v, theirs %v", works(mine), works(theirs))
	}
	issue(other)
	if _, keys, err := db.RevokeAllSessions(ctx); err != nil || keys != 2 {
		t.Fatalf("signing everyone out ended %d keys, %v", keys, err)
	}
	if works(theirs) {
		t.Fatal("a key outlived signing everyone out")
	}
}

// A key is issued only while its session is live, checked as the key is
// stored: a request that passed the session check just before everyone was
// signed out mustn't leave a key behind.
func TestMCPKeysNeedALiveSessionWhenStored(t *testing.T) {
	ctx := context.Background()
	db, admin := mcpDatabase(t)
	db.SetDefaults(Defaults{MCP: true})
	spec := MCPKeySpec{Name: "k", Access: MCPWrite, Ranges: []string{"192.0.2.1"}, Lifetime: time.Hour}
	ended := signIn(t, db, admin)
	if _, _, err := db.RevokeAllSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.CreateMCPKey(ctx, ended, spec, time.Now()); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("after signing everyone out: %v", err)
	}
	signedOut := signIn(t, db, admin)
	if err := db.RevokeSession(ctx, signedOut); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.CreateMCPKey(ctx, signedOut, spec, time.Now()); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("after signing out: %v", err)
	}
	if keys, err := db.MCPKeys(ctx, time.Now()); err != nil || len(keys) != 0 {
		t.Fatalf("keys = %v, %v", keys, err)
	}
}

// A key never works longer than a day after it was made, even if its row
// was changed to say otherwise.
func TestMCPKeysNeverOutlastADay(t *testing.T) {
	ctx := context.Background()
	db, admin := mcpDatabase(t)
	db.SetDefaults(Defaults{MCP: true})
	now := time.Now()
	key, value, err := db.CreateMCPKey(ctx, signIn(t, db, admin), MCPKeySpec{Name: "k", Access: MCPRead, Ranges: []string{"192.0.2.1"}, Lifetime: time.Hour}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.ExecContext(ctx, "UPDATE mcp_keys SET expires_at = ? WHERE id = ?", stampNano(now.Add(48*time.Hour)), key.ID); err != nil {
		t.Fatal(err)
	}
	stored, _, err := db.MCPKeyByValue(ctx, value)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Expired(now.Add(23*time.Hour)) || !stored.Expired(now.Add(24*time.Hour)) {
		t.Fatalf("a row saying %s works past a day", stored.ExpiresAt)
	}
}
