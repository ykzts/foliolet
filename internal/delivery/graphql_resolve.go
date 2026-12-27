package delivery

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/99designs/gqlgen/graphql"
	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

var (
	errGraphQLPreview = errors.New("GraphQL preview is unsupported")
	errGraphQLRead    = errors.New("The published resource could not be read")
)

type graphRead struct {
	tx        *store.Tx
	scope     store.Scope
	catalog   store.Catalog
	library   *files.Library
	assetBase string
	locales   map[string]localeSelection
}

type graphNode struct {
	data   store.Snapshot
	locale localeSelection
}

// graphLink is an item of a link collection. The execution reads its target
// only when a query selects the items.
type graphLink struct {
	kind         store.Kind
	id           string
	contentTypes []string
	locale       localeSelection
}

// graphCollection holds graphNode, graphLink or nil items.
type graphCollection struct {
	total int
	skip  int
	limit int
	items []any
}

func (read *graphRead) locale(field graphField, parent localeSelection) (localeSelection, error) {
	if preview, _ := field.args["preview"].(bool); preview {
		return localeSelection{}, errGraphQLPreview
	}
	code, explicit := field.args["locale"].(string)
	if explicit && (code == "" || code == "*") {
		return localeSelection{}, errors.New("GraphQL locale must name a configured locale")
	}
	if !explicit && parent.code != "" {
		return parent, nil
	}
	if locale, found := read.locales[code]; found {
		return locale, nil
	}
	locale, err := selectLocale(read.catalog, code)
	if err != nil {
		return localeSelection{}, err
	}
	read.locales[code] = locale
	return locale, nil
}

// node returns nil for a missing or unpublished resource and for one whose
// content type is not listed. An empty list accepts every content type.
func (read *graphRead) node(kind store.Kind, id string, contentTypes []string, locale localeSelection) (any, error) {
	data, err := read.tx.GetSnapshot(store.PublishedView, store.Key{Scope: read.scope, Kind: kind, ID: id})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, errGraphQLRead
	case len(contentTypes) != 0 && !slices.Contains(contentTypes, data.ContentType):
		return nil, nil
	default:
		return graphNode{data: data, locale: locale}, nil
	}
}

func resolveGraphEntry(kind store.Kind, contentType string) func(graphField) (any, error) {
	var contentTypes []string
	if contentType != "" {
		contentTypes = []string{contentType}
	}
	return func(field graphField) (any, error) {
		read := field.read
		locale, err := read.locale(field, localeSelection{})
		if err != nil {
			return nil, err
		}
		return read.node(kind, field.args["id"].(string), contentTypes, locale)
	}
}

func graphLinkField(name string, kind store.Kind, contentTypes []string) graphResolve {
	return func(field graphField) (any, error) {
		read := field.read
		parent := field.source.(graphNode)
		locale, err := read.locale(field, parent.locale)
		if err != nil {
			return nil, err
		}
		raw, _ := locale.value(parent.data, name)
		id := graphLinkID(raw, kind)
		if id == "" {
			return nil, nil
		}
		return read.node(kind, id, contentTypes, locale)
	}
}

// graphLinkID returns an empty string for a value that is not a link to a
// resource of the given kind.
func graphLinkID(raw json.RawMessage, kind store.Kind) string {
	var reference link
	if json.Unmarshal(raw, &reference) != nil || reference.Sys.Type != "Link" || reference.Sys.LinkType != string(kind) {
		return ""
	}
	return reference.Sys.ID
}

// graphLinksField pages through an array of links in its stored order. Links
// without a visible target keep their position and count toward the total.
func graphLinksField(name string, kind store.Kind, contentTypes []string) graphResolve {
	return func(field graphField) (any, error) {
		parent := field.source.(graphNode)
		locale, err := field.read.locale(field, parent.locale)
		if err != nil {
			return nil, err
		}
		skip, limit, err := graphPage(field.args)
		if err != nil {
			return nil, err
		}
		raw, _ := locale.value(parent.data, name)
		links := graphElements(raw)
		start := min(skip, len(links))
		page := links[start : start+min(limit, len(links)-start)]
		items := make([]any, len(page))
		for i, element := range page {
			if id := graphLinkID(element, kind); id != "" {
				items[i] = graphLink{kind: kind, id: id, contentTypes: contentTypes, locale: locale}
			}
		}
		return graphCollection{total: len(links), skip: skip, limit: limit, items: items}, nil
	}
}

func graphSymbolsField(name string) graphResolve {
	return func(field graphField) (any, error) {
		raw, err := graphFieldValue(field, name)
		if err != nil {
			return nil, err
		}
		elements := graphElements(raw)
		if elements == nil {
			return nil, nil
		}
		symbols := make([]any, len(elements))
		for i, element := range elements {
			if value, ok := readScalar(stringValue, element); ok {
				symbols[i] = value.text
			}
		}
		return symbols, nil
	}
}

// graphElements returns nil for a value that is not an array.
func graphElements(raw json.RawMessage) []json.RawMessage {
	var elements []json.RawMessage
	if json.Unmarshal(raw, &elements) != nil {
		return nil
	}
	return elements
}

