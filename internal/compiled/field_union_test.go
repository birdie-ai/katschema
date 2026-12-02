package compiled

import (
	"fmt"
	"strings"
	"testing"
)

func TestFieldUnionIndependentIntegers(t *testing.T) {
	t.Parallel()
	var fields, directFields, clauses, values []string
	for i := 0; i < 9; i++ {
		fields = append(fields, fmt.Sprintf(`"n%d":(int)`, i))
		directFields = append(directFields, fmt.Sprintf(`"n%d":(int,x<0)|(int,x>0)`, i))
		clauses = append(clauses, fmt.Sprintf("(x.n%d < 0 || x.n%d > 0)", i, i))
		values = append(values, fmt.Sprintf(`"n%d":%d`, i, 2*(i%2)-1))
	}
	a, b := NewArena(), NewArena()
	projected := compileText(t, a, "({"+strings.Join(fields, ",")+"}, "+strings.Join(clauses, ",")+")")
	object := a.Type(projected)
	if object.Kind() != Object || object.Fields().Len() != 9 {
		t.Fatal("independent alternatives must compile to a single object with nine fields")
	}
	for i := 0; i < object.Fields().Len(); i++ {
		if object.Fields().At(i).Type().Kind() != Sum {
			t.Errorf("field %s must retain its two sign alternatives", object.Fields().At(i).Name())
		}
	}
	direct := b.Type(compileText(t, b, "{"+strings.Join(directFields, ",")+"}"))
	if !a.Type(projected).Equivalent(direct) {
		t.Fatal("nine independent nonzero fields differ from nine direct field sums")
	}
	checkObjectFieldValue(t, a, projected, "{"+strings.Join(values, ",")+"}", true)
	for i := range values {
		withZero := append([]string(nil), values...)
		withZero[i] = fmt.Sprintf(`"n%d":0`, i)
		checkObjectFieldValue(t, a, projected, "{"+strings.Join(withZero, ",")+"}", false)
	}
}

func TestFieldUnionNamedInteger(t *testing.T) {
	t.Parallel()
	definition, definitionRoot := parseText(t, `(int, -2 <= x <= 2, unit="points")`)
	nonzero, nonzeroRoot := parseText(t, "(score, x<0 || x>0)")
	resolve := func(name string) (ResolvedType, error) {
		if name == "nonzero" {
			return ResolvedType{Tree: nonzero, Root: nonzeroRoot, Name: name}, nil
		}
		if name != "score" {
			return ResolvedType{}, ErrUnknownType
		}
		return ResolvedType{Tree: definition, Root: definitionRoot, Name: name}, nil
	}
	compileNamed := func(a *Arena, src string) TypeID {
		t.Helper()
		tree, root := parseText(t, src)
		id, err := CompileWithResolver(a, tree, root, resolve, nil)
		if err != nil {
			t.Fatalf("compile %s: %v", src, err)
		}
		return id
	}
	a, b := NewArena(), NewArena()
	projected := compileNamed(a, `({"n":(score)}, x.n < 0 || x.n > 0)`)
	for _, src := range []string{
		`{"n":(score,x<0)|(score,x>0)}`,
		`{"n":(score,x<0||x>0)}`,
	} {
		direct := b.Type(compileNamed(b, src))
		if !a.Type(projected).Equivalent(direct) {
			t.Errorf("named field predicate differs from %s across arenas", src)
		}
	}
	for _, tc := range []struct {
		source string
		want   bool
	}{
		{source: `{"n":(int,x in [-1,1])}`, want: true},
		{source: `{"n":(int,x in [-1,0,1])}`, want: false},
		{source: `{"n":(int,x in [-3,1])}`, want: false},
	} {
		source := b.Type(compileText(t, b, tc.source))
		if got := source.SubtypeOf(a.Type(projected)); got != tc.want {
			t.Errorf("SubtypeOf(%s, projected) = %t, want %t", tc.source, got, tc.want)
		}
		_, err := a.TypeCheck(projected, compileText(t, a, tc.source))
		if (err == nil) != tc.want {
			t.Errorf("TypeCheck(%s) = %v, want success %t", tc.source, err, tc.want)
		}
	}
	original := compileNamed(a, `{"n":(score)}`)
	checkObjectFieldValue(t, a, original, `{"n":0}`, true)
	positive := a.Type(compileNamed(a, "(nonzero, x>0)"))
	if positive.Name() != "nonzero" || !positive.Equivalent(b.Type(compileText(t, b, "(int, 1<=x<=2)"))) {
		t.Fatal("narrowing a named nonzero union must retain its name and upper bound")
	}
	for n := -3; n <= 3; n++ {
		checkObjectFieldValue(t, a, projected, fmt.Sprintf(`{"n":%d}`, n), n >= -2 && n <= 2 && n != 0)
	}
}

