package control

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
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

// categoryKey is what makes two names the same. It approximates Unicode's
// NFKC_Casefold, which is meant for this: compatibility forms fold to their
// plain letters (Ｄｅｖ is Dev), case folds in every script (Straße is
// STRASSE), characters that draw nothing are dropped, and so are runs of
// spaces the console would show as one. Names that read the same can't
// stand side by side as two segments.
func categoryKey(name string) string {
	key := strings.Map(keyRune, norm.NFKD.String(name))
	// A Caser keeps state, so each call takes its own.
	key = strings.Map(keyRune, norm.NFKC.String(cases.Fold().String(key)))
	return strings.Join(strings.Fields(key), " ")
}

// keyRune drops Unicode's default ignorable code points and turns every
// space into a plain one, for categoryKey.
func keyRune(r rune) rune {
	if unicode.IsSpace(r) {
		return ' '
	}
	if unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) ||
		(unicode.Is(unicode.Cf, r) && !unicode.Is(unicode.Prepended_Concatenation_Mark, r) && (r < 0xFFF9 || r > 0xFFFB) && (r < 0x13430 || r > 0x1343F)) {
		return -1
	}
	return r
}

// normalizeCategoryNames brings names saved by 0.10.0, or by it again
// after a rollback, to NFC and their keys to categoryKey. It runs at every
// start; with nothing to change it only reads. A name whose new key another
// category already holds keeps its old name and key, so both stay as they
// were and can be told apart by renaming one.
func normalizeCategoryNames(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A test opens a database migrated only up to before categories.
	var exists int
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'connector_categories')").Scan(&exists); err != nil || exists == 0 {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id, name, name_key FROM connector_categories ORDER BY created_at, id")
	if err != nil {
		return err
	}
	type change struct{ id, name, key string }
	var changes []change
	for rows.Next() {
		var id, name, key string
		if err := rows.Scan(&id, &name, &key); err != nil {
			rows.Close()
			return err
		}
		next := name
		if utf8.ValidString(name) {
			next = norm.NFC.String(name)
		}
		if nextKey := categoryKey(next); next != name || nextKey != key {
			changes = append(changes, change{id, next, nextKey})
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(changes) == 0 {
		return nil
	}
	for _, c := range changes {
		_, err := tx.ExecContext(ctx, "UPDATE connector_categories SET name = ?, name_key = ? WHERE id = ?", c.name, c.key, c.id)
		if err != nil && !isDuplicate(err) {
			return err
		}
	}
	return tx.Commit()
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
