package katschema_test

import (
	"math"
	"math/big"
	"regexp"
	"slices"
	"testing"

	"github.com/birdie-ai/katschema"
)

const (
	taggedOutside   = "(int, x < -1 || x > 1, tag)"
	taggedPartition = taggedOutside + " | (int, -1 <= x <= 1)"
	// Each annotated union adds one of the three integers missing from the tails.
	taggedThroughMinusOne = "(" + taggedOutside + " | (int, x == -1), inner)"
	taggedExceptZero      = "(" + taggedThroughMinusOne + " | (int, x == 1), outer)"
	taggedDeepPartition   = taggedExceptZero + " | (int, x == 0)"
	taggedEnumPartition   = `((int, x in [-2,1], label="sparse") | (int, x == 2), group={"name":"edge"}) | (int, -1 <= x <= 0)`
)

func TestAnnotatedIntegerSubtype(t *testing.T) {
	t.Parallel()

	for _, scope := range []string{"same compiler", "separate compilers"} {
		t.Run(scope, func(t *testing.T) {
			left := katschema.NewCompiler()
			right := left
			if scope == "separate compilers" {
				right = katschema.NewCompiler()
				// Give the right compiler a different starting point for type IDs.
				compileText(t, right, `{"padding":(string)}`)
			}
			for _, tc := range []struct {
				source, target           string
				wantForward, wantReverse bool
			}{
				{
					source:      "(int)",
					target:      taggedPartition,
					wantForward: true,
					wantReverse: true,
				},
				{
					source:      "(int)",
					target:      taggedExceptZero,
					wantForward: false,
					wantReverse: true,
				},
				{
					source:      "0",
					target:      taggedExceptZero,
					wantForward: false,
					wantReverse: false,
				},
				{
					source:      "(int, tag)",
					target:      taggedDeepPartition,
					wantForward: true,
					wantReverse: true,
				},
				{
					source:      "(int, -2 <= x <= 2)",
					target:      taggedEnumPartition,
					wantForward: true,
					wantReverse: true,
				},
				{
					source:      "(never, tag)",
					target:      "(never)",
					wantForward: true,
					wantReverse: true,
				},
				{
					source:      "(int, tag)",
					target:      "(int)",
					wantForward: true,
					wantReverse: true,
				},
				{
					source:      "(any, tag)",
					target:      "(any)",
					wantForward: true,
					wantReverse: true,
				},
				{
					source:      "(never, tag)",
					target:      "(int, tag)",
					wantForward: true,
					wantReverse: false,
				},
				{
					source:      "(int, tag)",
					target:      "(any, tag)",
					wantForward: true,
					wantReverse: false,
				},
			} {
				source := compileText(t, left, tc.source)
				target := compileText(t, right, tc.target)
				if got := source.SubtypeOf(target); got != tc.wantForward {
					t.Errorf("SubtypeOf(%s, %s) = %t, want %t", tc.source, tc.target, got, tc.wantForward)
				}
				if got := target.SubtypeOf(source); got != tc.wantReverse {
					t.Errorf("SubtypeOf(%s, %s) = %t, want %t", tc.target, tc.source, got, tc.wantReverse)
				}
			}
			partition := compileText(t, right, taggedPartition)
			outside := compileText(t, right, taggedOutside)
			if !slices.Contains(partition.Variants(), outside) || !outside.Metadata().Has("tag") {
				t.Error("annotated union member must retain its tag after subtype comparisons")
			}
			plain := compileText(t, right, "(int, x < -1 || x > 1)")
			if outside.DefinitionFingerprint() == plain.DefinitionFingerprint() {
				t.Error("the annotated and plain definitions should have distinct fingerprints")
			}
		})
	}
}

