package management

import (
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"

	"github.com/ykzts/foliolet/internal/seed"
)

const (
	defaultListLimit = 100
	maxListLimit     = 1000
)

type listQuery struct {
	skip        int
	limit       int
	contentType string
}

// parseQuery accepts the named options and the access_token of any request.
func parseQuery(raw string, options ...string) (listQuery, error) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return listQuery{}, invalid("Malformed query parameters.")
	}
	parsed := listQuery{limit: defaultListLimit}
	for _, name := range slices.Sorted(maps.Keys(query)) {
		if name == "access_token" {
			continue
		}
		if !slices.Contains(options, name) {
			return listQuery{}, invalid(fmt.Sprintf("Unsupported query option %q.", name))
		}
		values := query[name]
		if len(values) != 1 {
			return listQuery{}, invalid(fmt.Sprintf("Query option %q expects one value.", name))
		}
		switch name {
		case "skip":
			parsed.skip, err = boundedInteger(name, values[0], math.MaxInt)
		case "limit":
			parsed.limit, err = boundedInteger(name, values[0], maxListLimit)
		case "content_type":
			if !seed.ValidID(values[0]) {
				err = invalid(`Query option "content_type" expects one content type ID.`)
			}
			parsed.contentType = values[0]
		}
		if err != nil {
			return listQuery{}, err
		}
	}
	return parsed, nil
}

func boundedInteger(name, value string, maximum int) (int, error) {
	integer, err := strconv.Atoi(value)
	if err != nil || integer < 0 || integer > maximum {
		return 0, invalid(fmt.Sprintf("Query option %q expects an integer from 0 to %d.", name, maximum))
	}
	return integer, nil
}

// paginate describes only the requested page. The total counts every match.
func paginate[S, T any](query listQuery, matches []S, describe func(S) T) collection[T] {
	start := min(query.skip, len(matches))
	size := min(query.limit, len(matches)-start)
	items := make([]T, 0, size)
	for _, match := range matches[start : start+size] {
		items = append(items, describe(match))
	}
	return collection[T]{
		Sys: system{Type: "Array"}, Total: len(matches), Skip: query.skip, Limit: query.limit, Items: items,
	}
}
