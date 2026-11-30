package compiled

import (
	"testing"
)

func TestStringHasDateTimeFormat(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		in    string
		valid bool
	}{
		{name: "utc", in: "2024-01-31T10:00:00Z", valid: true},
		{name: "positive offset", in: "2024-01-31T10:00:00+02:00", valid: true},
		{name: "negative offset", in: "2024-01-31T10:00:00-03:30", valid: true},
		{name: "unknown local offset", in: "2024-01-31T10:00:00-00:00", valid: true},
		{name: "one fraction digit", in: "2024-01-31T10:00:00.5Z", valid: true},
		{name: "nanoseconds", in: "2024-01-31T10:00:00.123456789+00:00", valid: true},
		{name: "more than nanoseconds", in: "2024-01-31T10:00:00.1234567890123Z", valid: true},
		{name: "min year", in: "0000-01-01T00:00:00Z", valid: true},
		{name: "max year", in: "9999-12-31T23:59:59Z", valid: true},
		{name: "leap day", in: "2024-02-29T12:00:00Z", valid: true},
		{name: "leap day in year multiple of 400", in: "2000-02-29T12:00:00Z", valid: true},
		{name: "single digit hour", in: "2024-01-31T1:00:00Z", valid: true},
		{name: "comma fraction separator", in: "2024-01-31T10:00:00,5Z", valid: true},
		{name: "offset hour 24", in: "2024-01-31T10:00:00+24:00", valid: true},

		{name: "empty", in: ""},
		{name: "date only", in: "2024-01-31"},
		{name: "missing offset", in: "2024-01-31T10:00:00"},
		{name: "fraction without offset", in: "2024-01-31T10:00:00.5"},
		{name: "lowercase t", in: "2024-01-31t10:00:00Z"},
		{name: "lowercase z", in: "2024-01-31T10:00:00z"},
		{name: "space separator", in: "2024-01-31 10:00:00Z"},
		{name: "hour 24", in: "2024-01-31T24:00:00Z"},
		{name: "minute 60", in: "2024-01-31T10:60:00Z"},
		{name: "leap second", in: "2024-12-31T23:59:60Z"},
		{name: "month 13", in: "2024-13-01T00:00:00Z"},
		{name: "day 32", in: "2024-01-32T00:00:00Z"},
		{name: "leap day in non-leap year", in: "2023-02-29T00:00:00Z"},
		{name: "leap day in year multiple of 100", in: "1900-02-29T00:00:00Z"},
		{name: "day 31 in 30-day month", in: "2024-04-31T00:00:00Z"},
		{name: "empty fraction", in: "2024-01-31T10:00:00.Z"},
		{name: "trailing space", in: "2024-01-31T10:00:00Z "},
		{name: "offset without colon", in: "2024-01-31T10:00:00+0200"},
		{name: "five digit year", in: "20240-01-31T10:00:00Z"},
		{name: "single digit month", in: "2024-1-31T10:00:00Z"},
		{name: "non-ascii digits", in: "２０２４-01-31T10:00:00Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := stringHasFormat(tc.in, dateTimeFmt); got != tc.valid {
				t.Fatalf("stringHasFormat(%q, dateTimeFmt) = %v, want %v", tc.in, got, tc.valid)
			}
		})
	}
}