func graphFieldValue(field graphField, name string) (json.RawMessage, error) {
	node := field.source.(graphNode)
	locale, err := field.read.locale(field, node.locale)
	if err != nil {
		return nil, err
	}
	raw, _ := locale.value(node.data, name)
	return raw, nil
}

func graphScalarField(name string, kind valueKind) graphResolve {
	return func(field graphField) (any, error) {
		raw, err := graphFieldValue(field, name)
		if err != nil {
			return nil, err
		}
		value, ok := readScalar(kind, raw)
		if !ok {
			return nil, nil
		}
		switch kind {
		case integerValue:
			return value.integer, nil
		case numberValue:
			return value.number, nil
		case booleanValue:
			return value.boolean, nil
		case dateValue:
			var date string
			_ = json.Unmarshal(raw, &date)
			return date, nil
		default:
			return value.text, nil
		}
	}
}

func resolveGraphAssetURL(field graphField) (any, error) {
	raw, err := graphFieldValue(field, "file")
	if err != nil {
		return nil, err
	}
	read := field.read
	var file struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(read.library.Expand(read.assetBase, raw), &file) != nil || file.URL == "" {
		return nil, nil
	}
	if strings.HasPrefix(file.URL, "//") {
		return "https:" + file.URL, nil
	}
	return file.URL, nil
}

func resolveGraphCollection(kind store.Kind, model seed.ContentType) func(graphField) (any, error) {
	return func(field graphField) (any, error) {
		read := field.read
		locale, err := read.locale(field, localeSelection{})
		if err != nil {
			return nil, err
		}
		query, err := graphSearch(field.args, model)
		if err != nil {
			return nil, err
		}
		resources, total, err := searchSnapshots(read.tx, store.PublishedView, read.scope, kind, query, read.catalog, locale)
		if errors.Is(err, errInvalidSearch) {
			return nil, err
		}
		if err != nil {
			return nil, errGraphQLRead
		}
		items := make([]any, 0, len(resources))
		for _, data := range resources {
			items = append(items, graphNode{data: data, locale: locale})
		}
		return graphCollection{total: total, skip: query.skip, limit: query.limit, items: items}, nil
	}
}

func graphPage(args map[string]any) (int, int, error) {
	skip, err := graphql.UnmarshalInt32(args["skip"])
	if err != nil || skip < 0 {
		return 0, 0, errors.New("GraphQL skip must be a non-negative Int")
	}
	limit := int32(collectionLimit)
	if args["limit"] != nil {
		limit, err = graphql.UnmarshalInt32(args["limit"])
	}
	if err != nil || limit < 0 || limit > maxCollectionLimit {
		return 0, 0, fmt.Errorf("GraphQL limit must be between 0 and %d", maxCollectionLimit)
	}
	return int(skip), int(limit), nil
}

func graphSearch(args map[string]any, model seed.ContentType) (deliveryQuery, error) {
	skip, limit, err := graphPage(args)
	if err != nil {
		return deliveryQuery{}, err
	}
	query := deliveryQuery{contentType: model.ID, skip: skip, limit: limit}
	where, _ := args["where"].(map[string]any)
	sys, _ := where["sys"].(map[string]any)
	if id, ok := sys["id"].(string); ok {
		query.filters = append(query.filters, filterSpec{field: "sys.id", operand: id})
	}
	order, err := graphOrder(args["order"], model)
	if err != nil {
		return deliveryQuery{}, err
	}
	query.order = order
	for _, field := range model.Fields {
		kind := modelValueKind(field.Type)
		value := where[graphName(field.ID, false)]
		if value == nil || graphScalarType(kind) == "" {
			continue
		}
		if kind == integerValue {
			if _, err := graphql.UnmarshalInt32(value); err != nil {
				return deliveryQuery{}, fmt.Errorf("%s expects a GraphQL Int", field.ID)
			}
		}
		query.filters = append(query.filters, filterSpec{field: "fields." + field.ID, operand: fmt.Sprint(value)})
	}
	return query, nil
}

func graphOrder(value any, model seed.ContentType) ([]sortSpec, error) {
	if value == nil {
		return nil, nil
	}
	terms, ok := value.([]any)
	if !ok {
		terms = []any{value}
	}
	fields := map[string]string{"sys_id": "sys.id"}
	for _, field := range model.Fields {
		if graphScalarType(modelValueKind(field.Type)) != "" {
			fields[graphName(field.ID, false)] = "fields." + field.ID
		}
	}
	order := make([]sortSpec, 0, len(terms))
	for _, term := range terms {
		name, _ := term.(string)
		separator := strings.LastIndexByte(name, '_')
		if separator < 0 {
			return nil, fmt.Errorf("Unsupported GraphQL order %q", name)
		}
		field, suffix := fields[name[:separator]], name[separator+1:]
		if field == "" || (suffix != "ASC" && suffix != "DESC") {
			return nil, fmt.Errorf("Unsupported GraphQL order %q", name)
		}
		order = append(order, sortSpec{field: field, descending: suffix == "DESC"})
	}
	return order, nil
}
