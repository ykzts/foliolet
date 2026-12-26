package seed

import (
	"errors"
	"time"
)

// dateLayouts are the ISO 8601 forms that Contentful accepts in Date fields.
// time.Parse also accepts fractional seconds wherever a layout has seconds.
var dateLayouts = []string{
	time.RFC3339,
	"2006-01-02T15:04:05",
	"2006-01-02T15:04Z07:00",
	"2006-01-02T15:04",
	time.DateOnly,
}

// ParseDate reads the value of a Date field. A missing time means midnight and
// a missing zone means UTC.
func ParseDate(value string) (time.Time, error) {
	for _, layout := range dateLayouts {
		if date, err := time.Parse(layout, value); err == nil {
			return date, nil
		}
	}
	return time.Time{}, errors.New("expected an ISO 8601 date")
}