func TestFieldUnionResolvedObjectPreservesMetadata(t *testing.T) {
	t.Parallel()
	definitions := map[string]string{
		"score":         `(int, -2 <= x <= 2, unit="points")`,
		"record":        `({"n":(score,owner="field"),"note":(string,optional)},owner="object")`,
		"nonzeroRecord": `(record, x.n<0 || x.n>0)`,
	}
	resolve := func(name string) (ResolvedType, error) {
		src, ok := definitions[name]
		if !ok {
			return ResolvedType{}, ErrUnknownType
		}
		tree, root := parseText(t, src)
		return ResolvedType{Tree: tree, Root: root, Name: name}, nil
	}
	a := NewArena()
	cache := make(map[string]TypeID)
	compileNamed := func(src string) TypeID {
		t.Helper()
		tree, root := parseText(t, src)
		id, err := CompileWithResolver(a, tree, root, resolve, cache)
		if err != nil {
			t.Fatalf("compile %s: %v", src, err)
		}
		return id
	}
	record := compileNamed("(record)")
	nonzero := compileNamed("(nonzeroRecord)")
	recordFingerprint := a.Fingerprint(record)
	nonzeroFingerprint := a.Fingerprint(nonzero)
	narrow := compileNamed("(nonzeroRecord, x.n>=-1, x.n<=1)")
	schema := a.Type(narrow)
	if schema.Name() != "nonzeroRecord" {
		t.Errorf("object name = %q, want nonzeroRecord", schema.Name())
	}
	if owner, _ := schema.Metadata().Get("owner"); owner != "object" {
		t.Errorf("object owner = %v, want object", owner)
	}
	object := schema
	for object.Kind() == Refined {
		object = object.Base()
	}
	field := object.MustGetField("n")
	if owner, _ := field.Metadata().Get("owner"); owner != "field" {
		t.Errorf("field owner = %v, want field", owner)
	}
	if field.Type().Name() != "score" {
		t.Errorf("field type name = %q, want score", field.Type().Name())
	}
	if unit, _ := field.Type().Metadata().Get("unit"); unit != "points" {
		t.Errorf("field type unit = %v, want points", unit)
	}
	if !object.MustGetField("note").Optional() {
		t.Error("later refinement made the note field required")
	}
	b := NewArena()
	direct := b.Type(compileText(t, b, `{"n":(int,x in [-1,1]),"note":(string,optional)}`))
	if !schema.Equivalent(direct) {
		t.Error("later resolved object differs from the direct field enum")
	}
	checkObjectFieldValue(t, a, narrow, `{"n":-1}`, true)
	checkObjectFieldValue(t, a, narrow, `{"n":1,"note":"kept"}`, true)
	checkObjectFieldValue(t, a, narrow, `{"n":0}`, false)
	checkObjectFieldValue(t, a, narrow, `{"n":2}`, false)
	if record != compileNamed("(record)") || nonzero != compileNamed("(nonzeroRecord)") {
		t.Error("later refinement changed the cached resolved type")
	}
	if a.Fingerprint(record) != recordFingerprint || a.Fingerprint(nonzero) != nonzeroFingerprint {
		t.Error("later refinement mutated an earlier type definition")
	}
	checkObjectFieldValue(t, a, record, `{"n":0}`, true)
	checkObjectFieldValue(t, a, nonzero, `{"n":2}`, true)
}

