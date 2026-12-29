package delivery

import (
	"cmp"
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
	"github.com/ykzts/foliolet/internal/systime"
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

func (kind valueKind) isText() bool {
	return kind == stringValue || kind == longTextValue
}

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
	name     string
	kind     valueKind
	array    bool
	linkID   bool
	property int // index in the properties of the search
}

type condition struct {
	field    typedField
	operator string
	operands []scalar
	terms    []matchTerm
	exists   bool
}

type orderKey struct {
	field      typedField
	descending bool
	foldID     bool
}

type filterPlan struct {
	search     store.Search
	conditions []condition
	properties map[string]int
}

type queryPlan struct {
	filterPlan
	references []referencePlan
	order      []orderKey
}

var sysColumns = map[string]store.Column{
	"sys.id": store.IDColumn, "sys.createdAt": store.CreatedAtColumn,
	"sys.updatedAt": store.UpdatedAtColumn, "sys.revision": store.RevisionColumn,
}

func compileQuery(query deliveryQuery, catalog store.Catalog, locale localeSelection) (queryPlan, error) {
	model, err := searchModel(catalog, query.contentType)
	if err != nil {
		return queryPlan{}, err
	}
	fields := map[string]typedField{
		"sys.id": {kind: stringValue}, "sys.createdAt": {kind: dateValue},
		"sys.updatedAt": {kind: dateValue}, "sys.revision": {kind: integerValue},
	}
	for _, field := range model.Fields {
		fields["fields."+field.ID] = modelField(field)
	}
	plan := queryPlan{filterPlan: newFilterPlan(query.contentType)}
	if len(query.textTerms) > 0 {
		plan.search.MatchFields = compileTextSearch(query.textTerms, query.contentType, catalog, locale)
	}
	find := func(name string) (typedField, error) {
		if strings.HasPrefix(name, "fields.") && query.contentType == "" {
			return typedField{}, fmt.Errorf("%s requires content_type", name)
		}
		field, found := fields[name]
		if !found {
			return typedField{}, fmt.Errorf("unknown field %q for content type %q", name, query.contentType)
		}
		field.name, field.property = name, plan.property(name, locale)
		return field, nil
	}

	filters := query.filters
	if query.id != "" {
		filters = append(slices.Clone(filters), filterSpec{field: "sys.id", operand: query.id})
	}
	var referenceFilters []filterSpec
	for _, filter := range filters {
		if _, declared := fields[filter.field]; !declared && query.contentType != "" {
			referenceFilters = append(referenceFilters, filter)
			continue
		}
		field, err := find(filter.field)
		if err != nil {
			return queryPlan{}, err
		}
		if err := plan.addFilter(field, filter); err != nil {
			return queryPlan{}, err
		}
	}
	if err := plan.compileReferences(referenceFilters, model, catalog, locale); err != nil {
		return queryPlan{}, err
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
		plan.order = append(plan.order, orderKey{field: field, descending: term.descending, foldID: term.foldID})
	}
	return plan, nil
}

// searchModel leaves out the omitted fields, so that queries cannot use them.
func searchModel(catalog store.Catalog, id string) (seed.ContentType, error) {
	if id == "" {
		return seed.ContentType{}, nil
	}
	for _, model := range catalog.ContentTypes {
		if model.ID == id {
			return withoutOmitted(model), nil
		}
	}
	return seed.ContentType{}, fmt.Errorf("unknown content type %q", id)
}

func withoutOmitted(model seed.ContentType) seed.ContentType {
	model.Fields = slices.DeleteFunc(slices.Clone(model.Fields), func(field seed.FieldDefinition) bool { return field.Omitted })
	return model
}

func newFilterPlan(contentType string) filterPlan {
	return filterPlan{search: store.Search{ContentType: contentType}, properties: make(map[string]int)}
}

