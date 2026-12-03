package control

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"golang.org/x/text/width"
)

var (
	ErrInvalidCategoryName = errors.New("invalid category name")
	ErrCategoryExists      = errors.New("category already exists")
	ErrCategoryNotFound    = errors.New("category not found")
	ErrTooManyCategories   = errors.New("too many categories")
)

const (
	// MaxCategoryNameLength limits a category name, in characters.
	MaxCategoryNameLength = 32
	// MaxCategories keeps the console's folder list short enough to scan.
	MaxCategories = 50
)

// ConnectorCategory is a folder the dashboard files Connectors under. It is
// one level deep: a Connector is in at most one, and none means
// uncategorized.
type ConnectorCategory struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// NormalizeCategoryName composes a name to NFC and trims it, so the same
// letters typed composed or decomposed (macOS hands out decomposed Hangul
// in file names) are stored, counted and shown alike. It rejects an empty
// name, one that is too long, control characters, line and paragraph
// separators, and direction overrides, which could make a segment read as
// another's name. A name needs at least one visible character, not a
// combining mark or variation selector, so one made only of zero-width
// characters can't show as a blank segment. Other format characters stay
// allowed, for emoji joined with U+200D.
func NormalizeCategoryName(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	name := strings.TrimSpace(norm.NFC.String(raw))
	if name == "" || utf8.RuneCountInString(name) > MaxCategoryNameLength {
		return "", false
	}
	visible := false
	for _, r := range name {
		if unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp, unicode.Bidi_Control) {
			return "", false
		}
		if unicode.IsGraphic(r) && !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) && !unicode.Is(unicode.M, r) && !blank(r) {
			visible = true
		}
	}
	return name, visible
}

// blank reports letters and symbols that draw nothing: the Hangul fillers
// and the empty Braille pattern.
func blank(r rune) bool {
	switch r {
	case 0x115F, 0x1160, 0x3164, 0xFFA0, 0x2800:
		return true
	}
	return false
}

// categoryKey is what makes two names the same: equal once full- and
// half-width forms take their usual width (Ｄｅｖ is Dev), case folds in
// every script (Straße is STRASSE), characters that draw nothing are
// dropped, and runs of spaces the console shows as one are one space. Names
// that read the same can't stand side by side as two segments. It stays
// with canonical composition rather than NFKC, which would also make ㄱㅏ
// read as 가 and ① as 1.
func categoryKey(name string) string {
	key := keepVisible(width.Fold.String(name))
	// A Caser keeps state, so each call takes its own. Folding leaves
	// Cherokee in upper case, which ToLower then brings down like the
	// lower-case letters.
	key = strings.ToLower(cases.Fold().String(norm.NFC.String(key)))
	return strings.Join(strings.Fields(norm.NFC.String(key)), " ")
}

// keepVisible drops what draws nothing from a name: Unicode's default
// ignorable code points, other format characters but the prepended
// concatenation marks, and blank letters. Tag characters stay after a
// black flag, where they spell which flag (England's or Scotland's). Every
// space becomes a plain one.
func keepVisible(name string) string {
	var b strings.Builder
	flag := false
	for _, r := range name {
		tag := r >= 0xE0020 && r <= 0xE007F
		switch {
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		case tag && flag:
			b.WriteRune(r)
		case tag || blank(r) || unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) ||
			(unicode.Is(unicode.Cf, r) && !unicode.Is(unicode.Prepended_Concatenation_Mark, r)):
		default:
			b.WriteRune(r)
		}
		if !tag {
			flag = r == 0x1F3F4
		}
	}
	return b.String()
}

// CategoryRename is a name NormalizeCategoryNames changed.
type CategoryRename struct{ ID, From, To string }