func TestFieldUnionSubtypeCoverage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source, target string
		want                 bool
	}{
		{name: "integer enum across nonzero branches", source: "(int,x in [-1,1])", target: "(int,x<0)|(int,x>0)", want: true},
		{name: "integer enum includes hole", source: "(int,x in [-1,0,1])", target: "(int,x<0)|(int,x>0)", want: false},
		{name: "integer interval includes hole", source: "(int,-1<=x<=1)", target: "(int,x<0)|(int,x>0)", want: false},
		{name: "adjacent integer intervals cover unbounded source", source: "(int)", target: "(int,x<=0)|(int,x>=1)", want: true},
		{name: "integer lower endpoint absent", source: "(int,-2<=x<=2)", target: "(int,-2<x<=0)|(int,1<=x<=2)", want: false},
		{name: "integer upper endpoint absent", source: "(int,-2<=x<=2)", target: "(int,-2<=x<=0)|(int,1<=x<2)", want: false},
		{name: "integer unbounded lower endpoint", source: "(int,x<=0)", target: "(int,x<-2)|(int,-2<=x<=0)", want: true},
		{name: "integer unbounded upper endpoint", source: "(int,x>=0)", target: "(int,0<=x<=2)|(int,x>2)", want: true},
		{name: "integer irrelevant earlier interval", source: "(int,10<=x<=20)", target: "(int,x<=0)|(int,10<=x<=15)|(int,16<=x<=20)", want: true},
		{name: "integer large adjacent endpoints", source: "(int)", target: "(int,x<=18446744073709551616)|(int,x>=18446744073709551617)", want: true},
		{name: "integer large endpoint hole", source: "(int)", target: "(int,x<18446744073709551616)|(int,x>18446744073709551616)", want: false},
		{name: "real open endpoints leave zero", source: "(real)", target: "(real,x<0)|(real,x>0)", want: false},
		{name: "real left includes touching endpoint", source: "(real)", target: "(real,x<=0)|(real,x>0)", want: true},
		{name: "real right includes touching endpoint", source: "(real)", target: "(real,x<0)|(real,x>=0)", want: true},
		{name: "real closed touching endpoints", source: "(real)", target: "(real,x<=0)|(real,x>=0)", want: true},
		{name: "real open source endpoint", source: "(real,0<x<=2)", target: "(real,0<x<1)|(real,1<=x<=2)", want: true},
		{name: "real next interval starts open", source: "(real,0<=x<=2)", target: "(real,0<=x<=1)|(real,1<x<=2)", want: true},
		{name: "real closed source endpoint missing", source: "(real,0<=x<=2)", target: "(real,0<x<1)|(real,1<=x<=2)", want: false},
		{name: "real interior singleton hole", source: "(real,0<x<2)", target: "(real,0<x<1)|(real,1<x<2)", want: false},
		{name: "real finite gap", source: "(real,0<=x<=2)", target: "(real,0<=x<=0.9)|(real,1<=x<=2)", want: false},
		{name: "real decimal touching endpoint", source: "(real)", target: "(real,x<0.00000000000000000001)|(real,x>=0.00000000000000000001)", want: true},
		{name: "list empty and nonempty cover source", source: "[(int)]", target: "([(int)],len(x)<=0)|([(int)],len(x)>0)", want: true},
		{name: "list length hole", source: "[(int)]", target: "([(int)],len(x)<=1)|([(int)],len(x)>2)", want: false},
		{name: "list mismatched nonempty elements", source: "[(int)]", target: "([(int)],len(x)<=0)|([(string)],len(x)>0)", want: false},
		{name: "list mismatched elements overlap", source: "([(int)],len(x)>=1)", target: "([(string)],len(x)<=2)|([(int)],len(x)>=3)", want: false},
		{name: "string empty and nonempty cover source", source: "(string)", target: "(string,len(x)<=0)|(string,len(x)>0)", want: true},
		{name: "string length hole", source: "(string)", target: "(string,len(x)<=1)|(string,len(x)>2)", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := NewArena(), NewArena()
			compileText(t, b, `{"padding":[17]}`)
			source := a.Type(compileText(t, a, tc.source))
			target := b.Type(compileText(t, b, tc.target))
			if got := source.SubtypeOf(target); got != tc.want {
				t.Errorf("cross-arena SubtypeOf = %t, want %t", got, tc.want)
			}
			localTarget := compileText(t, a, tc.target)
			if _, err := a.TypeCheck(localTarget, source.ID()); (err == nil) != tc.want {
				t.Errorf("TypeCheck = %v, want success %t", err, tc.want)
			}
		})
	}
}

func TestFieldUnionConjoinedClauses(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		`({"n":(int)}, x.n < 0 || x.n > 0, x.n >= -1, x.n <= 1)`,
		`({"n":(int)}, x.n >= -1, x.n <= 1, x.n < 0 || x.n > 0)`,
		`({"n":(int)}, (x.n < 0 || x.n > 0) && x.n >= -1 && x.n <= 1)`,
		`{"n":(int, x < 0 || x > 0, x >= -1, x <= 1)}`,
		`{"n":(int, x >= -1, x <= 1, x < 0 || x > 0)}`,
	} {
		t.Run(src, func(t *testing.T) {
			a, b := NewArena(), NewArena()
			schema := compileText(t, a, src)
			want := b.Type(compileText(t, b, `{"n":(int,x in [-1,1])}`))
			if !a.Type(schema).Equivalent(want) {
				t.Error("conjoined field union must accept exactly -1 and 1")
			}
			for n := -2; n <= 2; n++ {
				checkObjectFieldValue(t, a, schema, fmt.Sprintf(`{"n":%d}`, n), n == -1 || n == 1)
			}
		})
	}
}

