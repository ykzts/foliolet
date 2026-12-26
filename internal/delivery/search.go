package delivery

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

var errInvalidSearch = errors.New("invalid search")

type valueKind uint8

const (
	unsupportedValue valueKind = iota
	stringValue
	longTextValue
	integerValue
	numberValue
	dateValue
	booleanValue
)

type scalar struct {
	text    string
	integer int64
	number  float64
	date    time.Time
	boolean bool
}

// typedField describes a searchable field. The kind of an array field is the
// kind of its items.
type typedField struct {
	name  string
	kind  valueKind
	array bool
}

type condition struct {
	field    typedField
	operator string
	operands []scalar
	exists   bool
}

type orderKey struct {
	field      typedField
	descending bool
}

type queryPlan struct {
	conditions []condition
	order      []orderKey
}

func compileQuery(query deliveryQuery, catalog store.Catalog) (queryPlan, error) {
	fields := map[string]typedField{
		"sys.id": {kind: stringValue}, "sys.createdAt": {kind: dateValue},
		"sys.updatedAt": {kind: dateValue}, "sys.revision": {kind: integerValue},
	}
	if query.contentType != "" {
		found := false
		for _, model := range catalog.ContentTypes {
			if model.ID == query.contentType {
				found = true
				for _, field := range model.Fields {
					fields["fields."+field.ID] = modelField(field)
				}
				break
			}
		}
		if !found {
			return queryPlan{}, fmt.Errorf("unknown content type %q", query.contentType)
		}
	}
	find := func(name string) (typedField, error) {
		if strings.HasPrefix(name, "fields.") && query.contentType == "" {
			return typedField{}, fmt.Errorf("%s requires content_type", name)
		}
		field, found := fields[name]
		if !found {
			return typedField{}, fmt.Errorf("unknown field %q for content type %q", name, query.contentType)
		}
		field.name = name
		return field, nil
	}

	var plan queryPlan
	for _, filter := range query.filters {
		field, err := find(filter.field)
		if err != nil {
			return queryPlan{}, err
		}
		condition, err := compileCondition(field, filter)
		if err != nil {
			return queryPlan{}, err
		}
		plan.conditions = append(plan.conditions, condition)
	}
	order := query.order
	if len(order) == 0 {
		order = []sortSpec{{field: "sys.updatedAt", descending: true}}
	}
	for _, term := range order {
		field, err := find(term.field)
		if err != nil {
			return queryPlan{}, err
		}
		if field.kind == unsupportedValue || field.kind == longTextValue || field.array {
			return queryPlan{}, fmt.Errorf("ordering is unsupported for %s", field.name)
		}
		plan.order = append(plan.order, orderKey{field: field, descending: term.descending})
	}
	return plan, nil
}

func modelField(field seed.FieldDefinition) typedField {
	if field.Type != "Array" {
		return typedField{kind: modelValueKind(field.Type)}
	}
	if field.Items != nil && field.Items.Type == "Symbol" {
		return typedField{kind: stringValue, array: true}
	}
	return typedField{array: true}
}

func modelValueKind(name string) valueKind {
	switch name {
	case "Symbol":
		return stringValue
	case "Text":
		return longTextValue
	case "Integer":
		return integerValue
	case "Number":
		return numberValue
	case "Date":
		return dateValue
	case "Boolean":
		return booleanValue
	default:
		return unsupportedValue
	}
}

func compileCondition(field typedField, filter filterSpec) (condition, error) {
	result := condition{field: field, operator: filter.operator}
	if filter.operator == "exists" {
		switch filter.operand {
		case "true", "false":
			result.exists = filter.operand == "true"
			return result, nil
		default:
			return condition{}, fmt.Errorf("%s[exists] expects true or false", field.name)
		}
	}
	if field.kind == unsupportedValue || field.kind == longTextValue {
		return condition{}, fmt.Errorf("filtering by value is unsupported for %s", field.name)
	}
	values := []string{filter.operand}
	switch filter.operator {
	case "lt", "lte", "gt", "gte":
		if field.kind != integerValue && field.kind != numberValue && field.kind != dateValue {
			return condition{}, fmt.Errorf("range filtering is unsupported for %s", field.name)
		}
	case "in", "nin", "all":
		if filter.operator == "all" && !field.array {
			return condition{}, fmt.Errorf("%s[all] requires an array field", field.name)
		}
		values = strings.Split(filter.operand, ",")
		if slices.Contains(values, "") {
			return condition{}, fmt.Errorf("%s[%s] expects a list of values", field.name, filter.operator)
		}
	}
	for _, value := range values {
		if field.name == "sys.id" && !seed.ValidID(value) {
			return condition{}, errors.New("sys.id expects valid resource IDs")
		}
		parsed, err := parseScalar(field.kind, value)
		if err != nil {
			return condition{}, fmt.Errorf("invalid value for %s: %w", field.name, err)
		}
		result.operands = append(result.operands, parsed)
	}
	return result, nil
}

