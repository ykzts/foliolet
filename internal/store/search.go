package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ykzts/foliolet/internal/seed"
)

// View selects the state of resources that a read returns.
type View uint8

const (
	// PublishedView holds the published snapshots. It is the zero value, so
	// that reads only return drafts when they ask for them.
	PublishedView View = iota
	// PreviewView holds the drafts of all resources, published or not.
	PreviewView
)

// Column is a property of a snapshot that is stored outside its fields.
type Column uint8

const (
	noColumn Column = iota
	IDColumn
	RevisionColumn
	CreatedAtColumn
	UpdatedAtColumn
)

// column names the SQL column that holds a property in this view.
func (view View) column(column Column) string {
	switch column {
	case IDColumn:
		return "id"
	case RevisionColumn:
		return "revision"
	case CreatedAtColumn:
		if view == PreviewView {
			return "created_at"
		}
		return "first_published_at"
	case UpdatedAtColumn:
		if view == PreviewView {
			return "updated_at"
		}
		return "published_at"
	default:
		panic(fmt.Sprintf("unknown snapshot column %d", column))
	}
}

// fields names the SQL column with the JSON fields. It is null for resources
// that the view does not contain.
func (view View) fields() string {
	if view == PreviewView {
		return "draft"
	}
	return "published"
}

func (view View) tags() string {
	if view == PreviewView {
		return "draft_tags"
	}
	return "published_tags"
}

// Snapshot is a resource as one view presents it. PublishedVersion is zero for
// a draft without a publication.
type Snapshot struct {
	ID               string
	ContentType      string
	Fields           seed.Fields
	Tags             []string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	FirstPublishedAt time.Time
	PublishedAt      time.Time
	Revision         int
	PublishedVersion int
}

// Property selects one value of every resource in a view. It is either a column
// or a field, which has the JSON value of the first locale that is present.
type Property struct {
	Column  Column
	Field   string
	Locales []string
}

// Equality leaves out resources without any of the given texts in a property.
type Equality struct {
	Property int // index in Search.Properties
	Texts    []string
}

// Search describes the resources of a scope that a query can match.
type Search struct {
	View        View
	ContentType string // any content type if empty
	Properties  []Property
	Equalities  []Equality
	TagIDs      []string // any assigned tag if nonempty

	// MatchFields optionally tests the candidate's fields from the selected view.
	MatchFields func(contentType string, fields seed.Fields) bool
}

// Candidate is a resource of the view with the values of Search.Properties.
// Fields have JSON values, so a stored null differs from an absent value.
type Candidate struct {
	ID     string
	Values []sql.NullString
}

// Search reads the requested values without the rest of the resources. Callers
// must compare the values themselves, because equalities only narrow the result
// where SQLite and encoding/json agree about the text.
func (tx *Tx) Search(scope Scope, kind Kind, search Search) ([]Candidate, error) {
	statement, arguments, err := search.statement(scope, kind)
	if err != nil {
		return nil, fmt.Errorf("search %s in %q/%q: %w", kind, scope.Space, scope.Environment, err)
	}
	rows, err := tx.sql.QueryContext(tx.ctx, statement, arguments...)
	if err != nil {
		return nil, fmt.Errorf("search %s in %q/%q: %w", kind, scope.Space, scope.Environment, err)
	}
	defer rows.Close()

	var candidates []Candidate
	for rows.Next() {
		var contentType string
		var unread *string
		candidate := Candidate{Values: make([]sql.NullString, len(search.Properties))}
		targets := make([]any, 0, len(search.Properties)+3)
		targets = append(targets, &candidate.ID, &contentType, &unread)
		for i := range candidate.Values {
			targets = append(targets, &candidate.Values[i])
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, fmt.Errorf("read %s candidate: %w", kind, err)
		}
		if unread != nil {
			var fields seed.Fields
			if err := json.Unmarshal([]byte(*unread), &fields); err != nil {
				return nil, fmt.Errorf("decode fields of %s %q: %w", kind, candidate.ID, err)
			}
			if search.MatchFields != nil && !search.MatchFields(contentType, fields) {
				continue
			}
			search.readFields(fields, candidate.Values)
		}
		candidates = append(candidates, candidate)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s candidates: %w", kind, err)
	}
	return candidates, nil
}

