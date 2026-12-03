package compiled

import (
	"math/big"

	"github.com/birdie-ai/katschema/math/decimal"
)

// An integer cut denotes base or base+1. Keeping the last unit separate
// lets us use a boundary such as 1e1000000000+1 without expanding its zeros.
type integerCut struct {
	base  decimal.Number
	after bool
}

// Represent the integers in the interval as [lower, upper). For example,
// (1.2, 4] becomes [2, 5), and the singleton {1.2} becomes [2, 2).
func projectIntegerInterval(r coverageInterval[Type]) coverageInterval[integerCut] {
	out := coverageInterval[integerCut]{
		hasLower:    r.hasLower,
		hasUpper:    r.hasUpper,
		lowerClosed: true,
	}
	if r.hasLower {
		out.lower = cutAt(r.lower, !r.lowerClosed)
	}
	if r.hasUpper {
		out.upper = cutAt(r.upper, r.upperClosed)
	}
	return out
}

// At an integral endpoint the cut is the endpoint or its successor.
// At a fractional endpoint both cuts are its ceiling.
func cutAt(atom Type, after bool) integerCut {
	n, _ := atom.a.realNumber(atom.id)
	if n.Exp < 0 {
		// Compiled real atoms have no trailing coefficient zeros, so this
		// truncation always discards a nonzero fraction.
		after = !n.Neg
		size := int64(len(n.Digits)) + n.Exp
		if size > 0 {
			n.Digits = n.Digits[:size]
		} else {
			n.Digits = []byte{'0'}
			n.Neg = false
		}
		n.Exp = 0
	}
	return integerCut{
		base:  n,
		after: after,
	}
}

func compareIntegerCuts(a, b integerCut) int {
	order := compareDecimalNumbers(a.base, b.base)
	if a.after == b.after {
		return order
	}
	// Only the smaller base can catch up by adding one.
	if !a.after {
		return -compareIntegerCuts(b, a)
	}
	if order >= 0 {
		return 1
	}
	if neighboringIntegers(a.base, b.base) {
		return 0
	}
	return -1
}

// a < b are integers. When both have implicit trailing zeros their
// difference is at least ten. Otherwise take a unit step on an operand
// whose digits are all present, without expanding the other operand.
func neighboringIntegers(a, b decimal.Number) bool {
	step := int64(1)
	if a.Exp > 0 {
		if b.Exp > 0 {
			return false
		}
		a, b = b, a
		step = -1
	}
	var next big.Int
	next.SetString(string(a.Digits), 10)
	if a.Neg {
		next.Neg(&next)
	}
	next.Add(&next, big.NewInt(step))
	negative := next.Sign() < 0
	next.Abs(&next)
	moved := decimal.Number{
		Digits: next.Append(nil, 10),
		Neg:    negative,
	}
	return compareDecimalNumbers(moved, b) == 0
}