// NormalizeCategoryNames brings categories an older release saved (0.10.0,
// also again after a rollback) to today's rules: names in NFC, keyed by
// categoryKey. Of names that now read the same, one already stored that way
// keeps its name, else the oldest; the others get " (2)", " (3)", … so no
// two segments look alike. Each changed name goes to the audit log in the
// same transaction. With nothing to change it only reads.
func (d *Database) NormalizeCategoryNames(ctx context.Context, now time.Time) ([]CategoryRename, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	type category struct{ id, name, key, next, nextKey string }
	rows, err := tx.QueryContext(ctx, "SELECT id, name, name_key FROM connector_categories ORDER BY created_at, id")
	if err != nil {
		return nil, err
	}
	var all []*category
	for rows.Next() {
		c := &category{}
		if err := rows.Scan(&c.id, &c.name, &c.key); err != nil {
			rows.Close()
			return nil, err
		}
		// A name NFC would make invalid, such as one that composing
		// lengthens past the limit, stays as it is.
		c.next = c.name
		if name, ok := NormalizeCategoryName(c.name); ok {
			c.next = name
		}
		c.nextKey = categoryKey(c.next)
		all = append(all, c)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	settled := func(c *category) bool { return c.next == c.name && c.nextKey == c.key }
	slices.SortStableFunc(all, func(a, b *category) int {
		switch {
		case settled(a) == settled(b):
			return 0
		case settled(a):
			return -1
		}
		return 1
	})
	taken := map[string]bool{}
	var losers []*category
	for _, c := range all {
		if taken[c.nextKey] {
			losers = append(losers, c)
			continue
		}
		taken[c.nextKey] = true
	}
	for _, c := range losers {
		for n := 2; ; n++ {
			suffix := fmt.Sprintf(" (%d)", n)
			base := []rune(c.next)
			if keep := MaxCategoryNameLength - utf8.RuneCountInString(suffix); len(base) > keep {
				base = base[:keep]
			}
			name := norm.NFC.String(strings.TrimSpace(string(base)) + suffix)
			if key := categoryKey(name); !taken[key] {
				taken[key] = true
				c.next, c.nextKey = name, key
				break
			}
		}
	}
	var changed []*category
	for _, c := range all {
		if !settled(c) {
			changed = append(changed, c)
		}
	}
	if len(changed) == 0 {
		return nil, nil
	}
	// Free every key that moves first, so one category can take a key
	// another gives up. No real key has a control character.
	for _, c := range changed {
		if _, err := tx.ExecContext(ctx, "UPDATE connector_categories SET name_key = ? WHERE id = ?", "\x01"+c.id, c.id); err != nil {
			return nil, err
		}
	}
	var renamed []CategoryRename
	var entries []AuditEntry
	for _, c := range changed {
		if _, err := tx.ExecContext(ctx, "UPDATE connector_categories SET name = ?, name_key = ? WHERE id = ?", c.next, c.nextKey, c.id); err != nil {
			return nil, err
		}
		if c.next != c.name {
			renamed = append(renamed, CategoryRename{ID: c.id, From: c.name, To: c.next})
			entries = append(entries, AuditEntry{At: now, Action: "connector.category_rename", ResourceType: "connector_category", ResourceID: c.id, Source: "local",
				Detail: map[string]any{"name": c.next, "previous": c.name, "reason": "name_rules"}})
		}
	}
	if err := insertAudits(ctx, tx, entries); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return renamed, nil
}

// ListConnectorCategories returns every category by name.
func (d *Database) ListConnectorCategories(ctx context.Context) ([]ConnectorCategory, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT id, name, created_at FROM connector_categories ORDER BY name_key, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	categories := []ConnectorCategory{}
	for rows.Next() {
		var c ConnectorCategory
		var created string
		if err := rows.Scan(&c.ID, &c.Name, &created); err != nil {
			return nil, err
		}
		if c.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
			return nil, err
		}
		categories = append(categories, c)
	}
	return categories, rows.Err()
}

