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
	errGraphQLPreview = errors.New("GraphQL preview requires the preview address. Start Foliolet with --preview-addr and send the query there")
	errGraphQLRead    = errors.New("The resource could not be read")
)

type graphRead struct {
	tx           *store.Tx
	scope        store.Scope
	catalog      store.Catalog
	library      *files.Library
	assetBase    string
	locales      map[string]localeSelection
	allowPreview bool
}

// graphLinkError describes a link that has no usable target. The type and field
// are the GraphQL names from the schema.
type graphLinkError struct {
	code           string
	typeName       string
	field          string
	linkType       string
	linkID         string
	linkingEntryID string
	reason         string
}

func (err *graphLinkError) Error() string {
	return fmt.Sprintf("Query execution error. Link to %s '%s' on field '%s' within type '%s' %s (linking entry '%s')",
		strings.ToLower(err.linkType), err.linkID, err.field, err.typeName, err.reason, err.linkingEntryID)
}

// extensions follows the error format of the Contentful GraphQL Content API.
func (err *graphLinkError) extensions() map[string]any {
	return map[string]any{"contentful": map[string]any{
		"code": err.code,
		"details": map[string]any{
			"type": err.typeName, "field": err.field, "linkType": err.linkType,
			"linkId": err.linkID, "linkingEntryId": err.linkingEntryID,
		},
	}}
}

// graphNode keeps the selections that its links inherit.
type graphNode struct {
	data   store.Snapshot
	locale localeSelection
	view   store.View
}

type graphCollection struct {
	total int
	skip  int
	limit int
	items []graphNode
}

func (read *graphRead) locale(field graphField, parent localeSelection) (localeSelection, error) {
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

func (read *graphRead) view(field graphField, parent store.View) (store.View, error) {
	preview, explicit := field.args["preview"].(bool)
	switch {
	case !explicit:
		return parent, nil
	case !preview:
		return store.PublishedView, nil
	case !read.allowPreview:
		return store.PublishedView, errGraphQLPreview
	default:
		return store.PreviewView, nil
	}
}

func (read *graphRead) snapshot(view store.View, kind store.Kind, id string) (data store.Snapshot, found bool, err error) {
	data, err = read.tx.GetSnapshot(view, store.Key{Scope: read.scope, Kind: kind, ID: id})
	if errors.Is(err, sql.ErrNoRows) {
		return store.Snapshot{}, false, nil
	}
	if err != nil {
		return store.Snapshot{}, false, errGraphQLRead
	}
	return data, true, nil
}

func resolveGraphEntry(kind store.Kind, contentType string) func(graphField) (any, error) {
	return func(field graphField) (any, error) {
		read := field.read
		view, err := read.view(field, store.PublishedView)
		if err != nil {
			return nil, err
		}
		locale, err := read.locale(field, localeSelection{})
		if err != nil {
			return nil, err
		}
		data, found, err := read.snapshot(view, kind, field.args["id"].(string))
		if err != nil || !found || data.ContentType != contentType {
			return nil, err
		}
		return graphNode{data: data, locale: locale, view: view}, nil
	}
}

// graphLinkField reports a link without a target in the selected view, or with a
// target outside a non-empty list of content types. An unset field has no error.
func graphLinkField(typeName, name string, kind store.Kind, contentTypes []string) graphResolve {
	return func(field graphField) (any, error) {
		read := field.read
		parent := field.source.(graphNode)
		view, err := read.view(field, parent.view)
		if err != nil {
			return nil, err
		}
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
		data, found, err := read.snapshot(view, kind, reference.Sys.ID)
		if err != nil {
			return nil, err
		}
		broken := graphLinkError{
			typeName: typeName, field: graphName(name, false),
			linkType: reference.Sys.LinkType, linkID: reference.Sys.ID, linkingEntryID: parent.data.ID,
		}
		if !found {
			broken.code, broken.reason = "UNRESOLVABLE_LINK", "cannot be resolved"
			return nil, &broken
		}
		if len(contentTypes) != 0 && !slices.Contains(contentTypes, data.ContentType) {
			broken.code = "UNEXPECTED_LINKED_CONTENT_TYPE"
			broken.reason = fmt.Sprintf("has content type '%s', expected '%s'", data.ContentType, strings.Join(contentTypes, "' or '"))
			return nil, &broken
		}
		return graphNode{data: data, locale: locale, view: view}, nil
	}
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
		view, err := read.view(field, store.PublishedView)
		if err != nil {
			return nil, err
		}
		locale, err := read.locale(field, localeSelection{})
		if err != nil {
			return nil, err
		}
		query, err := graphSearch(field.args, model)
		if err != nil {
			return nil, err
		}
		resources, total, err := searchSnapshots(read.tx, view, read.scope, kind, query, read.catalog, locale)
		if errors.Is(err, errInvalidSearch) {
			return nil, err
		}
		if err != nil {
			return nil, errGraphQLRead
		}
		items := make([]graphNode, 0, len(resources))
		for _, data := range resources {
			items = append(items, graphNode{data: data, locale: locale, view: view})
		}
		return graphCollection{total: total, skip: query.skip, limit: query.limit, items: items}, nil
	}
}

func graphSearch(args map[string]any, model seed.ContentType) (deliveryQuery, error) {
	skip, err := graphql.UnmarshalInt32(args["skip"])
	if err != nil || skip < 0 {
		return deliveryQuery{}, errors.New("GraphQL skip must be a non-negative Int")
	}
	limit := int32(collectionLimit)
	if args["limit"] != nil {
		limit, err = graphql.UnmarshalInt32(args["limit"])
	}
	if err != nil || limit < 0 || limit > maxCollectionLimit {
		return deliveryQuery{}, fmt.Errorf("GraphQL limit must be between 0 and %d", maxCollectionLimit)
	}
	query := deliveryQuery{contentType: model.ID, skip: int(skip), limit: int(limit)}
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
