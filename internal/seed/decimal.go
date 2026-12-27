package seed

import (
	"cmp"
	"math"
	"strconv"
	"strings"
)

// Decimal is the value sign * 0.<digits> * 10^point without leading or trailing
// zeros in digits. All properties of zero are empty, so equal values are equal
// with ==. Converting to a float64 would round values near a limit.
type Decimal struct {
	sign   int
	digits string
	point  int
}

// ParseDecimal expects the literal of a JSON number.
func ParseDecimal(literal string) Decimal {
	mantissa, exponent, _ := strings.Cut(strings.ToLower(strings.TrimPrefix(literal, "-")), "e")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	// Atoi returns 0 without an exponent and the nearest int for a huge one.
	// The clamp prevents an overflow below.
	point, _ := strconv.Atoi(exponent)
	point = min(max(point, math.MinInt32/2), math.MaxInt32/2) + len(whole)

	digits := strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return Decimal{}
	}
	point -= len(whole+fraction) - len(digits)
	sign := 1
	if strings.HasPrefix(literal, "-") {
		sign = -1
	}
	return Decimal{sign: sign, digits: strings.TrimRight(digits, "0"), point: point}
}

// Compare returns a negative number, zero, or a positive number like cmp.Compare.
func (number Decimal) Compare(other Decimal) int {
	if number.sign != other.sign {
		return cmp.Compare(number.sign, other.sign)
	}
	return number.sign * cmp.Or(cmp.Compare(number.point, other.point), cmp.Compare(number.digits, other.digits))
}

// Exceeds reports whether the magnitude is above the limit.
func (number Decimal) Exceeds(limit int) bool {
	number.sign *= number.sign
	return number.Compare(ParseDecimal(strconv.Itoa(limit))) > 0
}

// IsInteger reports whether the value has no fraction, as in 1.0 and 1.5e1.
func (number Decimal) IsInteger() bool {
	return len(number.digits) <= number.point
}

// Int64 returns the exact value, and false for a fraction or an overflow.
func (number Decimal) Int64() (int64, bool) {
	// No int64 has more than 19 digits. The limit also keeps the padding short.
	if !number.IsInteger() || number.point > 19 {
		return 0, false
	}
	if number.sign == 0 {
		return 0, true
	}
	literal := number.digits + strings.Repeat("0", number.point-len(number.digits))
	if number.sign < 0 {
		literal = "-" + literal
	}
	value, err := strconv.ParseInt(literal, 10, 64)
	if err != nil {
		return 0, false
	}
	return value, true
}

// IsNumber reports whether a valid JSON value is a number.
func IsNumber(value []byte) bool {
	return len(value) > 0 && (value[0] == '-' || (value[0] >= '0' && value[0] <= '9'))
}