// CreateConnectorCategory adds an empty category. The limit is checked in the
// transaction that inserts, so concurrent creates cannot pass it.
func (d *Database) CreateConnectorCategory(ctx context.Context, raw string) (ConnectorCategory, error) {
	name, ok := NormalizeCategoryName(raw)
	if !ok {
		return ConnectorCategory{}, ErrInvalidCategoryName
	}
	id, err := randomID()
	if err != nil {
		return ConnectorCategory{}, err
	}
	c := ConnectorCategory{ID: id, Name: name, CreatedAt: time.Now().UTC()}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return ConnectorCategory{}, err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM connector_categories").Scan(&count); err != nil {
		return ConnectorCategory{}, err
	}
	if count >= MaxCategories {
		return ConnectorCategory{}, ErrTooManyCategories
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO connector_categories(id, name, name_key, created_at) VALUES (?, ?, ?, ?)", c.ID, c.Name, categoryKey(c.Name), c.CreatedAt.Format(time.RFC3339Nano))
	if isDuplicate(err) {
		return ConnectorCategory{}, ErrCategoryExists
	}
	if err != nil {
		return ConnectorCategory{}, err
	}
	if err := tx.Commit(); err != nil {
		return ConnectorCategory{}, err
	}
	return c, nil
}

// RenameConnectorCategory changes a category's name. Connectors keep the id,
// so nothing the cached Connector list holds changes.
func (d *Database) RenameConnectorCategory(ctx context.Context, id, raw string) (ConnectorCategory, error) {
	name, ok := NormalizeCategoryName(raw)
	if !ok {
		return ConnectorCategory{}, ErrInvalidCategoryName
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return ConnectorCategory{}, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE connector_categories SET name = ?, name_key = ? WHERE id = ?", name, categoryKey(name), id)
	if isDuplicate(err) {
		return ConnectorCategory{}, ErrCategoryExists
	}
	if err != nil {
		return ConnectorCategory{}, err
	}
	if affected, err := result.RowsAffected(); err != nil {
		return ConnectorCategory{}, err
	} else if affected == 0 {
		return ConnectorCategory{}, ErrCategoryNotFound
	}
	c, err := loadCategory(ctx, tx, id)
	if err != nil {
		return ConnectorCategory{}, err
	}
	if err := tx.Commit(); err != nil {
		return ConnectorCategory{}, err
	}
	return c, nil
}

// DeleteConnectorCategory removes a category and returns it, so the caller
// can name it in the audit log. Its Connectors stay, uncategorized.
func (d *Database) DeleteConnectorCategory(ctx context.Context, id string) (ConnectorCategory, error) {
	var deleted ConnectorCategory
	err := d.changeRouting(ctx, func(tx *sql.Tx) error {
		c, err := loadCategory(ctx, tx, id)
		if err != nil {
			return err
		}
		// Clear them here rather than leave it to ON DELETE SET NULL, so it
		// holds whatever the connection's foreign-key setting is.
		if _, err := tx.ExecContext(ctx, "UPDATE connectors SET category_id = NULL WHERE category_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM connector_categories WHERE id = ?", id); err != nil {
			return err
		}
		deleted = c
		return nil
	})
	if err != nil {
		return ConnectorCategory{}, err
	}
	return deleted, nil
}

// SetConnectorCategory files a Connector under a category, or under none
// when categoryID is empty.
func (d *Database) SetConnectorCategory(ctx context.Context, connectorID, categoryID string) error {
	_, err := d.UpdateConnector(ctx, connectorID, ConnectorChanges{CategoryID: &categoryID})
	return err
}

func loadCategory(ctx context.Context, tx *sql.Tx, id string) (ConnectorCategory, error) {
	var c ConnectorCategory
	var created string
	err := tx.QueryRowContext(ctx, "SELECT id, name, created_at FROM connector_categories WHERE id = ?", id).Scan(&c.ID, &c.Name, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return ConnectorCategory{}, ErrCategoryNotFound
	}
	if err != nil {
		return ConnectorCategory{}, err
	}
	c.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	return c, err
}

// requireCategory refuses an id no category has. Callers also map a
// foreign-key failure to the same error, as a second guard.
func requireCategory(ctx context.Context, tx *sql.Tx, id string) error {
	var exists int
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM connector_categories WHERE id = ?)", id).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrCategoryNotFound
	}
	return nil
}