func TestIntegerSubtypeBoundaryPartition(t *testing.T) {
	t.Parallel()

	// Each predicate describes membership at x = origin + n. All constants
	// lie between origin-2 and origin+2, so the two outside representatives
	// describe the entire left and right tails of the integer line.
	representatives := []int{-3, -2, -1, 0, 1, 2, 3}
	cases := []struct {
		schema   string
		contains func(n int) bool
	}{
		{
			schema:   "(never)",
			contains: func(n int) bool { return false },
		},
		{
			schema:   "(int)",
			contains: func(n int) bool { return true },
		},
		{
			schema:   "0",
			contains: func(n int) bool { return n == 0 },
		},
		{
			schema:   "(int, x == -2)",
			contains: func(n int) bool { return n == -2 },
		},
		{
			schema:   "(int, 0 < x < 1)",
			contains: func(n int) bool { return false },
		},
		{
			schema:   "(int, x < 0)",
			contains: func(n int) bool { return n < 0 },
		},
		{
			schema:   "(int, 0 <= x)",
			contains: func(n int) bool { return n >= 0 },
		},
		{
			schema:   "(int, -2 < x < 2)",
			contains: func(n int) bool { return -1 <= n && n <= 1 },
		},
		{
			schema:   "(int, x in [-1,0,1])",
			contains: func(n int) bool { return -1 <= n && n <= 1 },
		},
		{
			schema:   "(int, x in [-2,0,2,2])",
			contains: func(n int) bool { return n == -2 || n == 0 || n == 2 },
		},
		{
			schema:   "(int, x in [-2,0,2], x >= 0)",
			contains: func(n int) bool { return n == 0 || n == 2 },
		},
		{
			schema:   "(int, x < 0) | (int, x >= 0)",
			contains: func(n int) bool { return true },
		},
		{
			schema:   "(int, x < 0) | (int, x > 0)",
			contains: func(n int) bool { return n != 0 },
		},
		{
			schema:   "(int, x <= -2) | (int, x in [-1,1]) | (int, x >= 2)",
			contains: func(n int) bool { return n != 0 },
		},
		{
			schema:   "((int, x <= -2) | (int, x == -1)) | (int, x >= 0)",
			contains: func(n int) bool { return true },
		},
		{
			schema:   "(int, x < -1 || (x >= 0 && x < 2))",
			contains: func(n int) bool { return n < -1 || n == 0 || n == 1 },
		},
		{
			schema:   "(int, (x < 0 || x >= 2) && (x == -1 || x <= -2))",
			contains: func(n int) bool { return n < 0 },
		},
		{
			schema:   "(never, label)",
			contains: func(n int) bool { return false },
		},
		{
			schema:   "(int, label)",
			contains: func(n int) bool { return true },
		},
		{
			schema:   "(int, x in [-2,1], label)",
			contains: func(n int) bool { return n == -2 || n == 1 },
		},
		{
			schema:   "(int, -2 <= x < 1, label)",
			contains: func(n int) bool { return -2 <= n && n < 1 },
		},
		{
			schema:   taggedOutside,
			contains: func(n int) bool { return n < -1 || n > 1 },
		},
		{
			schema:   taggedPartition,
			contains: func(n int) bool { return true },
		},
		{
			schema:   taggedThroughMinusOne,
			contains: func(n int) bool { return n <= -1 || n >= 2 },
		},
		{
			schema:   taggedExceptZero,
			contains: func(n int) bool { return n != 0 },
		},
		{
			schema:   taggedDeepPartition,
			contains: func(n int) bool { return true },
		},
		{
			schema:   taggedEnumPartition,
			contains: func(n int) bool { return -2 <= n && n <= 2 },
		},
	}

	integer := regexp.MustCompile(`-?[0-9]+`)
	large := new(big.Int).Lsh(big.NewInt(1), 100)
	for _, origin := range []*big.Int{big.NewInt(0), big.NewInt(math.MinInt64), big.NewInt(math.MaxInt64), large, new(big.Int).Neg(large)} {
		t.Run(origin.String(), func(t *testing.T) {
			types := make([]katschema.Type, len(cases))
			schemas := make([]string, len(cases))
			for i, tc := range cases {
				schemas[i] = integer.ReplaceAllStringFunc(tc.schema, func(literal string) string {
					n, _ := new(big.Int).SetString(literal, 10)
					if n.Cmp(big.NewInt(-2)) < 0 || n.Cmp(big.NewInt(2)) > 0 {
						t.Fatalf("extend the boundary partition to include %s", literal)
					}
					return n.Add(n, origin).String()
				})
				types[i] = compileText(t, katschema.NewCompiler(), schemas[i])
			}
			for i, source := range cases {
				for j, target := range cases {
					gap := slices.IndexFunc(representatives, func(n int) bool {
						return source.contains(n) && !target.contains(n)
					})
					got := types[i].SubtypeOf(types[j])
					if got && gap >= 0 {
						witness := new(big.Int).Add(origin, big.NewInt(int64(representatives[gap])))
						t.Fatalf("%s <= %s returned true, but only the source contains %v", schemas[i], schemas[j], witness)
					}
					if !got && gap < 0 {
						t.Fatalf("%s <= %s returned false, but the boundary partition proves inclusion", schemas[i], schemas[j])
					}
				}
			}
		})
	}
}
