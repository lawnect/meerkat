package control

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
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
// concatenation marks, and the zero-width Hangul fillers. Blank letters that
// draw a gap (U+3164, U+FFA0, the empty Braille pattern) and every space
// become a plain space. A joiner stays between emoji, where it draws them
// as one, and tag characters stay after a black flag when they end in
// CANCEL TAG, where they spell which flag (England's or Scotland's).
func keepVisible(name string) string {
	runes := []rune(name)
	var b strings.Builder
	var last rune
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case unicode.IsSpace(r) || r == 0x3164 || r == 0xFFA0 || r == 0x2800:
			r = ' '
		case r == 0x1F3F4:
			end := i + 1
			for end < len(runes) && runes[end] >= 0xE0020 && runes[end] < 0xE007F {
				end++
			}
			if end > i+1 && end < len(runes) && runes[end] == 0xE007F {
				b.WriteString(string(runes[i : end+1]))
				last, i = 0xE007F, end
				continue
			}
		case r == 0x200D && emoji(last) && i+1 < len(runes) && emoji(runes[i+1]):
		case invisible(r):
			continue
		}
		b.WriteRune(r)
		last = r
	}
	return b.String()
}

// invisible reports a rune keepVisible drops.
func invisible(r rune) bool {
	return r == 0x115F || r == 0x1160 || (r >= 0xE0020 && r <= 0xE007F) ||
		unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) ||
		(unicode.Is(unicode.Cf, r) && !unicode.Is(unicode.Prepended_Concatenation_Mark, r))
}

// emoji reports a pictograph, arrow or skin tone a joiner can join. Braille
// patterns are symbols too, but nothing joins them.
func emoji(r rune) bool {
	return r > 0x2000 && unicode.Is(unicode.So, r) && (r < 0x2800 || r > 0x28FF) ||
		r >= 0x2190 && r <= 0x21FF || r >= 0x1F3FB && r <= 0x1F3FF
}

// numberedName is name with " (n)" after it, cut to fit the length limit
// without splitting what is drawn as one. A number the name already has is
// replaced when taken reports its name without it in use, so it was most
// likely an earlier numbering; "Floor (12)" alone keeps its own.
func numberedName(name string, n int, taken func(key string) bool) string {
	suffix := fmt.Sprintf(" (%d)", n)
	base := norm.NFC.String(name)
	if m := numberSuffix.FindStringSubmatch(base); m != nil && taken(categoryKey(m[1])) {
		base = m[1]
	}
	runes := []rune(base)
	// A name of mostly zero-width characters would keep none it shows.
	if _, ok := NormalizeCategoryName(string(graphemeCut(runes, MaxCategoryNameLength-len(suffix)))); !ok {
		runes = []rune(strings.Map(func(r rune) rune {
			if invisible(r) {
				return -1
			}
			return r
		}, base))
	}
	for keep := MaxCategoryNameLength - len(suffix); keep >= 0; keep-- {
		numbered := strings.TrimSpace(norm.NFC.String(strings.TrimSpace(string(graphemeCut(runes, keep))) + suffix))
		if utf8.RuneCountInString(numbered) <= MaxCategoryNameLength {
			return numbered
		}
	}
	return strings.TrimSpace(suffix)
}

var numberSuffix = regexp.MustCompile(`^(.*\S)[\s\p{Zs}]+\(\d+\)$`)

// graphemeCut keeps at most n runes without splitting what is drawn as one:
// marks, joiners, variation selectors, skin tones and tag characters stay
// with what they follow, and regional indicators stay in pairs.
func graphemeCut(runes []rune, n int) []rune {
	if len(runes) <= n {
		return runes
	}
	for n > 0 && (extends(runes[n]) || runes[n-1] == 0x200D) {
		n--
	}
	if regional(runes[n]) {
		count := 0
		for i := n - 1; i >= 0 && regional(runes[i]); i-- {
			count++
		}
		if count%2 == 1 {
			n--
		}
	}
	return runes[:n]
}

func extends(r rune) bool {
	return unicode.Is(unicode.M, r) || r == 0x200C || r == 0x200D || unicode.Is(unicode.Variation_Selector, r) ||
		(r >= 0x1F3FB && r <= 0x1F3FF) || (r >= 0xE0020 && r <= 0xE007F)
}

func regional(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// CategoryRename is a name NormalizeCategoryNames changed.
type CategoryRename struct{ ID, From, To string }

// NormalizeCategoryNames brings categories an older release saved (0.10.0,
// also again after a rollback) to today's rules: names in NFC, keyed by
// categoryKey. Of names that now read the same, one already stored that way
// keeps its name, else the oldest; the others get " (2)", " (3)", … so no
// two segments look alike. Each changed name goes to the audit log, from
// the Outlet itself, in the same transaction. With nothing to change it
// only reads.
func (d *Database) NormalizeCategoryNames(ctx context.Context, now time.Time) ([]CategoryRename, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	type category struct {
		id, name, key, next, nextKey string
		created                      time.Time
	}
	rows, err := tx.QueryContext(ctx, "SELECT id, name, name_key, created_at FROM connector_categories ORDER BY id")
	if err != nil {
		return nil, err
	}
	var all []*category
	for rows.Next() {
		c := &category{}
		var created string
		if err := rows.Scan(&c.id, &c.name, &c.key, &created); err != nil {
			rows.Close()
			return nil, err
		}
		// RFC 3339 text drops trailing zeros, so it doesn't sort by time.
		c.created, _ = time.Parse(time.RFC3339Nano, created)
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
		case settled(a) && !settled(b):
			return -1
		case settled(b) && !settled(a):
			return 1
		}
		return a.created.Compare(b.created)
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
			name := numberedName(c.next, n, func(key string) bool { return taken[key] })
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
	// another gives up. categoryKey never starts with a space, and every
	// key that stays is categoryKey's.
	for _, c := range changed {
		if _, err := tx.ExecContext(ctx, "UPDATE connector_categories SET name_key = ? WHERE id = ?", " "+c.id, c.id); err != nil {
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
			entries = append(entries, AuditEntry{At: now, Action: "connector.category_rename", ResourceType: "connector_category", ResourceID: c.id, Source: "system",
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