// statement selects the ID, the content type and fields for MatchFields, and
// the properties. Without MatchFields it only reads the raw fields when
// SQLite cannot extract the properties (for example, with deeply nested JSON).
func (search Search) statement(scope Scope, kind Kind) (string, []any, error) {
	contentType, unread, columns, fields := "''", "NULL", "", search.View.fields()
	from := " FROM resources"
	var arguments []any
	for _, property := range search.Properties {
		if property.Column != noColumn {
			columns += ", " + search.View.column(property.Column)
			continue
		}
		if search.MatchFields != nil {
			columns += ", NULL"
			continue
		}
		unread = "iif(json_valid(" + fields + "), NULL, " + fields + ")"
		// The operator returns a JSON null as text, which stops the fallback.
		value, paths := property.extract(fields, "->")
		columns += ", CASE WHEN json_valid(" + fields + ") THEN " + value + " END"
		arguments = append(arguments, paths...)
	}

	conditions := "space = ? AND environment = ? AND kind = ? AND " + fields + " IS NOT NULL"
	arguments = append(arguments, scope.Space, scope.Environment, kind)
	if search.ContentType != "" {
		conditions += " AND content_type = ?"
		arguments = append(arguments, search.ContentType)
	}
	if len(search.TagIDs) > 0 {
		ids, err := encodeTags(search.TagIDs)
		if err != nil {
			return "", nil, err
		}
		from += joinResourceTags
		conditions += " AND EXISTS (SELECT 1 FROM json_each(" + search.View.tags() + ") AS tag" +
			" WHERE tag.value IN (SELECT value FROM json_each(?)))"
		arguments = append(arguments, ids)
	}
	for _, equality := range search.Equalities {
		if !comparable(equality.Texts) {
			continue
		}
		operand, argument := " = ?", equality.Texts[0]
		if len(equality.Texts) > 1 {
			list, err := json.Marshal(equality.Texts)
			if err != nil {
				return "", nil, err
			}
			operand, argument = " IN (SELECT value FROM json_each(?))", string(list)
		}
		if property := search.Properties[equality.Property]; property.Column != noColumn {
			conditions += " AND " + search.View.column(property.Column) + operand
		} else {
			// The operator returns a JSON null as NULL. A fallback behind it
			// can only add candidates.
			value, paths := property.extract(fields, "->>")
			conditions += " AND CASE WHEN json_valid(" + fields + ") THEN " + value + operand + " ELSE TRUE END"
			arguments = append(arguments, paths...)
		}
		arguments = append(arguments, argument)
	}
	if search.MatchFields != nil {
		contentType, unread = "coalesce(content_type, '')", fields
	}
	return "SELECT id, " + contentType + ", " + unread + columns + from + " WHERE " + conditions + " ORDER BY id", arguments, nil
}

// extract returns an expression for the first locale with a value and its
// arguments. Field IDs and locale codes contain no quotes or backslashes.
func (property Property) extract(fields, operator string) (string, []any) {
	expression := "coalesce(NULL"
	paths := make([]any, 0, len(property.Locales))
	for _, locale := range property.Locales {
		expression += ", " + fields + " " + operator + " ?"
		paths = append(paths, `$."`+property.Field+`"."`+locale+`"`)
	}
	return expression + ")", paths
}

// comparable reports whether SQLite finds all JSON strings that encoding/json
// decodes to one of the texts. Only the latter replaces invalid characters.
func comparable(texts []string) bool {
	for _, text := range texts {
		if strings.ContainsRune(text, utf8.RuneError) || strings.ContainsRune(text, 0) {
			return false
		}
	}
	return len(texts) > 0
}

// readFields resolves the fields of a snapshot like the search statement.
func (search Search) readFields(fields seed.Fields, values []sql.NullString) {
	for i, property := range search.Properties {
		for _, locale := range property.Locales {
			if value, exists := fields[property.Field][locale]; exists {
				values[i] = sql.NullString{String: string(value), Valid: true}
				break
			}
		}
	}
}