func parseScalar(kind valueKind, value string) (scalar, error) {
	switch kind {
	case stringValue:
		return scalar{text: value}, nil
	case integerValue:
		integer, err := strconv.ParseInt(value, 10, 64)
		return scalar{integer: integer}, err
	case numberValue:
		number, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			return scalar{}, errors.New("expected a finite number")
		}
		return scalar{number: number}, nil
	case dateValue:
		date, err := parseDate(value)
		return scalar{date: date}, err
	case booleanValue:
		if value != "true" && value != "false" {
			return scalar{}, errors.New("expected true or false")
		}
		return scalar{boolean: value == "true"}, nil
	default:
		return scalar{}, errors.New("unsupported field type")
	}
}

// dateLayouts are the ISO 8601 forms that Contentful accepts in Date fields.
// time.Parse also accepts fractional seconds wherever a layout has seconds.
var dateLayouts = []string{
	time.RFC3339,
	"2006-01-02T15:04:05",
	"2006-01-02T15:04Z07:00",
	"2006-01-02T15:04",
	time.DateOnly,
}

// parseDate reads a missing time as midnight and a missing zone as UTC.
func parseDate(value string) (time.Time, error) {
	for _, layout := range dateLayouts {
		if date, err := time.Parse(layout, value); err == nil {
			return date, nil
		}
	}
	return time.Time{}, errors.New("expected an ISO 8601 date")
}

func (field typedField) read(data seed.Resource, locale localeSelection) (scalar, bool) {
	switch field.name {
	case "sys.id":
		return scalar{text: data.ID}, true
	case "sys.createdAt":
		return scalar{date: data.History.FirstPublishedAt}, true
	case "sys.updatedAt":
		return scalar{date: data.Published.PublishedAt}, true
	case "sys.revision":
		return scalar{integer: int64(data.History.Revision)}, true
	}
	raw, found := locale.value(data, strings.TrimPrefix(field.name, "fields."))
	if !found {
		return scalar{}, false
	}
	return readScalar(field.kind, raw)
}

// readArray skips items that do not have the declared type.
func (field typedField) readArray(data seed.Resource, locale localeSelection) ([]scalar, bool) {
	raw, found := locale.value(data, strings.TrimPrefix(field.name, "fields."))
	if !found {
		return nil, false
	}
	var values []json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		return nil, false
	}
	items := make([]scalar, 0, len(values))
	for _, value := range values {
		if item, ok := readScalar(field.kind, value); ok {
			items = append(items, item)
		}
	}
	return items, true
}

func readScalar(kind valueKind, raw json.RawMessage) (scalar, bool) {
	if string(raw) == "null" {
		return scalar{}, false
	}
	input := string(raw)
	if kind == stringValue || kind == dateValue {
		if err := json.Unmarshal(raw, &input); err != nil {
			return scalar{}, false
		}
	}
	result, err := parseScalar(kind, input)
	return result, err == nil
}

func compareScalars(kind valueKind, a, b scalar) int {
	switch kind {
	case stringValue:
		return cmp.Compare(a.text, b.text)
	case integerValue:
		return cmp.Compare(a.integer, b.integer)
	case numberValue:
		return cmp.Compare(a.number, b.number)
	case dateValue:
		return a.date.Compare(b.date)
	case booleanValue:
		if a.boolean == b.boolean {
			return 0
		}
		if a.boolean {
			return 1
		}
		return -1
	default:
		return 0
	}
}

