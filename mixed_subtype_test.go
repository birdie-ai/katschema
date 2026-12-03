package katschema_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/birdie-ai/katschema"
)

func TestMixedSubtypeBoundaryPartition(t *testing.T) {
	t.Parallel()

	// All cuts are at half integers between -2 and 2. Quarter steps hit each
	// decimal cut and gap, and -3 through 3 hit each nonempty integer cell.
	// At an integral coordinate, 1 and 1.0 are distinct inputs.
	type sample struct {
		text    string
		quarter int
		integer bool
	}
	var samples []sample
	for q := -12; q <= 12; q++ {
		samples = append(samples, sample{
			text:    strconv.FormatFloat(float64(q)/4, 'f', 2, 64),
			quarter: q,
			integer: false,
		})
		if q%4 == 0 {
			samples = append(samples, sample{
				text:    strconv.Itoa(q / 4),
				quarter: q,
				integer: true,
			})
		}
	}

	type schemaCase struct {
		text     string
		contains func(int, bool) bool
	}
	cases := []schemaCase{
		{
			text:     "(never, tag)",
			contains: func(q int, integer bool) bool { return false },
		},
		{
			text:     "(int)",
			contains: func(q int, integer bool) bool { return integer },
		},
		{
			text:     "(real)",
			contains: func(q int, integer bool) bool { return true },
		},
		{
			text:     "1",
			contains: func(q int, integer bool) bool { return integer && q == 4 },
		},
		{
			text:     "1.0",
			contains: func(q int, integer bool) bool { return q == 4 },
		},
		{
			text:     "(int, x > 0)",
			contains: func(q int, integer bool) bool { return integer && q > 0 },
		},
		{
			text:     "(real, x > 0.5)",
			contains: func(q int, integer bool) bool { return q > 2 },
		},
		{
			text:     "(int, -1 <= x <= 1)",
			contains: func(q int, integer bool) bool { return integer && -4 <= q && q <= 4 },
		},
		{
			text:     "(real, -1.5 < x <= 1.5, bound)",
			contains: func(q int, integer bool) bool { return -6 < q && q <= 6 },
		},
		{
			text:     "(int, x in [-2, 0, 1])",
			contains: func(q int, integer bool) bool { return integer && (q == -8 || q == 0 || q == 4) },
		},
		{
			text:     "(real, x in [-1.0, -0.5, 0, 1.0], points)",
			contains: func(q int, integer bool) bool { return q == -4 || q == -2 || q == 0 || q == 4 },
		},
		{
			text:     "(real, -1 < x < 0)",
			contains: func(q int, integer bool) bool { return -4 < q && q < 0 },
		},
		{
			text:     "(int, x < 0) | (real, x > -0.5)",
			contains: func(q int, integer bool) bool { return integer || q > -2 },
		},
		{
			text:     "(real, x < 1 || x > 1, tails) | (int, x == 1)",
			contains: func(q int, integer bool) bool { return q != 4 || integer },
		},
		{
			text:     "(int, -1 <= x <= 0) | (real, x == 1)",
			contains: func(q int, integer bool) bool { return integer && -4 <= q && q <= 0 || q == 4 },
		},
		{
			text: "((real, x > 1.5 || x < -1.5, tails) | (int, x in [-1,1]), group) | (real, x == 0)",
			contains: func(q int, integer bool) bool {
				return q < -6 || q > 6 || integer && (q == -4 || q == 4) || q == 0
			},
		},
	}

	first := katschema.NewCompiler()
	second := katschema.NewCompiler()
	// Give the second arena different node IDs for the same schemas.
	compileText(t, second, `{"padding":(string)}`)
	local := make([]katschema.Type, len(cases))
	remote := make([]katschema.Type, len(cases))
	for i, tc := range cases {
		local[i] = compileText(t, first, tc.text)
		remote[i] = compileText(t, second, tc.text)
	}
	for _, v := range samples {
		tree, root := parseAST(t, v.text)
		value := compileText(t, second, v.text)
		for i, tc := range cases {
			want := tc.contains(v.quarter, v.integer)
			ast := local[i].ValidateAST(tree, root) == nil
			compiled := local[i].ValidateType(value) == nil
			if ast != want || compiled != want {
				t.Fatalf("%s on %s: ValidateAST=%t, ValidateType=%t, want %t", tc.text, v.text, ast, compiled, want)
			}
		}
	}
	for i, source := range cases {
		for j, target := range cases {
			var witness string
			for _, v := range samples {
				if source.contains(v.quarter, v.integer) && !target.contains(v.quarter, v.integer) {
					witness = v.text
					break
				}
			}
			want := witness == ""
			same := local[i].SubtypeOf(local[j])
			across := local[i].SubtypeOf(remote[j])
			if same == want && across == want {
				continue
			}
			if want {
				t.Errorf("%s <= %s: same arena=%t, across arenas=%t, every source cell is covered", source.text, target.text, same, across)
			} else {
				t.Errorf("%s <= %s: same arena=%t, across arenas=%t, missing input %s", source.text, target.text, same, across, witness)
			}
		}
	}
}

