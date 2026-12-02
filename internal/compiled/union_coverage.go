package compiled

import (
	"cmp"
	"math"
	"math/big"
	"slices"
)

// coveredByUnion handles sources whose values are collectively covered by
// several alternatives, after the individual subtype checks have failed.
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
		return source.numericUnionCoverage(target, base.Kind())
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

func (source Type) numericUnionCoverage(target Type, kind Kind) bool {
	// A float restriction on an alternative is satisfied only when the
	// source already guarantees conversion to that format.
	format := source.constraint().data().format
	want, ok := source.numericInterval(kind, format)
	if !ok {
		return false
	}
	var intervals []coverageInterval[Type]
	for _, id := range target.a.sum(target.id) {
		member := target.a.Type(id)
		if interval, ok := member.numericInterval(kind, format); ok {
			intervals = append(intervals, interval)
			continue
		}
		if member.Kind() != Refined || member.Base().Kind() != kind {
			continue
		}
		d := member.constraint().data()
		if d.flags != constraintEnum {
			continue
		}
		for _, atom := range member.a.constraintEnums[d.enum.off : d.enum.off+d.enum.len] {
			if interval, ok := member.a.Type(atom).numericInterval(kind, format); ok {
				intervals = append(intervals, interval)
			}
		}
	}
	var adjacent func(Type, Type) bool
	if kind == Int {
		adjacent = consecutiveIntegers
	}
	return intervalsCover(want, intervals, compareAtoms, adjacent)
}

func (typ Type) numericInterval(kind Kind, sourceFormat floatFmt) (coverageInterval[Type], bool) {
	for typ.Kind() == Refined && typ.constraint().id == 0 {
		typ = typ.Base()
	}
	if typ.Kind() == kind {
		return coverageInterval[Type]{}, true
	}
	if atom, ok := typ.literal(); ok {
		// Integer literals do not accept decimal syntax for the same value.
		// Only a real literal can fill a point in a real interval.
		if kind == Int && atom.Kind() == IntAtom || kind == Real && atom.Kind() == RealAtom {
			return coverageInterval[Type]{
				lower: atom, upper: atom,
				hasLower: true, hasUpper: true, lowerClosed: true, upperClosed: true,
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
		lower: typ.a.Type(lower), upper: typ.a.Type(upper),
		hasLower: flags&hasMin != 0, hasUpper: flags&hasMax != 0,
		lowerClosed: flags&minInclusive != 0, upperClosed: flags&maxInclusive != 0,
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
	for _, id := range target.a.sum(target.id) {
		memberBase, interval, ok := target.a.Type(id).lengthInterval()
		if ok && base.SubtypeOf(memberBase) {
			intervals = append(intervals, interval)
		}
	}
	return intervalsCover(want, intervals, cmp.Compare[int64], func(lower, upper int64) bool {
		return lower < math.MaxInt64 && lower+1 == upper
	})
}

// lengthInterval retains the structural base so its element and field types
// can be checked independently of the length ranges used for coverage.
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
		bounds, ok = lenBounds{flags: hasMin}, true
	}
	if !ok {
		return Type{}, coverageInterval[int64]{}, false
	}
	return typ, coverageInterval[int64]{
		lower: bounds.min, upper: bounds.max,
		hasLower: true, hasUpper: bounds.flags&hasMax != 0,
		lowerClosed: true, upperClosed: true,
	}, true
}

// intervalsCover sweeps ordered intervals from the source lower bound. An
// adjacency function joins consecutive points in discrete domains.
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
