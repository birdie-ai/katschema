package compiled

import (
	"cmp"
	"math"
	"math/big"
	"slices"
)

// coveredByUnion is called when no single branch accepts the whole source type.
// It checks whether the branches together accept every value the source allows.
// For example, one branch can accept empty lists and another all nonempty lists.
func (source Type) coveredByUnion(target Type) bool {
	if source.Kind() == Refined {
		d := source.constraint().data()
		if d.flags&constraintEnum != 0 {
			for _, id := range source.a.constraintEnums[d.enum.off : d.enum.off+d.enum.len] {
				if !source.a.Type(id).SubtypeOf(target) {
					return false
				}
			}
			return true
		}
	}

	base := source
	for base.Kind() == Refined {
		base = base.Base()
	}
	switch base.Kind() {
	case Int, Real:
		return source.numericCoverage(target, base.Kind())
	case String, List, Tuple, Object:
		return source.lengthUnionCoverage(target)
	default:
		return false
	}
}

type coverageInterval[T any] struct {
	lower, upper             T
	hasLower, hasUpper       bool
	lowerClosed, upperClosed bool
}

// A tag can keep (int, x < 0 || x > 0, tag) nested inside a larger sum.
// Visit both ranges with their bounds intact.
func (t Type) visitUnionLeaves(visit func(Type)) {
	for t.Kind() == Refined && t.constraint().id == 0 {
		t = t.Base()
	}
	if t.Kind() != Sum {
		visit(t)
		return
	}
	for _, id := range t.a.sum(t.id) {
		t.a.Type(id).visitUnionLeaves(visit)
	}
}

// The source is a numeric interval. The target can be one numeric leaf or
// a sum whose leaves contribute intervals and individual enum points.
func (source Type) numericCoverage(target Type, kind Kind) bool {
	// Count a float branch only if the source guarantees its values can
	// convert to that format. A float64 value can be too large for float32.
	format := source.constraint().data().format
	want, ok := source.numericInterval(kind, format)
	if !ok {
		return false
	}
	var intervals []coverageInterval[Type]
	var projectToIntegers bool
	target.visitUnionLeaves(func(member Type) {
		memberKind := kind
		// An integer source may use the integer points of a real branch.
		// A real source still needs real branches to cover decimal tokens.
		if kind == Int && (member.Kind() == Real || member.Kind() == RealAtom || member.Base().Kind() == Real) {
			memberKind = Real
			projectToIntegers = true
		}
		if interval, ok := member.numericInterval(memberKind, format); ok {
			intervals = append(intervals, interval)
			return
		}
		if member.Kind() != Refined || member.Base().Kind() != memberKind {
			return
		}
		d := member.constraint().data()
		if d.flags != constraintEnum {
			return
		}
		for _, atom := range member.a.constraintEnums[d.enum.off : d.enum.off+d.enum.len] {
			if interval, ok := member.a.Type(atom).numericInterval(memberKind, format); ok {
				intervals = append(intervals, interval)
			}
		}
	})
	if projectToIntegers {
		projected := make([]coverageInterval[integerCut], len(intervals))
		for i, interval := range intervals {
			projected[i] = projectIntegerInterval(interval)
		}
		return intervalsCover(projectIntegerInterval(want), projected, compareIntegerCuts, nil)
	}
	var adjacent func(Type, Type) bool
	if kind == Int {
		adjacent = consecutiveIntegers
	}
	return intervalsCover(want, intervals, compareAtoms, adjacent)
}

func (typ Type) numericInterval(kind Kind, sourceFormat floatFmt) (coverageInterval[Type], bool) {
	if typ.Kind() == kind {
		return coverageInterval[Type]{}, true
	}
	if atom, ok := typ.literal(); ok {
		// The integer literal 1 rejects 1.0. To fill the gap between
		// the real ranges x < 1 and x > 1, we need the real literal 1.0.
		if kind == Int && atom.Kind() == IntAtom || kind == Real && atom.Kind() == RealAtom {
			return coverageInterval[Type]{
				lower:       atom,
				upper:       atom,
				hasLower:    true,
				hasUpper:    true,
				lowerClosed: true,
				upperClosed: true,
			}, true
		}
		return coverageInterval[Type]{}, false
	}
	if typ.Kind() != Refined || typ.Base().Kind() != kind {
		return coverageInterval[Type]{}, false
	}
	d := typ.constraint().data()
	var flags boundFlags
	var lower, upper TypeID
	switch {
	case kind == Int && d.flags == constraintInt:
		flags, lower, upper = d.intFlags, d.intMin, d.intMax
		flags |= minInclusive | maxInclusive
	case kind == Real && d.flags & ^(constraintReal|constraintFloatConv) == 0 && floatFmtSubset(sourceFormat, d.format):
		flags, lower, upper = d.realFlags, d.realMin, d.realMax
	default:
		return coverageInterval[Type]{}, false
	}
	return coverageInterval[Type]{
		lower:       typ.a.Type(lower),
		upper:       typ.a.Type(upper),
		hasLower:    flags&hasMin != 0,
		hasUpper:    flags&hasMax != 0,
		lowerClosed: flags&minInclusive != 0,
		upperClosed: flags&maxInclusive != 0,
	}, true
}