func (c condition) matches(data seed.Resource, locale localeSelection) bool {
	if c.operator == "exists" {
		name, isField := strings.CutPrefix(c.field.name, "fields.")
		if !isField {
			return c.exists
		}
		_, present := locale.value(data, name)
		return present == c.exists
	}

	if c.field.array {
		return c.matchesArray(c.field.readArray(data, locale))
	}
	actual, ok := c.field.read(data, locale)
	if !ok {
		return c.excludes()
	}
	switch c.operator {
	case "ne", "nin":
		return !c.lists(actual)
	case "lt":
		return compareScalars(c.field.kind, actual, c.operands[0]) < 0
	case "lte":
		return compareScalars(c.field.kind, actual, c.operands[0]) <= 0
	case "gt":
		return compareScalars(c.field.kind, actual, c.operands[0]) > 0
	case "gte":
		return compareScalars(c.field.kind, actual, c.operands[0]) >= 0
	default:
		return c.lists(actual)
	}
}

// matchesArray follows Contentful's rules for array fields. [ne] rejects an
// array that contains the operand, but [nin] only needs one unlisted item.
func (c condition) matchesArray(items []scalar, present bool) bool {
	if !present {
		return c.excludes()
	}
	switch c.operator {
	case "ne":
		return !slices.ContainsFunc(items, c.lists)
	case "nin":
		return slices.ContainsFunc(items, func(item scalar) bool { return !c.lists(item) })
	case "all":
		for _, expected := range c.operands {
			if !slices.ContainsFunc(items, func(item scalar) bool {
				return compareScalars(c.field.kind, item, expected) == 0
			}) {
				return false
			}
		}
		return true
	default:
		return slices.ContainsFunc(items, c.lists)
	}
}

// excludes reports whether the condition rules out values, so that a resource
// without a value matches.
func (c condition) excludes() bool {
	return c.operator == "ne" || c.operator == "nin"
}

// lists reports whether the value equals one of the operands.
func (c condition) lists(value scalar) bool {
	return slices.ContainsFunc(c.operands, func(expected scalar) bool {
		return compareScalars(c.field.kind, value, expected) == 0
	})
}

type orderedValue struct {
	value   scalar
	present bool
}

type searchMatch struct {
	data seed.Resource
	keys []orderedValue
}

func selectPage(tx *store.Tx, scope store.Scope, kind store.Kind, query deliveryQuery, catalog store.Catalog, locale localeSelection) (collection, error) {
	plan, err := compileQuery(query, catalog)
	if err != nil {
		return collection{}, fmt.Errorf("%w: %s", errInvalidSearch, err)
	}
	searchLocale := locale
	if locale.all {
		searchLocale, err = selectLocale(catalog, "")
		if err != nil {
			return collection{}, err
		}
	}

	resources, err := readCandidates(tx, scope, kind, query.id)
	if err != nil {
		return collection{}, err
	}
	var matches []searchMatch
	for _, data := range resources {
		if data.Published == nil || (query.contentType != "" && data.ContentType != query.contentType) {
			continue
		}
		if !plan.matches(data, searchLocale) {
			continue
		}
		match := searchMatch{data: data, keys: make([]orderedValue, 0, len(plan.order))}
		for _, key := range plan.order {
			value, present := key.field.read(data, searchLocale)
			match.keys = append(match.keys, orderedValue{value: value, present: present})
		}
		matches = append(matches, match)
	}
	slices.SortFunc(matches, plan.compare)

	start := min(query.skip, len(matches))
	size := min(query.limit, len(matches)-start)
	items := make([]resource, 0, size)
	for _, match := range matches[start : start+size] {
		items = append(items, publishedResource(scope, kind, match.data, locale))
	}
	return collection{
		Sys: responseSys{Type: "Array"}, Total: len(matches),
		Skip: query.skip, Limit: query.limit, Items: items,
	}, nil
}

func readCandidates(tx *store.Tx, scope store.Scope, kind store.Kind, id string) ([]seed.Resource, error) {
	if id == "" {
		return tx.List(scope, kind)
	}
	data, err := tx.Get(store.Key{Scope: scope, Kind: kind, ID: id})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return []seed.Resource{data}, nil
}

func (plan queryPlan) matches(data seed.Resource, locale localeSelection) bool {
	for _, condition := range plan.conditions {
		if !condition.matches(data, locale) {
			return false
		}
	}
	return true
}

func (plan queryPlan) compare(a, b searchMatch) int {
	for i, order := range plan.order {
		first, second := a.keys[i], b.keys[i]
		if first.present != second.present {
			if first.present {
				return -1
			}
			return 1
		}
		if !first.present {
			continue
		}
		difference := compareScalars(order.field.kind, first.value, second.value)
		if difference != 0 {
			if order.descending {
				return -difference
			}
			return difference
		}
	}
	return strings.Compare(a.data.ID, b.data.ID)
}
