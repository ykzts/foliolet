package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ykzts/foliolet/internal/seed"
)

// Column is a publication property that is stored outside the snapshot.
type Column string

const (
	IDColumn               Column = "id"
	RevisionColumn         Column = "revision"
	PublishedAtColumn      Column = "published_at"
	FirstPublishedAtColumn Column = "first_published_at"
)

// Property selects one value of every published resource. It is either a column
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

// Search describes the published resources of a scope that a query can match.
type Search struct {
	ContentType string // any content type if empty
	Properties  []Property
	Equalities  []Equality
}

// Candidate is a published resource with the values of Search.Properties.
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
		var unread *string
		candidate := Candidate{Values: make([]sql.NullString, len(search.Properties))}
		targets := make([]any, 0, len(search.Properties)+2)
		targets = append(targets, &candidate.ID, &unread)
		for i := range candidate.Values {
			targets = append(targets, &candidate.Values[i])
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, fmt.Errorf("read %s candidate: %w", kind, err)
		}
		if unread != nil {
			if err := search.readFields(*unread, candidate.Values); err != nil {
				return nil, fmt.Errorf("decode publication of %s %q: %w", kind, candidate.ID, err)
			}
		}
		candidates = append(candidates, candidate)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s candidates: %w", kind, err)
	}
	return candidates, nil
}

// statement selects the ID, the snapshot if SQLite cannot read it, and the
// properties. SQLite limits the nesting of JSON more strictly than seeds do.
func (search Search) statement(scope Scope, kind Kind) (string, []any, error) {
	unread, columns := "NULL", ""
	var arguments []any
	for _, property := range search.Properties {
		if property.Column != "" {
			columns += ", " + string(property.Column)
			continue
		}
		unread = "iif(json_valid(published), NULL, published)"
		// The operator returns a JSON null as text, which stops the fallback.
		value, paths := property.extract("->")
		columns += ", CASE WHEN json_valid(published) THEN " + value + " END"
		arguments = append(arguments, paths...)
	}

	conditions := "space = ? AND environment = ? AND kind = ? AND published IS NOT NULL"
	arguments = append(arguments, scope.Space, scope.Environment, kind)
	if search.ContentType != "" {
		conditions += " AND content_type = ?"
		arguments = append(arguments, search.ContentType)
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
		if property := search.Properties[equality.Property]; property.Column != "" {
			conditions += " AND " + string(property.Column) + operand
		} else {
			// The operator returns a JSON null as NULL. A fallback behind it
			// can only add candidates.
			value, paths := property.extract("->>")
			conditions += " AND CASE WHEN json_valid(published) THEN " + value + operand + " ELSE TRUE END"
			arguments = append(arguments, paths...)
		}
		arguments = append(arguments, argument)
	}
	return "SELECT id, " + unread + columns + " FROM resources WHERE " + conditions + " ORDER BY id", arguments, nil
}

// extract returns an expression for the first locale with a value and its
// arguments. Field IDs and locale codes contain no quotes or backslashes.
func (property Property) extract(operator string) (string, []any) {
	expression := "coalesce(NULL"
	paths := make([]any, 0, len(property.Locales))
	for _, locale := range property.Locales {
		expression += ", published " + operator + " ?"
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
func (search Search) readFields(snapshot string, values []sql.NullString) error {
	var fields seed.Fields
	if err := json.Unmarshal([]byte(snapshot), &fields); err != nil {
		return err
	}
	for i, property := range search.Properties {
		for _, locale := range property.Locales {
			if value, exists := fields[property.Field][locale]; exists {
				values[i] = sql.NullString{String: string(value), Valid: true}
				break
			}
		}
	}
	return nil
}

// GetPublished reads a published resource without its draft.
func (tx *Tx) GetPublished(key Key) (seed.Resource, error) {
	row := tx.sql.QueryRowContext(tx.ctx, "SELECT "+publishedColumns+`
		FROM resources WHERE space = ? AND environment = ? AND kind = ? AND id = ? AND published IS NOT NULL`,
		key.Space, key.Environment, key.Kind, key.ID)
	resource, err := readResource(row)
	if err != nil {
		return seed.Resource{}, fmt.Errorf("read published %s %q in %q/%q: %w", key.Kind, key.ID, key.Space, key.Environment, err)
	}
	return resource, nil
}

// ListPublished reads published resources without their drafts in the order of
// the IDs, which must be distinct.
func (tx *Tx) ListPublished(scope Scope, kind Kind, ids []string) ([]seed.Resource, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("encode %s IDs: %w", kind, err)
	}
	rows, err := tx.sql.QueryContext(tx.ctx, "SELECT "+publishedColumns+`
		FROM resources WHERE space = ? AND environment = ? AND kind = ? AND published IS NOT NULL
		AND id IN (SELECT value FROM json_each(?))`, scope.Space, scope.Environment, kind, string(list))
	if err != nil {
		return nil, fmt.Errorf("list published %s in %q/%q: %w", kind, scope.Space, scope.Environment, err)
	}
	defer rows.Close()

	positions := make(map[string]int, len(ids))
	for i, id := range ids {
		positions[id] = i
	}
	resources := make([]seed.Resource, len(ids))
	found := 0
	for rows.Next() {
		resource, err := readResource(rows)
		if err != nil {
			return nil, fmt.Errorf("decode published %s: %w", kind, err)
		}
		resources[positions[resource.ID]] = resource
		found++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate published %s: %w", kind, err)
	}
	if found != len(ids) {
		return nil, fmt.Errorf("list published %s in %q/%q: found %d of %d", kind, scope.Space, scope.Environment, found, len(ids))
	}
	return resources, nil
}