func consecutiveIntegers(lower, upper Type) bool {
	left, _ := lower.IntValue()
	right, _ := upper.IntValue()
	left.Add(left, big.NewInt(1))
	return left.Cmp(right) == 0
}

func (source Type) lengthUnionCoverage(target Type) bool {
	base, want, ok := source.lengthInterval()
	if !ok {
		return false
	}
	var intervals []coverageInterval[int64]
	target.visitUnionLeaves(func(member Type) {
		memberBase, interval, ok := member.lengthInterval()
		if ok && base.SubtypeOf(memberBase) {
			intervals = append(intervals, interval)
		}
	})
	return intervalsCover(want, intervals, cmp.Compare[int64], func(lower, upper int64) bool {
		return lower < math.MaxInt64 && lower+1 == upper
	})
}

// lengthInterval returns the allowed lengths and the type they apply to.
// The caller still checks element and field types. For example, [1] has
// length 1, but a branch for lists of strings rejects it.
func (typ Type) lengthInterval() (Type, coverageInterval[int64], bool) {
	if typ.Kind() == Refined {
		d := typ.constraint().data()
		if d.flags & ^constraintLen != 0 {
			return Type{}, coverageInterval[int64]{}, false
		}
		base, interval, ok := typ.Base().lengthInterval()
		if !ok {
			return Type{}, coverageInterval[int64]{}, false
		}
		if d.lenFlags&hasMin != 0 && d.lenMin > interval.lower {
			interval.lower = d.lenMin
		}
		if d.lenFlags&hasMax != 0 && (!interval.hasUpper || d.lenMax < interval.upper) {
			interval.upper, interval.hasUpper = d.lenMax, true
		}
		return base, interval, true
	}
	bounds, ok := typ.containerLength()
	if typ.Kind() == String {
		bounds = lenBounds{
			flags: hasMin,
		}
		ok = true
	}
	if !ok {
		return Type{}, coverageInterval[int64]{}, false
	}
	return typ, coverageInterval[int64]{
		lower:       bounds.min,
		upper:       bounds.max,
		hasLower:    true,
		hasUpper:    bounds.flags&hasMax != 0,
		lowerClosed: true,
		upperClosed: true,
	}, true
}

// intervalsCover walks the ranges from left to right, looking for gaps in
// the source range. For integers and lengths, adjacent lets us join ranges
// like x <= 2 and x >= 3. There's no integer between 2 and 3.
func intervalsCover[T any](source coverageInterval[T], intervals []coverageInterval[T], compare func(T, T) int, adjacent func(T, T) bool) bool {
	if intervalEmpty(source, compare) {
		return true
	}
	slices.SortFunc(intervals, func(a, b coverageInterval[T]) int {
		if !a.hasLower {
			if !b.hasLower {
				return 0
			}
			return -1
		}
		if !b.hasLower {
			return 1
		}
		if order := compare(a.lower, b.lower); order != 0 {
			return order
		}
		if a.lowerClosed == b.lowerClosed {
			return 0
		}
		// Put x >= 2 before x > 2 so we see the range that includes 2 first.
		if a.lowerClosed {
			return -1
		}
		return 1
	})
	var covered coverageInterval[T]
	started := false
	for _, interval := range intervals {
		if intervalEmpty(interval, compare) {
			continue
		}
		if !started {
			if interval.hasUpper && source.hasLower {
				order := compare(interval.upper, source.lower)
				if order < 0 || order == 0 && (!interval.upperClosed || !source.lowerClosed) {
					continue
				}
			}
			if interval.hasLower {
				if !source.hasLower {
					return false
				}
				order := compare(interval.lower, source.lower)
				if order > 0 || order == 0 && source.lowerClosed && !interval.lowerClosed {
					return false
				}
			}
			covered, started = interval, true
		} else {
			if interval.hasLower && covered.hasUpper {
				order := compare(interval.lower, covered.upper)
				gap := order > 0 || order == 0 && !interval.lowerClosed && !covered.upperClosed
				if gap && !(adjacent != nil && interval.lowerClosed && covered.upperClosed && adjacent(covered.upper, interval.lower)) {
					return false
				}
			}
			if !interval.hasUpper {
				covered.hasUpper = false
			} else if covered.hasUpper {
				order := compare(interval.upper, covered.upper)
				if order > 0 || order == 0 && interval.upperClosed {
					covered.upper, covered.upperClosed = interval.upper, interval.upperClosed
				}
			}
		}
		if !covered.hasUpper {
			return true
		}
		if source.hasUpper {
			order := compare(covered.upper, source.upper)
			if order > 0 || order == 0 && (!source.upperClosed || covered.upperClosed) {
				return true
			}
		}
	}
	return false
}

func intervalEmpty[T any](interval coverageInterval[T], compare func(T, T) int) bool {
	if !interval.hasLower || !interval.hasUpper {
		return false
	}
	order := compare(interval.lower, interval.upper)
	return order > 0 || order == 0 && (!interval.lowerClosed || !interval.upperClosed)
}
