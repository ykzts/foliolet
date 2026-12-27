package seed

import "testing"

func TestDecimalInt64IsExact(t *testing.T) {
	for _, tc := range []struct {
		literal string
		want    int64
		ok      bool
	}{
		{"1", 1, true},
		{"1.0", 1, true},
		{"1e0", 1, true},
		{"1.50e+1", 15, true},
		{"-20E-1", -2, true},
		{"0.0012e4", 12, true},
		{"100", 100, true},
		{"0", 0, true},
		{"-0", 0, true},
		{"-0.0", 0, true},
		{"0e99999999999999999999", 0, true},

		{"9007199254740992.0", 9007199254740992, true},
		{"-90071992547409920e-1", -9007199254740992, true},
		{"9007199254740993.0", 9007199254740993, true},
		{"9.223372036854775807e18", 9223372036854775807, true},
		{"-9223372036854775808.0", -9223372036854775808, true},
		{"9223372036854775808", 0, false},
		{"-9223372036854775809.0", 0, false},
		{"1e19", 0, false},
		{"1e99999999999999999999", 0, false},

		{"1.5", 0, false},
		{"15e-1", 0, false},
		{"0.1", 0, false},
		{"1e-99999999999999999999", 0, false},
		{"1.00000000000000000001", 0, false},
		{"9007199254740992.5", 0, false},
	} {
		if got, ok := ParseDecimal(tc.literal).Int64(); got != tc.want || ok != tc.ok {
			t.Errorf("%s: got %d, %t, want %d, %t", tc.literal, got, ok, tc.want, tc.ok)
		}
	}
}
