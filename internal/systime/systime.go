// Package systime defines the precision and format of API sys timestamps.
package systime

import "time"

// Truncate drops the sub-millisecond part of a sys timestamp.
func Truncate(value time.Time) time.Time {
	return value.Truncate(time.Millisecond)
}

// Format returns a sys timestamp in UTC with exactly three fractional digits.
func Format(value time.Time) string {
	return Truncate(value).UTC().Format("2006-01-02T15:04:05.000Z")
}