func (plan *filterPlan) property(name string, locale localeSelection) int {
	if index, found := plan.properties[name]; found {
		return index
	}
	property := store.Property{Column: sysColumns[name]}
	if id, isField := strings.CutPrefix(name, "fields."); isField {
		property.Field, property.Locales = id, locale.codes(plan.search.ContentType, id)
	}
	index := len(plan.search.Properties)
	plan.properties[name] = index
	plan.search.Properties = append(plan.search.Properties, property)
	return index
}

func (plan *filterPlan) addFilter(field typedField, filter filterSpec) error {
	condition, err := compileCondition(field, filter)
	if err != nil {
		return err
	}
	plan.conditions = append(plan.conditions, condition)
	if texts := condition.texts(); len(texts) > 0 {
		plan.search.Equalities = append(plan.search.Equalities, store.Equality{Property: field.property, Texts: texts})
	}
	return nil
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
	if filter.operator == "match" {
		if !field.fullText() {
			return condition{}, fmt.Errorf("full-text search is unsupported for %s", field.name)
		}
		result.terms = parseMatch(filter.operand)
		if len(result.terms) == 0 {
			return condition{}, fmt.Errorf("%s[match] expects a word of at least %d characters", field.name, minMatchLength)
		}
		return result, nil
	}
	if filter.operator == "contains" {
		if !field.fullText() {
			return condition{}, fmt.Errorf("substring filtering is unsupported for %s", field.name)
		}
		result.operands = []scalar{{text: strings.ToLower(filter.operand)}}
		return result, nil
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
		if (field.name == "sys.id" || field.linkID) && !seed.ValidID(value) {
			return condition{}, fmt.Errorf("%s expects valid resource IDs", field.name)
		}
		parsed, err := parseScalar(field.kind, value)
		if err != nil {
			return condition{}, fmt.Errorf("invalid value for %s: %w", field.name, err)
		}
		result.operands = append(result.operands, parsed)
	}
	return result, nil
}

// fullText reports whether the field holds a single text value for text search.
func (field typedField) fullText() bool {
	return field.kind.isText() && !field.array && !field.linkID && field.name != "sys.id"
}

