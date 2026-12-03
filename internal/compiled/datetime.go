package compiled

import (
	"cmp"
	"time"
)

// stringFmt is an intrinsic format constraint for strings. Values are still strings;
// the format restricts which strings are accepted.
type stringFmt uint8

// dateTimeValue is a datetime as a UTC instant, so every spelling of the same
// instant has the same value.
type dateTimeValue struct {
	sec  int64 // seconds since the Unix epoch
	nsec int32 // [0, 1e9)
}

const (
	noStrFmt stringFmt = iota
	dateTimeFmt
)

func (a *Arena) internDateTime() TypeID {
	c := a.internConstraint(normConstraint{strFormat: dateTimeFmt})
	return a.internRefinedNamed(a.str, c, 0, a.internString("datetime"))
}

func stringHasFormat(s string, format stringFmt) bool {
	switch format {
	case dateTimeFmt:
		_, ok := parseDateTime(s)
		return ok
	default:
		panic(format)
	}
}

func parseDateTime(s string) (dateTimeValue, bool) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return dateTimeValue{}, false
	}
	return dateTimeValue{sec: t.Unix(), nsec: int32(t.Nanosecond())}, true
}

func compareDateTimes(x, y dateTimeValue) int {
	if c := cmp.Compare(x.sec, y.sec); c != 0 {
		return c
	}
	return cmp.Compare(x.nsec, y.nsec)
}
