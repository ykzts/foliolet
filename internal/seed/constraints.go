package seed

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
)

// Constraint is a field validation that is enforced on publication. Min and Max
// are JSON numbers that limit a size or range, and nil without a limit. Allowed
// holds the values of an "in" rule. Pattern belongs to a "regexp" rule, and its
// JavaScript source and flags are in Expression. ContentTypes lists the IDs of a
// "linkContentType" rule.
type Constraint struct {
	Rule         string
	Min, Max     json.RawMessage
	Allowed      []json.RawMessage
	Pattern      *regexp.Regexp
	Expression   string
	ContentTypes []string
}

// constrainedTypes lists the types of values that each supported rule applies to.
var constrainedTypes = map[string][]string{
	"size":            {"Symbol", "Text", "Array"},
	"range":           {"Integer", "Number"},
	"in":              {"Symbol", "Text", "Integer", "Number"},
	"regexp":          {"Symbol", "Text"},
	"unique":          {"Symbol", "Integer", "Number"},
	"linkContentType": {"Link"},
}

// Constraints reads the validations of a field. It also describes the rules
// that are not enforced.
func (field FieldDefinition) Constraints() (constraints []Constraint, unsupported []string, err error) {
	return readConstraints(FieldType{Type: field.Type, LinkType: field.LinkType, Validations: field.Validations}, false)
}

// Constraints reads the validations of array items in the same way.
func (items FieldType) Constraints() (constraints []Constraint, unsupported []string, err error) {
	return readConstraints(items, true)
}

func readConstraints(field FieldType, items bool) (constraints []Constraint, unsupported []string, err error) {
	for i, validation := range field.Validations {
		var rules map[string]json.RawMessage
		if json.Unmarshal(validation, &rules) != nil || rules == nil {
			return nil, nil, fmt.Errorf("validations[%d]: expected an object", i)
		}
		for _, name := range slices.Sorted(maps.Keys(rules)) {
			if name == "message" {
				continue
			}
			if !slices.Contains(constrainedTypes[name], field.Type) || (name == "unique" && items) {
				unsupported = append(unsupported, fmt.Sprintf("validation %q is not supported for type %q", name, field.Type))
				continue
			}
			if name == "linkContentType" && field.LinkType == "Asset" {
				unsupported = append(unsupported, fmt.Sprintf("validation %q is not supported for links to assets", name))
				continue
			}
			constraint, enforced, err := parseConstraint(name, rules[name])
			var pattern *patternError
			if errors.As(err, &pattern) {
				unsupported = append(unsupported, fmt.Sprintf("validation %q has an unsupported expression: %v", name, err))
			} else if err != nil {
				return nil, nil, fmt.Errorf("validations[%d].%s: %w", i, name, err)
			} else if enforced {
				constraints = append(constraints, constraint)
			}
		}
	}
	return constraints, unsupported, nil
}

// parseConstraint reads the value of a supported rule. A rule without an effect
// is valid but not enforced.
func parseConstraint(name string, value json.RawMessage) (constraint Constraint, enforced bool, err error) {
	constraint.Rule, enforced = name, true
	switch name {
	case "in":
		if json.Unmarshal(value, &constraint.Allowed) != nil || constraint.Allowed == nil {
			err = errors.New("expected a list of values")
		}
	case "regexp":
		constraint.Pattern, constraint.Expression, err = parseExpression(value)
	case "unique":
		if json.Unmarshal(value, &enforced) != nil || string(value) == "null" {
			err = errors.New("expected true or false")
		}
	case "linkContentType":
		var ids []*string
		if json.Unmarshal(value, &ids) != nil || ids == nil || slices.Contains(ids, nil) {
			err = errors.New("expected a list of content type IDs")
			break
		}
		for _, id := range ids {
			constraint.ContentTypes = append(constraint.ContentTypes, *id)
		}
		enforced = len(ids) > 0
	default:
		constraint.Min, constraint.Max, err = parseLimits(value)
	}
	return constraint, enforced, err
}

// patternError describes a well-formed rule whose expression has no equivalent.
type patternError struct{ error }

func parseExpression(value json.RawMessage) (*regexp.Regexp, string, error) {
	var rule struct{ Pattern, Flags *string }
	if json.Unmarshal(value, &rule) != nil || rule.Pattern == nil {
		return nil, "", errors.New("expected an object with a pattern and optional flags")
	}
	var flags string
	if rule.Flags != nil {
		flags = *rule.Flags
	}
	expression := "/" + *rule.Pattern + "/" + flags
	pattern, err := compilePattern(*rule.Pattern, flags)
	if err != nil {
		return nil, "", &patternError{fmt.Errorf("%s: %w", expression, err)}
	}
	return pattern, expression, nil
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
