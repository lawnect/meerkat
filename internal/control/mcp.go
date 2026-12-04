package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	settingMCPEnabled = "mcp_enabled"
	// MaxMCPKeys is how many unexpired keys there can be at once.
	MaxMCPKeys = 20
	// MaxMCPKeyLifetime is the longest a key works: a day.
	MaxMCPKeyLifetime = 24 * time.Hour
	maxMCPKeyName     = 64
	maxMCPKeyRanges   = 20
	// A key's ranges name the clients it is for: no IPv4 range wider than
	// /16, no IPv6 range wider than /48.
	minMCPIPv4Bits = 16
	minMCPIPv6Bits = 48
	// mcpKeyListed is how long an expired key stays in the list.
	mcpKeyListed = 7 * 24 * time.Hour
	// mcpKeyPrefix starts every key, so one pasted somewhere it shouldn't
	// be is easy to recognize.
	mcpKeyPrefix = "meerkat_mcp_"
)

var (
	ErrInvalidMCPKey  = errors.New("invalid MCP key")
	ErrMCPKeyNotFound = errors.New("MCP key not found")
	ErrTooManyMCPKeys = errors.New("too many MCP keys")
)

// MCPAccess is what a key may do: "read" calls only the tools that read,
// "write" every tool.
const (
	MCPRead  = "read"
	MCPWrite = "write"
)

// MCPKey is a key for the MCP endpoint. Its value is shown once, when it is
// made; the database keeps only the value's SHA-256.
type MCPKey struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Access string   `json:"access"`
	Ranges []string `json:"ranges"`
	// AdminID and AdminEmail name the administrator who issued the key; the
	// key acts for them.
	AdminID    string  `json:"-"`
	AdminEmail string  `json:"created_by"`
	CreatedAt  string  `json:"created_at"`
	ExpiresAt  string  `json:"expires_at"`
	LastUsedAt *string `json:"last_used_at"`
}

// MCPKeySpec is what an administrator chooses for a new key.
type MCPKeySpec struct {
	Name   string
	Access string
	Ranges []string
	// Lifetime is how long the key works, a minute to MaxMCPKeyLifetime.
	Lifetime time.Duration
}

// MCPAvailable reports whether the environment makes MCP available.
func (d *Database) MCPAvailable() bool { return d.environment().MCP }

// MCPEnabled reports whether the console has MCP on. It is on unless an
// administrator turned it off; MCPAvailable must also hold for it to work.
func (d *Database) MCPEnabled(ctx context.Context) (bool, error) {
	raw, err := getSetting(ctx, d.db, settingMCPEnabled)
	if err != nil {
		return false, err
	}
	return raw != "false", nil
}

// SetMCPEnabled turns MCP on or off in the console.
func (d *Database) SetMCPEnabled(ctx context.Context, enabled bool, now time.Time) error {
	value := "false"
	if enabled {
		value = "true"
	}
	return putSetting(ctx, d.db, settingMCPEnabled, value, now)
}

