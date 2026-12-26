package delivery

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ccbrown/api-fu/graphql"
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
	data   seed.Resource
	locale localeSelection
}

type graphCollection struct {
	total int
	skip  int
	limit int
	items []graphNode
}

func graphReader(field graphql.FieldContext) *graphRead {
	return field.Context.Value(graphReadKey{}).(*graphRead)
}

func (read *graphRead) locale(field graphql.FieldContext, parent localeSelection) (localeSelection, error) {
	if preview, _ := field.Arguments["preview"].(bool); preview {
		return localeSelection{}, errGraphQLPreview
	}
	code, explicit := field.Arguments["locale"].(string)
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

func (read *graphRead) node(kind store.Kind, id, contentType string, locale localeSelection) (any, error) {
	data, err := read.tx.GetPublished(store.Key{Scope: read.scope, Kind: kind, ID: id})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, errGraphQLRead
	case contentType != "" && data.ContentType != contentType:
		return nil, nil
	default:
		return graphNode{data: data, locale: locale}, nil
	}
}

func resolveGraphEntry(kind store.Kind, contentType string) func(graphql.FieldContext) (any, error) {
	return func(field graphql.FieldContext) (any, error) {
		read := graphReader(field)
		locale, err := read.locale(field, localeSelection{})
		if err != nil {
			return nil, err
		}
		return read.node(kind, field.Arguments["id"].(string), contentType, locale)
	}
}

func graphLinkField(name string, kind store.Kind, target graphql.Type, contentType string) *graphql.FieldDefinition {
	return &graphql.FieldDefinition{Type: target, Arguments: graphReadArguments(), Resolve: func(field graphql.FieldContext) (any, error) {
		read := graphReader(field)
		parent := field.Object.(graphNode)
		locale, err := read.locale(field, parent.locale)
		if err != nil {
			return nil, err
		}
		raw, _ := locale.value(parent.data, name)
		var reference link
		if json.Unmarshal(raw, &reference) != nil || reference.Sys.Type != "Link" ||
			reference.Sys.LinkType != string(kind) || reference.Sys.ID == "" {
			return nil, nil
		}
		return read.node(kind, reference.Sys.ID, contentType, locale)
	}}
}

func graphFieldValue(field graphql.FieldContext, name string) (json.RawMessage, error) {
	node := field.Object.(graphNode)
	locale, err := graphReader(field).locale(field, node.locale)
	if err != nil {
		return nil, err
	}
	raw, _ := locale.value(node.data, name)
	return raw, nil
}

func graphScalarField(name string, kind valueKind) *graphql.FieldDefinition {
	return &graphql.FieldDefinition{Type: graphScalarType(kind), Arguments: graphLocaleArguments(), Resolve: func(field graphql.FieldContext) (any, error) {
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
	}}
}

func resolveGraphAssetURL(field graphql.FieldContext) (any, error) {
	raw, err := graphFieldValue(field, "file")
	if err != nil {
		return nil, err
	}
	read := graphReader(field)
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

func graphLimit(args map[string]any) int {
	if limit, ok := args["limit"].(int); ok {
		return limit
	}
	return collectionLimit
}

func resolveGraphCollection(kind store.Kind, model seed.ContentType) func(graphql.FieldContext) (any, error) {
	return func(field graphql.FieldContext) (any, error) {
		read := graphReader(field)
		locale, err := read.locale(field, localeSelection{})
		if err != nil {
			return nil, err
		}
		query, err := graphSearch(field.Arguments, model)
		if err != nil {
			return nil, err
		}
		resources, total, err := searchPublishedPage(read.tx, read.scope, kind, query, read.catalog, locale)
		if errors.Is(err, errInvalidSearch) {
			return nil, err
		}
		if err != nil {
			return nil, errGraphQLRead
		}
		items := make([]graphNode, 0, len(resources))
		for _, data := range resources {
			items = append(items, graphNode{data: data, locale: locale})
		}
		return graphCollection{total: total, skip: query.skip, limit: query.limit, items: items}, nil
	}
}

func graphSearch(args map[string]any, model seed.ContentType) (deliveryQuery, error) {
	skip, _ := args["skip"].(int)
	query := deliveryQuery{contentType: model.ID, skip: skip, limit: graphLimit(args)}
	if query.skip < 0 {
		return deliveryQuery{}, errors.New("GraphQL skip must be non-negative")
	}
	if query.limit < 0 || query.limit > maxCollectionLimit {
		return deliveryQuery{}, fmt.Errorf("GraphQL limit must be between 0 and %d", maxCollectionLimit)
	}
	if terms, ok := args["order"].([]any); ok {
		for _, value := range terms {
			query.order = append(query.order, value.(sortSpec))
		}
	}
	where, _ := args["where"].(map[string]any)
	sys, _ := where["sys"].(map[string]any)
	if id, ok := sys["id"].(string); ok {
		query.filters = append(query.filters, filterSpec{field: "sys.id", operand: id})
	}
	for _, field := range model.Fields {
		if value := where[graphName(field.ID, false)]; value != nil && graphScalarType(modelValueKind(field.Type)) != nil {
			query.filters = append(query.filters, filterSpec{field: "fields." + field.ID, operand: fmt.Sprint(value)})
		}
	}
	return query, nil
}
