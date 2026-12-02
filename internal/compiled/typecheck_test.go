package compiled

import (
	"testing"

	"github.com/birdie-ai/katschema/math/decimal"
)

func TestTypeCheck(t *testing.T) {
	t.Parallel()

	type testcase struct {
		name      string
		schema    string
		value     string
		check     func(*testing.T, *Arena, TypeID)
		wantError bool
	}

	for _, tc := range []testcase{
		{
			name:   "literal keeps int context",
			schema: "(int)",
			value:  "10",
			check: func(t *testing.T, a *Arena, got TypeID) {
				if got != compileText(t, a, "10") {
					t.Fatalf("typed literal = %d, want the canonical int literal", got)
				}
			},
		},
		{
			name:   "literal int schema returns literal",
			schema: "10",
			value:  "10",
			check: func(t *testing.T, a *Arena, got TypeID) {
				if got != compileText(t, a, "10") {
					t.Fatalf("typed literal = %d, want the canonical int literal", got)
				}
			},
		},
		{
			name:   "sum schema returns type of matched value - literal int",
			schema: "(int) | (string)",
			value:  "10",
			check: func(t *testing.T, a *Arena, got TypeID) {
				if got != compileText(t, a, "10") {
					t.Fatalf("typed literal = %d, want the canonical int literal", got)
				}
			},
		},
		{
			name:   "sum schema returns type of matched value - string",
			schema: "(int) | (string)",
			value:  `"test"`,
			check: func(t *testing.T, a *Arena, got TypeID) {
				if got != compileText(t, a, `"test"`) {
					t.Fatalf("typed literal = %d, want the canonical int literal", got)
				}
			},
		},
		{
			name:   "list entries are converted",
			schema: "[(int)]",
			value:  "[1, 2, 3]",
			check: func(t *testing.T, a *Arena, got TypeID) {
				if got != compileText(t, a, "[1, 2, 3]") {
					t.Fatalf("typed literal = %d, want the canonical int literal", got)
				}
			},
		},
		{
			name:   "integer is interpreted as real",
			schema: "(real)",
			value:  "10",
			check: func(t *testing.T, a *Arena, got TypeID) {
				if a.Type(got).Base().ID() != a.Real() {
					t.Fatalf("typed literal base = %d, want real %d", a.Type(got).Base().ID(), a.Real())
				}
				checkDecimal(t, a, got, "10", RealAtom)
			},
		},
		{
			name:   "decimal is interpreted as float32",
			schema: "(float32, x < 100.0)",
			value:  "31.5",
			check: func(t *testing.T, a *Arena, got TypeID) {
				if a.Type(got).Base().ID() != a.Float32() {
					t.Fatalf("typed literal base = %d, want float32 %d", a.Type(got).Base().ID(), a.Float32())
				}
				checkDecimal(t, a, got, "31.5", RealAtom)
			},
		},
		{
			name:   "string is interpreted as datetime",
			schema: "(datetime)",
			value:  `"2026-01-31T10:00:00Z"`,
			check: func(t *testing.T, a *Arena, got TypeID) {
				typ := a.Type(got)
				if base := typ.Base().ID(); base != a.DateTime() {
					t.Fatalf("typed literal base = %d, want datetime %d", base, a.DateTime())
				}
				if s, ok := typ.StringValue(); !ok || s != "2026-01-31T10:00:00Z" {
					t.Fatalf("StringValue() = %q, %v, want the datetime literal", s, ok)
				}
				if b, err := typ.MarshalJSON(); err != nil || string(b) != `"2026-01-31T10:00:00Z"` {
					t.Fatalf("MarshalJSON() = %s, %v, want the quoted datetime literal", b, err)
				}
			},
		},
		{
			name:      "invalid datetime is rejected",
			schema:    "(datetime)",
			value:     `"2026-02-29T10:00:00Z"`,
			wantError: true,
		},
		{
			name: "object fields are interpreted recursively",
			schema: `{
				"temp": (float32),
				"name": (string),
				"metadata": {"a": (string, x in ["abc", "xyz"])}
			}`,
			value: `{"metadata": {"a": "abc"}, "temp": 31.5, "name": "weather"}`,
			check: func(t *testing.T, a *Arena, got TypeID) {
				fields := a.Type(got).Fields()
				if fields.Len() != 3 {
					t.Fatalf("unexpected length: %d, expected 3", fields.Len())
				}
				temp := fields.MustGet("temp")
				name := fields.MustGet("name")
				meta := fields.MustGet("metadata")
				if tempBase := temp.Type().Base().ID(); tempBase != a.Float32() {
					t.Fatalf("temp base = %d, want float32 %d", tempBase, a.Float32())
				}
				if nameType := name.Type().Base().ID(); nameType != a.String() {
					t.Fatalf("name is not a string: %d", nameType)
				}
				metaFields := meta.Type().Fields()
				if metaFields.Len() != 1 {
					t.Fatalf("unexpected metadata fields length")
				}
				aField := metaFields.MustGet("a")
				if abase := aField.Type().Base().ID(); abase != a.String() {
					t.Fatal("unexpected metadata.a base type")
				}
				_, ok := a.Literal(aField.Type().ID())
				if !ok {
					t.Fatal("a value is not a literal")
				}
			},
		},
		{

			name: "schema with object and optional fields makes returned value omit not present fields",
			schema: `{
				"temp": (float32),
				"name": (string),
				"metadata": ({"a": (string, x in ["abc", "xyz"])}, optional)
			}`,
			value: `{"temp": 31.5, "name": "weather"}`,
			check: func(t *testing.T, a *Arena, got TypeID) {
				fields := a.Type(got).Fields()
				if fields.Len() != 2 {
					t.Fatalf("unexpected length: %d, expected 3", fields.Len())
				}
				temp := fields.MustGet("temp")
				name := fields.MustGet("name")
				if tempBase := temp.Type().Base().ID(); tempBase != a.Float32() {
					t.Fatalf("temp base = %d, want float32 %d", tempBase, a.Float32())
				}
				if nameType := name.Type().Base().ID(); nameType != a.String() {
					t.Fatalf("name is not a string: %d", nameType)
				}
			},
		},
		{
			name:      "value outside schema is rejected",
			schema:    "(int)",
			value:     "10.5",
			wantError: true,
		},
		{
			name:   "refined value keeps its context",
			schema: "(int, x >= 0)",
			value:  "(int, x > 10)",
			check: func(t *testing.T, a *Arena, got TypeID) {
				want := compileText(t, a, "(int, x > 10)")
				if got != want {
					t.Fatalf("typed refined value = %d, want original value context %d", got, want)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewArena()
			schema := compileText(t, a, tc.schema)
			value := compileText(t, a, tc.value)
			got, err := a.TypeCheck(schema, value)
			if tc.wantError {
				if err == nil {
					t.Fatalf("TypeCheck(%d, %d) unexpectedly succeeded with %d", schema, value, got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !a.Subtype(got, schema) {
				t.Fatalf("typed value %d is not a subtype of schema %d", got, schema)
			}
			tc.check(t, a, got)
		})
	}
}

func TestTypeCheckWrappedTuple(t *testing.T) {
	t.Parallel()
	a := NewArena()
	value := a.withRefinedName(compileText(t, a, `(#{2}, source="device")`), "Reading")
	want := a.withRefinedName(compileText(t, a, `(#{2.0}, source="device")`), "Reading")
	for _, src := range []string{
		"#{(real)}",
		"(#{(real)}, measurement)",
		"[(real)]",
		"([(real)], len(x) > 0)",
	} {
		t.Run(src, func(t *testing.T) {
			got, err := a.TypeCheck(compileText(t, a, src), value)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("TypeCheck = %d, want %d (real element with original name and metadata)", got, want)
			}
		})
	}
}

func TestTypeCheckWrappedObject(t *testing.T) {
	t.Parallel()
	a := NewArena()
	schema := a.withRefinedName(compileText(t, a, `({"n":(real)}, len(x)>0)`), "Reading")
	value := a.withRefinedName(compileText(t, a, `({"n":2}, len(x)>0, source="device")`), "Sample")
	want := a.withRefinedName(compileText(t, a, `({"n":2.0}, len(x)>0, source="device")`), "Sample")
	got, err := a.TypeCheck(schema, value)
	if err != nil || got != want {
		t.Fatalf("TypeCheck = %d, %v; want %d with real field and original wrapper", got, err, want)
	}
}

func TestTypeCheckOverlappingObjectAlternatives(t *testing.T) {
	t.Parallel()
	a := NewArena()
	value := compileText(t, a, `{"tags":[1],"labels":[2]}`)
	for _, tc := range []struct {
		name, schema, want string
	}{
		{
			name:   "both alternatives interpret the elements as real",
			schema: `({"tags":[(real)],"labels":[(real)]}, len(x.tags)>0 || len(x.labels)>0)`,
			want:   `{"tags":[1.0],"labels":[2.0]}`,
		},
		{
			name:   "alternatives disagree on labels so keep the source",
			schema: `({"tags":([(real)],len(x)>0),"labels":[(real)]}) | ({"tags":[(real)],"labels":([(int)],len(x)>0)})`,
			want:   `{"tags":[1],"labels":[2]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := a.withRefinedName(compileText(t, a, tc.schema), "Feedback")
			want := compileText(t, a, tc.want)
			got, err := a.TypeCheck(schema, value)
			if err != nil || got != want {
				t.Fatalf("TypeCheck = %d, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestTypeCheckWrappedScalarUnion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, definition, schema, value, want string
		path                                  []string
	}{
		{
			name:       "explicit real union",
			definition: `((real, x < 0) | (real, x > 0), unit="meters")`,
			schema:     `(Measurement)`,
			value:      `2`,
			want:       `2.0`,
		},
		{
			name:       "real disjunction",
			definition: `(real, x < 0 || x > 0, unit="meters")`,
			schema:     `(Measurement)`,
			value:      `-2`,
			want:       `-2.0`,
		},
		{
			name:       "object field",
			definition: `(real, x < 0 || x > 0, unit="meters")`,
			schema:     `{"reading": (Measurement)}`,
			value:      `{"reading": 2}`,
			want:       `{"reading": 2.0}`,
			path:       []string{"reading"},
		},
		{
			name:       "ambiguous numeric context",
			definition: `((int, x < 10) | (real, x > 0), unit="meters")`,
			schema:     `(Measurement)`,
			value:      `2`,
			want:       `2`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewArena()
			definition, definitionRoot := parseText(t, tc.definition)
			tree, root := parseText(t, tc.schema)
			schema, err := CompileWithResolver(a, tree, root, func(name string) (ResolvedType, error) {
				if name != "Measurement" {
					return ResolvedType{}, ErrUnknownType
				}
				return ResolvedType{
					Tree: definition,
					Root: definitionRoot,
					Name: name,
				}, nil
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			named, ok := a.Type(schema).Traverse(tc.path)
			if !ok || named.Name() != "Measurement" {
				t.Fatal("schema must retain the resolved union name")
			}
			if unit, ok := named.Metadata().Get("unit"); !ok || unit != "meters" {
				t.Fatal("schema must retain whole-union metadata")
			}
			value := compileText(t, a, tc.value)
			want := compileText(t, a, tc.want)
			got, err := a.TypeCheck(schema, value)
			if err != nil || got != want {
				t.Fatalf("TypeCheck = %d, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func checkDecimal(t *testing.T, a *Arena, got TypeID, want string, wantKind Kind) {
	atom, ok := a.Literal(got)
	if !ok || a.Node(atom).Kind() != wantKind {
		t.Fatalf("typed literal atom = %d, %t, want a real literal", atom, ok)
	}
	gotVal, ok := a.DecimalValue(atom)
	if !ok {
		t.Fatalf("not a decimal: %d", got)
	}
	if want := decimal.New(want); !gotVal.Equal(want) {
		t.Fatalf("got [%s] != want [%s]", gotVal, want)
	}
}
