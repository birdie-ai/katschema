package compiled

import (
	"fmt"
	"strings"
	"testing"

	"github.com/birdie-ai/katschema/ks"
)

func BenchmarkIndependentFieldUnions(b *testing.B) {
	for _, count := range []int{1, 4, 9} {
		fields := make([]string, count)
		clauses := make([]string, count)
		for i := range count {
			fields[i] = fmt.Sprintf(`"field%d": (int)`, i)
			clauses[i] = fmt.Sprintf("(x.field%d < 0 || x.field%d > 0)", i, i)
		}
		source := "({" + strings.Join(fields, ",") + "}, " + strings.Join(clauses, " && ") + ")"
		tree, root := parseText(b, source)
		b.Run(fmt.Sprintf("Fields%d", count), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Compile(NewArena(), tree, root); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkCompileInternObject(b *testing.B) {
	tree, root, err := ks.Build(ks.Object(
		ks.Field("id", ks.Int()),
		ks.Field("name", ks.String()),
		ks.Field("email", ks.Optional(ks.String())),
	))
	if err != nil {
		b.Fatal(err)
	}
	a := NewArena()
	if _, err := Compile(a, tree, root); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Compile(a, tree, root); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkValidateObject(b *testing.B) {
	a := NewArena()
	schemaTree, schemaRoot, err := ks.Build(ks.Object(
		ks.Field("id", ks.Int()),
		ks.Field("name", ks.String()),
		ks.Field("email", ks.Optional(ks.String())),
		ks.Field("age", ks.With(ks.Int(), ks.Check(
			ks.Binary(
				ks.X(),
				ks.Ge,
				ks.IntExpr(18),
			),
		))),
	))
	if err != nil {
		b.Fatal(err)
	}
	typ, err := Compile(a, schemaTree, schemaRoot)
	if err != nil {
		b.Fatal(err)
	}
	valueTree, valueRoot, err := ks.Build(ks.Object(
		ks.Field("id", ks.LitInt(67)),
		ks.Field("name", ks.LitString("Richard Feymann")),
		ks.Field("age", ks.LitInt(69)),
	))
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !a.Valid(typ, valueTree, valueRoot) {
			b.Fatal("unexpected validation failure")
		}
	}
}

func BenchmarkValidateTuple(b *testing.B) {
	a := NewArena()
	typ := compileText(b, a, "#{(string, len(x) > 0), (int, x >= 0)}")
	type testcase struct {
		name string
		src  string
	}
	for _, tc := range []testcase{
		{name: "array", src: `["row",42]`},
		{name: "tuple", src: `#{"row",42}`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			tree, root := parseText(b, tc.src)
			b.ReportAllocs()
			for b.Loop() {
				if !a.Valid(typ, tree, root) {
					b.Fatal("invalid tuple fixture")
				}
			}
		})
	}
}

func BenchmarkObjectFieldConstraints(b *testing.B) {
	type sample struct {
		name, source string
		valid        bool
	}
	tags := []sample{
		{name: "populated", source: `{"tags":["urgent"]}`, valid: true},
		{name: "empty", source: `{"tags":[]}`, valid: false},
	}
	for _, schema := range []struct {
		name, source string
		values       []sample
	}{
		{name: "DirectTags", source: `{"tags": ([(string)], len(x) > 0)}`, values: tags},
		{name: "ObjectTags", source: `({"tags": [(string)]}, len(x.tags) > 0)`, values: tags},
		{
			name: "Feedback",
			source: `(
			{"tags": [(string)], "labels": [(string)], "text": (string), "kind": (string)},
			len(x.tags) > 0 || len(x.labels) > 0,
			len(x.kind) > 0 && x.kind in ["support_ticket", "nps"],
			len(x.text) > 0,
		)`,
			values: []sample{
				{name: "tags", source: `{"tags":["urgent"],"labels":[],"text":"help","kind":"support_ticket"}`, valid: true},
				{name: "labels", source: `{"tags":[],"labels":["urgent"],"text":"help","kind":"support_ticket"}`, valid: true},
				{name: "both", source: `{"tags":["urgent"],"labels":["billing"],"text":"help","kind":"support_ticket"}`, valid: true},
				{name: "empty", source: `{"tags":[],"labels":[],"text":"help","kind":"support_ticket"}`, valid: false},
			},
		},
	} {
		b.Run(schema.name, func(b *testing.B) {
			tree, root := parseText(b, schema.source)
			b.Run("Compile", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := Compile(NewArena(), tree, root); err != nil {
						b.Fatal(err)
					}
				}
			})

			a := NewArena()
			id, err := Compile(a, tree, root)
			if err != nil {
				b.Fatal(err)
			}
			typ := a.Type(id)
			for _, value := range schema.values {
				b.Run(value.name, func(b *testing.B) {
					tree, root := parseText(b, value.source)
					local, err := Compile(a, tree, root)
					if err != nil {
						b.Fatal(err)
					}
					other := NewArena()
					otherID, err := Compile(other, tree, root)
					if err != nil {
						b.Fatal(err)
					}
					remote := other.Type(otherID)

					b.Run("Valid", func(b *testing.B) {
						b.ReportAllocs()
						for b.Loop() {
							if got := typ.Valid(tree, root); got != value.valid {
								b.Fatalf("Valid = %t, want %t", got, value.valid)
							}
						}
					})
					b.Run("ValidType", func(b *testing.B) {
						b.ReportAllocs()
						for b.Loop() {
							if got := typ.ValidType(remote); got != value.valid {
								b.Fatalf("ValidType = %t, want %t", got, value.valid)
							}
						}
					})
					b.Run("TypeCheck", func(b *testing.B) {
						b.ReportAllocs()
						for b.Loop() {
							if _, err := a.TypeCheck(id, local); (err == nil) != value.valid {
								b.Fatalf("TypeCheck = %v, want valid=%t", err, value.valid)
							}
						}
					})
					b.Run("SubtypeOf", func(b *testing.B) {
						b.ReportAllocs()
						for b.Loop() {
							if got := remote.SubtypeOf(typ); got != value.valid {
								b.Fatalf("SubtypeOf = %t, want %t", got, value.valid)
							}
						}
					})
				})
			}
		})
	}
}