// selectSnapshots returns a statement that reads the snapshots of one kind. Its
// arguments are those of the scope and the kind.
func (view View) selectSnapshots() string {
	return "SELECT id, content_type, " + view.fields() + ", " + view.column(CreatedAtColumn) + ", " +
		view.column(UpdatedAtColumn) + ", revision, coalesce(published_version, 0), first_published_at, published_at, " +
		view.tags() + " FROM resources" + joinResourceTags +
		" WHERE space = ? AND environment = ? AND kind = ? AND " + view.fields() + " IS NOT NULL"
}

// GetSnapshot reads a resource as the view presents it.
func (tx *Tx) GetSnapshot(view View, key Key) (Snapshot, error) {
	row := tx.sql.QueryRowContext(tx.ctx, view.selectSnapshots()+" AND id = ?",
		key.Space, key.Environment, key.Kind, key.ID)
	snapshot, err := readSnapshot(row)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read snapshot of %s %q in %q/%q: %w", key.Kind, key.ID, key.Space, key.Environment, err)
	}
	return snapshot, nil
}

// ListSnapshots reads resources as the view presents them, in the order of the
// IDs, which must be distinct.
func (tx *Tx) ListSnapshots(view View, scope Scope, kind Kind, ids []string) ([]Snapshot, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("encode %s IDs: %w", kind, err)
	}
	rows, err := tx.sql.QueryContext(tx.ctx, view.selectSnapshots()+" AND id IN (SELECT value FROM json_each(?))",
		scope.Space, scope.Environment, kind, string(list))
	if err != nil {
		return nil, fmt.Errorf("list snapshots of %s in %q/%q: %w", kind, scope.Space, scope.Environment, err)
	}
	defer rows.Close()

	positions := make(map[string]int, len(ids))
	for i, id := range ids {
		positions[id] = i
	}
	snapshots := make([]Snapshot, len(ids))
	found := 0
	for rows.Next() {
		snapshot, err := readSnapshot(rows)
		if err != nil {
			return nil, fmt.Errorf("decode snapshot of %s: %w", kind, err)
		}
		snapshots[positions[snapshot.ID]] = snapshot
		found++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate snapshots of %s: %w", kind, err)
	}
	if found != len(ids) {
		return nil, fmt.Errorf("list snapshots of %s in %q/%q: found %d of %d", kind, scope.Space, scope.Environment, found, len(ids))
	}
	return snapshots, nil
}

func readSnapshot(row interface{ Scan(...any) error }) (snapshot Snapshot, err error) {
	var fields, createdAt, updatedAt string
	var firstPublishedAt, publishedAt, tags *string
	if err := row.Scan(&snapshot.ID, &snapshot.ContentType, &fields, &createdAt, &updatedAt,
		&snapshot.Revision, &snapshot.PublishedVersion, &firstPublishedAt, &publishedAt, &tags); err != nil {
		return Snapshot{}, err
	}
	if err := json.Unmarshal([]byte(fields), &snapshot.Fields); err != nil {
		return Snapshot{}, fmt.Errorf("decode fields: %w", err)
	}
	if snapshot.Tags, err = decodeTags(tags); err != nil {
		return Snapshot{}, err
	}
	if snapshot.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return Snapshot{}, fmt.Errorf("decode creation time: %w", err)
	}
	if snapshot.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		return Snapshot{}, fmt.Errorf("decode update time: %w", err)
	}
	if firstPublishedAt != nil {
		if snapshot.FirstPublishedAt, err = time.Parse(time.RFC3339Nano, *firstPublishedAt); err != nil {
			return Snapshot{}, fmt.Errorf("decode first publication time: %w", err)
		}
	}
	if publishedAt != nil {
		if snapshot.PublishedAt, err = time.Parse(time.RFC3339Nano, *publishedAt); err != nil {
			return Snapshot{}, fmt.Errorf("decode publication time: %w", err)
		}
	}
	return snapshot, nil
}
