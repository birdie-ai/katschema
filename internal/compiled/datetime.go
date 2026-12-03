package compiled

import "time"

// stringFmt is an intrinsic format constraint for strings. Values are still strings;
// the format restricts which strings are accepted.
type stringFmt uint8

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
		_, err := time.Parse(time.RFC3339, s)
		return err == nil
	default:
		panic(format)
	}
}
