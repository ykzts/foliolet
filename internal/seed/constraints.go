package seed

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Constraint is a field validation that is enforced on publication. Min and Max
// are JSON numbers that limit a size or range, and nil without a limit. Allowed
// holds the values of an "in" rule.
type Constraint struct {
	Rule     string
	Min, Max json.RawMessage
	Allowed  []json.RawMessage
}

// constrainedTypes lists the types of values that each supported rule applies to.
var constrainedTypes = map[string][]string{
	"size":  {"Symbol", "Text", "Array"},
	"range": {"Integer", "Number"},
	"in":    {"Symbol", "Text", "Integer", "Number"},
}

// Constraints reads the validations of a field or of its array items. It also
// returns the names of the rules that are not enforced for the type.
func Constraints(fieldType string, validations []json.RawMessage) (constraints []Constraint, unsupported []string, err error) {
	for i, validation := range validations {
		var rules map[string]json.RawMessage
		if json.Unmarshal(validation, &rules) != nil || rules == nil {
			return nil, nil, fmt.Errorf("validations[%d]: expected an object", i)
		}
		for _, name := range slices.Sorted(maps.Keys(rules)) {
			if name == "message" {
				continue
			}
			if !slices.Contains(constrainedTypes[name], fieldType) {
				unsupported = append(unsupported, name)
				continue
			}
			constraint := Constraint{Rule: name}
			if name == "in" {
				if json.Unmarshal(rules[name], &constraint.Allowed) != nil || constraint.Allowed == nil {
					err = errors.New("expected a list of values")
				}
			} else {
				constraint.Min, constraint.Max, err = parseLimits(rules[name])
			}
			if err != nil {
				return nil, nil, fmt.Errorf("validations[%d].%s: %w", i, name, err)
			}
			constraints = append(constraints, constraint)
		}
	}
	return constraints, unsupported, nil
}

// parseLimits accepts null for a missing limit, as Contentful does.
func parseLimits(value json.RawMessage) (minimum, maximum json.RawMessage, err error) {
	var limits map[string]json.RawMessage
	if json.Unmarshal(value, &limits) != nil || limits == nil {
		return nil, nil, errors.New("expected an object with min or max")
	}
	for _, name := range slices.Sorted(maps.Keys(limits)) {
		if name != "min" && name != "max" {
			return nil, nil, fmt.Errorf("unknown property %q, expected min or max", name)
		}
		limit := limits[name]
		if string(limit) == "null" {
			delete(limits, name)
		} else if limit[0] != '-' && (limit[0] < '0' || limit[0] > '9') {
			return nil, nil, fmt.Errorf("%s: expected a number", name)
		}
	}
	return limits["min"], limits["max"], nil
}