// NormalizeMCPRanges checks a key's client ranges and puts them in their
// saved form: masked prefixes, IPv4-mapped ranges as IPv4, none twice. At
// least one is required, and none may be wider than /16 (IPv4) or /48
// (IPv6).
func NormalizeMCPRanges(values []string) ([]string, bool) {
	if len(values) == 0 || len(values) > maxMCPKeyRanges {
		return nil, false
	}
	ranges := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			addr, err := netip.ParseAddr(value)
			if err != nil || addr.Zone() != "" {
				return nil, false
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if prefix.Addr().Zone() != "" {
			return nil, false
		}
		if prefix.Addr().Is4In6() {
			if prefix.Bits() < 96 {
				return nil, false
			}
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		if prefix.Addr().Is4() && prefix.Bits() < minMCPIPv4Bits || !prefix.Addr().Is4() && prefix.Bits() < minMCPIPv6Bits {
			return nil, false
		}
		if value = prefix.Masked().String(); !slices.Contains(ranges, value) {
			ranges = append(ranges, value)
		}
	}
	return ranges, true
}

// MCPRangesAllow reports whether ip is in one of ranges (saved form).
func MCPRangesAllow(ranges []string, ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap().WithZone("")
	for _, value := range ranges {
		if prefix, err := netip.ParsePrefix(value); err == nil && prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func normalizeMCPKeySpec(spec MCPKeySpec) (MCPKeySpec, bool) {
	spec.Name = strings.TrimSpace(spec.Name)
	if spec.Name == "" || !utf8.ValidString(spec.Name) || utf8.RuneCountInString(spec.Name) > maxMCPKeyName || strings.IndexFunc(spec.Name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp, unicode.Bidi_Control)
	}) >= 0 {
		return spec, false
	}
	if spec.Access != MCPRead && spec.Access != MCPWrite {
		return spec, false
	}
	if spec.Lifetime < time.Minute || spec.Lifetime > MaxMCPKeyLifetime {
		return spec, false
	}
	ranges, ok := NormalizeMCPRanges(spec.Ranges)
	if !ok {
		return spec, false
	}
	spec.Ranges = ranges
	return spec, true
}

// MCPKeyHash is the stored form of a key's value.
func MCPKeyHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// CreateMCPKey makes a key for the administrator signed in with the session
// token session and returns it with its value. The key stops working
// spec.Lifetime after now. The session must still be live when the key is
// stored, in the same transaction: whatever ends the session (signing
// everyone out, recovery, single sign-on changes) deletes the keys it finds,
// so a key issued while it runs would otherwise outlive it.
// ErrInvalidCredentials means the session has ended.
func (d *Database) CreateMCPKey(ctx context.Context, session string, spec MCPKeySpec, now time.Time) (MCPKey, string, error) {
	spec, ok := normalizeMCPKeySpec(spec)
	if !ok {
		return MCPKey{}, "", ErrInvalidMCPKey
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return MCPKey{}, "", err
	}
	value := mcpKeyPrefix + base64.RawURLEncoding.EncodeToString(secret)
	id, err := randomID()
	if err != nil {
		return MCPKey{}, "", err
	}
	ranges, err := json.Marshal(spec.Ranges)
	if err != nil {
		return MCPKey{}, "", err
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return MCPKey{}, "", err
	}
	defer tx.Rollback()
	if err := pruneMCPKeys(ctx, tx, now); err != nil {
		return MCPKey{}, "", err
	}
	var live int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM mcp_keys WHERE julianday(expires_at) > julianday(?)", stampNano(now)).Scan(&live); err != nil {
		return MCPKey{}, "", err
	}
	if live >= MaxMCPKeys {
		return MCPKey{}, "", ErrTooManyMCPKeys
	}
	var adminID, email string
	if err := tx.QueryRowContext(ctx, `SELECT a.id, a.email FROM sessions s JOIN admins a ON a.id = s.admin_id
WHERE s.token_hash = ? AND s.revoked_at IS NULL AND julianday(s.expires_at) > julianday('now')`, hashToken(session)).Scan(&adminID, &email); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return MCPKey{}, "", ErrInvalidCredentials
		}
		return MCPKey{}, "", err
	}
	key := MCPKey{ID: id, Name: spec.Name, Access: spec.Access, Ranges: spec.Ranges, AdminID: adminID, AdminEmail: email, CreatedAt: stampNano(now), ExpiresAt: stampNano(now.Add(spec.Lifetime))}
	if _, err := tx.ExecContext(ctx, `INSERT INTO mcp_keys(id, admin_id, name, secret_hash, access, ranges, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		key.ID, adminID, key.Name, MCPKeyHash(value), key.Access, string(ranges), key.CreatedAt, key.ExpiresAt); err != nil {
		return MCPKey{}, "", err
	}
	return key, value, tx.Commit()
}

func stampNano(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// pruneMCPKeys deletes the keys that expired before the listing window: no
// one sees them any more, and an expired key can't come back.
func pruneMCPKeys(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, now time.Time) error {
	_, err := q.ExecContext(ctx, "DELETE FROM mcp_keys WHERE julianday(expires_at) <= julianday(?)", stampNano(now.Add(-mcpKeyListed)))
	return err
}

const mcpKeyColumns = `k.id, k.name, k.access, k.ranges, k.created_at, k.expires_at, k.last_used_at, a.id, a.email`

func scanMCPKey(row interface{ Scan(...any) error }, extra ...any) (MCPKey, error) {
	var key MCPKey
	var ranges string
	var used sql.NullString
	if err := row.Scan(append([]any{&key.ID, &key.Name, &key.Access, &ranges, &key.CreatedAt, &key.ExpiresAt, &used, &key.AdminID, &key.AdminEmail}, extra...)...); err != nil {
		return MCPKey{}, err
	}
	if json.Unmarshal([]byte(ranges), &key.Ranges) != nil {
		key.Ranges = []string{}
	}
	if used.Valid {
		key.LastUsedAt = &used.String
	}
	return key, nil
}

// MCPKeys lists the keys, newest first: the unexpired ones and those that
// expired within the last week.
func (d *Database) MCPKeys(ctx context.Context, now time.Time) ([]MCPKey, error) {
	if err := pruneMCPKeys(ctx, d.db, now); err != nil {
		return nil, err
	}
	rows, err := d.db.QueryContext(ctx, `SELECT `+mcpKeyColumns+` FROM mcp_keys k JOIN admins a ON a.id = k.admin_id
		WHERE julianday(k.expires_at) > julianday(?) ORDER BY k.created_at DESC, k.id`, stampNano(now.Add(-mcpKeyListed)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []MCPKey{}
	for rows.Next() {
		key, err := scanMCPKey(rows)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// DeleteMCPKey deletes the key with ID id and returns it; the key stops
// working at once.
func (d *Database) DeleteMCPKey(ctx context.Context, id string) (MCPKey, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return MCPKey{}, err
	}
	defer tx.Rollback()
	key, err := scanMCPKey(tx.QueryRowContext(ctx, `SELECT `+mcpKeyColumns+` FROM mcp_keys k JOIN admins a ON a.id = k.admin_id WHERE k.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return MCPKey{}, ErrMCPKeyNotFound
	} else if err != nil {
		return MCPKey{}, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM mcp_keys WHERE id = ?", id); err != nil {
		return MCPKey{}, err
	}
	return key, tx.Commit()
}