func TestMixedSubtypeConsecutiveDecimalEndpoints(t *testing.T) {
	t.Parallel()

	const power = "1e40"
	predecessor := strings.Repeat("9", 40)
	successor := "1" + strings.Repeat("0", 39) + "1"
	cases := []struct {
		left  string
		right string
	}{
		{
			left:  predecessor,
			right: power,
		},
		{
			left:  power,
			right: successor,
		},
		{
			left:  "-" + successor,
			right: "-" + power,
		},
		{
			left:  "-" + power,
			right: "-" + predecessor,
		},
	}
	source := katschema.NewCompiler()
	integer := compileText(t, source, "(int)")
	real := compileText(t, source, "(real)")
	target := katschema.NewCompiler()
	for _, tc := range cases {
		// Adjacent integers leave an open real gap. Dropping the left
		// endpoint also leaves exactly one integer uncovered.
		closed := "(real, x <= " + tc.left + ") | (real, x >= " + tc.right + ")"
		cover := compileText(t, target, closed)
		if !integer.SubtypeOf(cover) || real.SubtypeOf(cover) {
			t.Errorf("%s must cover all integers and leave a real gap", closed)
		}
		hole := "(real, x < " + tc.left + ") | (real, x >= " + tc.right + ")"
		if integer.SubtypeOf(compileText(t, target, hole)) {
			t.Errorf("%s must exclude integer %s", hole, tc.left)
		}
	}
}

func TestMixedSubtypeExtremeEndpoints(t *testing.T) {
	t.Parallel()

	const tiny = "1e-9223372036854775808"
	const huge = "1e9223372036854775807"
	cases := []struct {
		name   string
		source string
		target string
		want   bool
	}{
		{
			name:   "positive integers above smallest decimal",
			source: "(int, x > 0)",
			target: "(real, x > " + tiny + ")",
			want:   true,
		},
		{
			name:   "negative integers below smallest negative magnitude",
			source: "(int, x < 0)",
			target: "(real, x < -" + tiny + ")",
			want:   true,
		},
		{
			name:   "negative tiny cut excludes zero",
			source: "(int, x <= 0)",
			target: "(real, x < -" + tiny + ")",
			want:   false,
		},
		{
			name:   "integer projection of two decimal tails",
			source: "(int)",
			target: "(real, x <= 0) | (real, x >= " + tiny + ")",
			want:   true,
		},
		{
			name:   "real projection retains tiny open gap",
			source: "(real)",
			target: "(real, x <= 0) | (real, x >= " + tiny + ") | (int)",
			want:   false,
		},
		{
			name:   "touching ranges at largest exponent",
			source: "(int)",
			target: "(real, x < " + huge + ") | (real, x >= " + huge + ")",
			want:   true,
		},
		{
			name:   "missing integral point at largest exponent",
			source: "(int)",
			target: "(real, x < " + huge + ") | (real, x > " + huge + ")",
			want:   false,
		},
		{
			name:   "integral point bridges two real ranges",
			source: "(int)",
			target: "((real, x < -" + huge + " || x > -" + huge + ", tails) | (real, x == -" + huge + "), tag)",
			want:   true,
		},
		{
			name:   "two integers beyond signed machine range covered by real points",
			source: "(int, 9223372036854775808 <= x <= 9223372036854775809)",
			target: "(real, x in [9223372036854775808.0, 9223372036854775808.5, 9223372036854775809.0])",
			want:   true,
		},
		{
			name:   "nonintegral real point cannot replace missing integer",
			source: "(int, 9223372036854775808 <= x <= 9223372036854775809)",
			target: "(real, x in [9223372036854775808.5, 9223372036854775809.0])",
			want:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := compileText(t, katschema.NewCompiler(), tc.source)
			target := compileText(t, katschema.NewCompiler(), tc.target)
			if got := source.SubtypeOf(target); got != tc.want {
				t.Errorf("%s <= %s = %t, want %t", tc.source, tc.target, got, tc.want)
			}
		})
	}
}