func parseScalar(kind valueKind, value string) (scalar, error) {
	switch kind {
	case stringValue, longTextValue:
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
		date, err := seed.ParseDate(value)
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

// texts returns the operands if the condition only matches one of them.
func (c condition) texts() []string {
	if c.field.kind != stringValue || c.field.array || c.field.linkID || (c.operator != "" && c.operator != "in") {
		return nil
	}
	texts := make([]string, 0, len(c.operands))
	for _, operand := range c.operands {
		texts = append(texts, operand.text)
	}
	return texts
}

// read parses the value of a candidate. Only fields have JSON values.
func (field typedField) read(candidate store.Candidate) (scalar, bool) {
	value := candidate.Values[field.property]
	if !value.Valid {
		return scalar{}, false
	}
	if field.linkID {
		id := entryLinkID(value.String)
		return scalar{text: id}, id != ""
	}
	if strings.HasPrefix(field.name, "fields.") {
		return readScalar(field.kind, json.RawMessage(value.String))
	}
	result, err := parseScalar(field.kind, value.String)
	// Compare the precision of the sys timestamps that the API exposes, even
	// when a seed or an existing database stores additional fractional digits.
	if field.kind == dateValue {
		result.date = systime.Truncate(result.date)
	}
	return result, err == nil
}

// readArray skips items that do not have the declared type.
func (field typedField) readArray(candidate store.Candidate) ([]scalar, bool) {
	value := candidate.Values[field.property]
	if !value.Valid {
		return nil, false
	}
	var values []json.RawMessage
	if err := json.Unmarshal([]byte(value.String), &values); err != nil || values == nil {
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

// readScalar reads a JSON value. Unlike the operands of a query, an Integer can
// have any JSON notation without a fraction, such as 1.0 or 1.5e1.
func readScalar(kind valueKind, raw json.RawMessage) (scalar, bool) {
	if string(raw) == "null" {
		return scalar{}, false
	}
	if kind == integerValue {
		if !seed.IsNumber(raw) {
			return scalar{}, false
		}
		integer, ok := seed.ParseDecimal(string(raw)).Int64()
		return scalar{integer: integer}, ok
	}
	input := string(raw)
	if kind == stringValue || kind == longTextValue || kind == dateValue {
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

func (c condition) matches(candidate store.Candidate) bool {
	if c.operator == "exists" {
		if c.field.linkID {
			_, present := c.field.read(candidate)
			return present == c.exists
		}
		return candidate.Values[c.field.property].Valid == c.exists
	}

	if c.field.array {
		return c.matchesArray(c.field.readArray(candidate))
	}
	actual, ok := c.field.read(candidate)
	if !ok {
		return c.excludes()
	}
	switch c.operator {
	case "ne", "nin":
		return !c.lists(actual)
	case "match":
		return matchesText(c.terms, actual.text)
	case "contains":
		return strings.Contains(strings.ToLower(actual.text), c.operands[0].text)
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
	id   string
	keys []orderedValue
}

func selectPage(tx *store.Tx, view store.View, scope store.Scope, kind store.Kind, query deliveryQuery, catalog store.Catalog, locale localeSelection) (collection, error) {
	snapshots, total, err := searchSnapshots(tx, view, scope, kind, query, catalog, locale)
	if err != nil {
		return collection{}, err
	}
	items := make([]resource, 0, len(snapshots))
	for _, data := range snapshots {
		items = append(items, describeResource(scope, kind, data, locale))
	}
	return collection{
		Sys: responseSys{Type: "Array"}, Total: total,
		Skip: query.skip, Limit: query.limit, Items: items,
	}, nil
}

func searchSnapshots(tx *store.Tx, view store.View, scope store.Scope, kind store.Kind, query deliveryQuery, catalog store.Catalog, locale localeSelection) ([]store.Snapshot, int, error) {
	searchLocale := locale
	if locale.all {
		var err error
		if searchLocale, err = selectLocale(catalog, ""); err != nil {
			return nil, 0, err
		}
	}
	plan, err := compileQuery(query, catalog, searchLocale)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %s", errInvalidSearch, err)
	}

	plan.search.View = view
	plan.search.TagIDs = query.tagIDs
	candidates, err := tx.Search(scope, kind, plan.search)
	if err != nil {
		return nil, 0, err
	}
	candidates = slices.DeleteFunc(candidates, func(candidate store.Candidate) bool { return !plan.matches(candidate) })
	for _, reference := range plan.references {
		candidates, err = reference.filter(tx, view, scope, candidates)
		if err != nil {
			return nil, 0, err
		}
	}
	var matches []searchMatch
	for _, candidate := range candidates {
		match := searchMatch{id: candidate.ID, keys: make([]orderedValue, 0, len(plan.order))}
		for _, key := range plan.order {
			value, present := key.field.read(candidate)
			if key.foldID {
				value.text = strings.ToLower(value.text)
			}
			match.keys = append(match.keys, orderedValue{value: value, present: present})
		}
		matches = append(matches, match)
	}
	slices.SortFunc(matches, plan.compare)

	start := min(query.skip, len(matches))
	size := min(query.limit, len(matches)-start)
	ids := make([]string, 0, size)
	for _, match := range matches[start : start+size] {
		ids = append(ids, match.id)
	}
	snapshots, err := tx.ListSnapshots(view, scope, kind, ids)
	return snapshots, len(matches), err
}

func (plan filterPlan) matches(candidate store.Candidate) bool {
	for _, condition := range plan.conditions {
		if !condition.matches(candidate) {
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
		if order.foldID && difference == 0 {
			// IDs are case-sensitive. Break folded ties before applying the direction.
			difference = strings.Compare(a.id, b.id)
		}
		if difference != 0 {
			if order.descending {
				return -difference
			}
			return difference
		}
	}
	return strings.Compare(a.id, b.id)
}