// MCPKeyByValue finds the key whose value is value, expired or not, with
// the administrator it acts for. SSOOnly is set as Session sets it.
func (d *Database) MCPKeyByValue(ctx context.Context, value string) (MCPKey, Admin, error) {
	if !strings.HasPrefix(value, mcpKeyPrefix) || len(value) > 128 {
		return MCPKey{}, Admin{}, ErrMCPKeyNotFound
	}
	var ssoOnly bool
	key, err := scanMCPKey(d.db.QueryRowContext(ctx, `SELECT `+mcpKeyColumns+`, a.password_hash = ? FROM mcp_keys k JOIN admins a ON a.id = k.admin_id WHERE k.secret_hash = ?`, ssoPasswordHash, MCPKeyHash(value)), &ssoOnly)
	if errors.Is(err, sql.ErrNoRows) {
		return MCPKey{}, Admin{}, ErrMCPKeyNotFound
	} else if err != nil {
		return MCPKey{}, Admin{}, err
	}
	return key, Admin{ID: key.AdminID, Email: key.AdminEmail, SSOOnly: ssoOnly}, nil
}

// TouchMCPKey records that the key with ID id was used at now.
func (d *Database) TouchMCPKey(ctx context.Context, id string, now time.Time) error {
	_, err := d.db.ExecContext(ctx, "UPDATE mcp_keys SET last_used_at = ? WHERE id = ?", stampNano(now), id)
	return err
}

// Expired reports whether the key no longer works at now.
func (k MCPKey) Expired(now time.Time) bool {
	expires, err := time.Parse(time.RFC3339Nano, k.ExpiresAt)
	created, createdErr := time.Parse(time.RFC3339Nano, k.CreatedAt)
	// No key lasts longer than a day, whatever its row says.
	return err != nil || createdErr != nil || !now.Before(expires) || !now.Before(created.Add(MaxMCPKeyLifetime))
}