func TestFieldUnionScalarBoundaries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, schema, value string
		want                bool
	}{
		{name: "bare boolean predicate", schema: "(bool,x||x==false)", value: "true", want: true},
		{name: "boolean equality alternative", schema: "(bool,x||x==false)", value: "false", want: true},
		{name: "negative integer", schema: "(int,x<0||x>0)", value: "-1", want: true},
		{name: "zero integer", schema: "(int,x<0||x>0)", value: "0", want: false},
		{name: "positive integer", schema: "(int,x<0||x>0)", value: "1", want: true},
		{name: "wrong kind", schema: "(int,x<0||x>0)", value: `"1"`, want: false},
		{name: "open real endpoint", schema: "(real,x<1||x>1)", value: "1.0", want: false},
		{name: "closed real endpoint", schema: "(real,x<=1||x>1)", value: "1.0", want: true},
		{name: "just below real endpoint", schema: "(real,x<1||x>1)", value: "0.99999999999999999999", want: true},
		{name: "just above real endpoint", schema: "(real,x<1||x>1)", value: "1.00000000000000000001", want: true},
		{name: "list empty", schema: "([(int)],len(x)<=0||len(x)>1)", value: "[]", want: true},
		{name: "list missing length", schema: "([(int)],len(x)<=0||len(x)>1)", value: "[1]", want: false},
		{name: "list above missing length", schema: "([(int)],len(x)<=0||len(x)>1)", value: "[1,2]", want: true},
		{name: "list wrong element", schema: "([(int)],len(x)<=0||len(x)>1)", value: `["a","b"]`, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewArena()
			schema := compileText(t, a, tc.schema)
			checkObjectFieldValue(t, a, schema, tc.value, tc.want)
		})
	}
}

func TestFieldUnionExhaustiveLength(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, object, predicate, direct string
		values                          []string
	}{
		{
			name: "list", object: `{"items":[(int)]}`,
			predicate: "len(x.items)<=0 || len(x.items)>0",
			direct:    `{"items":([(int)],len(x)<=0||len(x)>0)}`,
			values:    []string{`{"items":[]}`, `{"items":[1]}`, `{"items":[1,2]}`},
		},
		{
			name: "string", object: `{"text":(string)}`,
			predicate: "len(x.text)<=0 || len(x.text)>0",
			direct:    `{"text":(string,len(x)<=0||len(x)>0)}`,
			values:    []string{`{"text":""}`, `{"text":"a"}`, `{"text":"é"}`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := NewArena(), NewArena()
			schema := compileText(t, a, "("+tc.object+","+tc.predicate+")")
			for _, src := range []string{tc.object, tc.direct} {
				equivalent := b.Type(compileText(t, b, src))
				if !a.Type(schema).Equivalent(equivalent) {
					t.Errorf("empty/nonempty union differs from %s", src)
				}
			}
			for _, value := range tc.values {
				checkObjectFieldValue(t, a, schema, value, true)
			}
		})
	}
}

func TestFieldUnionPreservesCorrelations(t *testing.T) {
	t.Parallel()
	a, b := NewArena(), NewArena()
	schema := compileText(t, a, `({"a":(int),"b":(int)}, (x.a<0 && x.b<0) || (x.a>0 && x.b>0))`)
	withLocalUnion := compileText(t, a, `({"a":(int),"b":(int)}, x.a<0 || x.a>0, (x.a<0 && x.b<0) || (x.a>0 && x.b>0))`)
	direct := b.Type(compileText(t, b, `({"a":(int,x<0),"b":(int,x<0)})|({"a":(int,x>0),"b":(int,x>0)})`))
	if !a.Type(schema).Equivalent(direct) || !a.Type(withLocalUnion).Equivalent(direct) {
		t.Fatal("correlated field constraints differ from an explicit object sum")
	}
	independentSrc := `{"a":(int,x in [-1,1]),"b":(int,x in [-1,1])}`
	independent := b.Type(compileText(t, b, independentSrc))
	if independent.SubtypeOf(a.Type(schema)) {
		t.Fatal("independent field choices must not satisfy the sign correlation")
	}
	if _, err := a.TypeCheck(schema, compileText(t, a, independentSrc)); err == nil {
		t.Fatal("TypeCheck accepted uncorrelated field choices")
	}
	for _, left := range []int{-1, 0, 1} {
		for _, right := range []int{-1, 0, 1} {
			src := fmt.Sprintf(`{"a":%d,"b":%d}`, left, right)
			checkObjectFieldValue(t, a, schema, src, left*right > 0)
			checkObjectFieldValue(t, a, withLocalUnion, src, left*right > 0)
		}
	}
}
