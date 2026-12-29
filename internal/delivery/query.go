package delivery

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const maxCollectionLimit = 1000

type deliveryQuery struct {
	id          string
	locale      string
	include     int
	skip        int
	limit       int
	contentType string
	textTerms   []matchTerm
	filters     []filterSpec
	tagIDs      []string
	order       []sortSpec
	selected    []string
}

type filterSpec struct {
	field    string
	operator string
	operand  string
}

type sortSpec struct {
	field      string
	descending bool
	foldID     bool
}

func parseQuery(raw string, kind store.Kind, collection bool) (deliveryQuery, error) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return deliveryQuery{}, fmt.Errorf("malformed query parameters: %w", err)
	}
	parsed := deliveryQuery{limit: collectionLimit}
	entryCollection := collection && kind == store.Entry
	if entryCollection {
		parsed.include = defaultIncludeDepth
	}

	for _, name := range slices.Sorted(maps.Keys(query)) {
		if name == "access_token" {
			continue
		}
		values := query[name]
		if len(values) != 1 {
			return deliveryQuery{}, fmt.Errorf("%s expects one value", name)
		}
		value := values[0]
		switch {
		case name == "locale":
			if value == "" {
				return deliveryQuery{}, errors.New("locale expects one locale code")
			}
			parsed.locale = value
		case name == "include" && entryCollection:
			depth, err := boundedInteger(name, value, maxIncludeDepth)
			if err != nil {
				return deliveryQuery{}, err
			}
			parsed.include = depth
		case name == "skip" && collection:
			skip, err := boundedInteger(name, value, math.MaxInt)
			if err != nil {
				return deliveryQuery{}, err
			}
			parsed.skip = skip
		case name == "limit" && collection:
			limit, err := boundedInteger(name, value, maxCollectionLimit)
			if err != nil {
				return deliveryQuery{}, err
			}
			parsed.limit = limit
		case name == "content_type" && entryCollection:
			if !seed.ValidID(value) {
				return deliveryQuery{}, errors.New("content_type expects one content type ID")
			}
			parsed.contentType = value
		case name == "query" && entryCollection:
			parsed.textTerms = parseMatch(value)
			if len(parsed.textTerms) == 0 {
				return deliveryQuery{}, fmt.Errorf("query expects a word of at least %d characters", minMatchLength)
			}
		case name == "sys.id" && collection:
			if !seed.ValidID(value) {
				return deliveryQuery{}, errors.New("sys.id expects one resource ID")
			}
			parsed.id = value
		case name == "metadata.tags.sys.id[in]" && collection:
			ids := strings.Split(value, ",")
			for _, id := range ids {
				if !seed.ValidID(id) {
					return deliveryQuery{}, fmt.Errorf("%s expects a comma-separated list of tag IDs", name)
				}
			}
			parsed.tagIDs = ids
		case name == "order" && collection:
			for _, term := range strings.Split(value, ",") {
				field, descending := strings.CutPrefix(term, "-")
				if !validSearchField(field) {
					return deliveryQuery{}, fmt.Errorf("invalid order field %q", field)
				}
				parsed.order = append(parsed.order, sortSpec{
					field: field, descending: descending, foldID: field == "sys.id",
				})
			}
		case name == "select":
			// Contentful ignores select when reading a single resource.
			if !collection {
				continue
			}
			if value == "" {
				return deliveryQuery{}, errors.New("select expects a list of properties")
			}
			parsed.selected = strings.Split(value, ",")
		case collection:
			filter, err := parseFilter(name, value)
			if err != nil {
				return deliveryQuery{}, err
			}
			parsed.filters = append(parsed.filters, filter)
		default:
			return deliveryQuery{}, fmt.Errorf("unsupported query option %q", name)
		}
	}
	return parsed, nil
}

func boundedInteger(name, value string, maximum int) (int, error) {
	integer, err := strconv.Atoi(value)
	if err != nil || integer < 0 || integer > maximum {
		return 0, fmt.Errorf("%s expects an integer from 0 to %d", name, maximum)
	}
	return integer, nil
}

func parseFilter(name, value string) (filterSpec, error) {
	field, operator, hasOperator := strings.Cut(name, "[")
	// The content model determines whether fields.* names are field IDs or
	// reference paths. A path can be longer than an individual field ID.
	if !strings.HasPrefix(field, "fields.") && !validSearchField(field) {
		return filterSpec{}, fmt.Errorf("unsupported query option %q", name)
	}
	if hasOperator {
		var closed bool
		operator, closed = strings.CutSuffix(operator, "]")
		if !closed {
			return filterSpec{}, fmt.Errorf("invalid filter operator in %q", name)
		}
		switch operator {
		case "ne", "in", "nin", "all", "exists", "lt", "lte", "gt", "gte", "match":
		default:
			return filterSpec{}, fmt.Errorf("unsupported filter operator %q", operator)
		}
	}
	return filterSpec{field: field, operator: operator, operand: value}, nil
}

func validSearchField(field string) bool {
	if id, ok := strings.CutPrefix(field, "fields."); ok {
		return seed.ValidID(id)
	}
	switch field {
	case "sys.id", "sys.createdAt", "sys.updatedAt", "sys.revision":
		return true
	default:
		return false
	}
}
