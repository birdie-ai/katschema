package compiled

import "testing"

func TestUnionCoverageAnnotatedLengthBranches(t *testing.T) {
	t.Parallel()
	a := NewArena()
	source := a.Type(compileText(t, a, "(string)"))
	const tails = "(string, len(x) < 1 || len(x) > 2, tag)"
	for _, tc := range []struct {
		middle string
		want   bool
	}{
		{
			middle: "(string, 1 <= len(x) <= 2)",
			want:   true,
		},
		{
			middle: "(string, 2 <= len(x) <= 2)",
			want:   false,
		},
	} {
		target := a.Type(compileText(t, a, tails+" | "+tc.middle))
		if got := source.SubtypeOf(target); got != tc.want {
			t.Errorf("coverage with %s = %t, want %t", tc.middle, got, tc.want)
		}
	}
}

func TestUnionCoverageRespectsNumericLiteralKinds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source, target string
		want                 bool
	}{
		{
			name:   "integer point leaves the decimal boundary uncovered",
			source: "(real)",
			target: "(real,x<1)|(real,x>1)|(int,x==1)",
			want:   false,
		},
		{
			name:   "real point covers the real boundary",
			source: "(real)",
			target: "(real,x<1)|(real,x>1)|(real,x==1)",
			want:   true,
		},
		{
			name:   "decimal boundary is rejected",
			source: "1.0",
			target: "(real,x<1)|(real,x>1)|(int,x==1)",
			want:   false,
		},
		{
			name:   "integer boundary is accepted",
			source: "1",
			target: "(real,x<1)|(real,x>1)|(int,x==1)",
			want:   true,
		},
		{
			name:   "real enum includes a missing decimal",
			source: "(real,x in [1,2])",
			target: "(int,x==1)|(real,x==2)",
			want:   false,
		},
		{
			name:   "integer enum is covered by mixed literal kinds",
			source: "(int,x in [1,2])",
			target: "(int,x==1)|(real,x==2)",
			want:   true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := NewArena(), NewArena()
			source := a.Type(compileText(t, a, tc.source))
			target := b.Type(compileText(t, b, tc.target))
			if got := source.SubtypeOf(target); got != tc.want {
				t.Errorf("SubtypeOf = %t, want %t", got, tc.want)
			}
			if _, err := b.TypeCheck(target.ID(), compileText(t, b, tc.source)); (err == nil) != tc.want {
				t.Errorf("TypeCheck error = %v, want success %t", err, tc.want)
			}
		})
	}
}

func TestUnionCoverageInheritedFloatFormat(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source, target string
		want                 bool
	}{
		{
			name:   "float32 partition",
			source: "(float32)",
			target: "(float32,x<=0)|(float32,x>0)",
			want:   true,
		},
		{
			name:   "float64 partition",
			source: "(float64)",
			target: "(float64,x<0)|(float64,x>=0)",
			want:   true,
		},
		{
			name:   "float32 fits wider alternatives",
			source: "(float32,x>=-2,x<=2)",
			target: "(float64,x<=0)|(float64,x>0)",
			want:   true,
		},
		{
			name:   "float64 does not guarantee float32 conversion",
			source: "(float64)",
			target: "(float32,x<=0)|(float32,x>0)",
			want:   false,
		},
		{
			name:   "real does not guarantee float64 conversion",
			source: "(real)",
			target: "(float64,x<=0)|(float64,x>0)",
			want:   false,
		},
		{
			name:   "float boundary remains missing",
			source: "(float32)",
			target: "(float32,x<0)|(float32,x>0)",
			want:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := NewArena(), NewArena()
			source := a.Type(compileText(t, a, tc.source))
			target := b.Type(compileText(t, b, tc.target))
			if got := source.SubtypeOf(target); got != tc.want {
				t.Errorf("SubtypeOf = %t, want %t", got, tc.want)
			}
		})
	}
}
