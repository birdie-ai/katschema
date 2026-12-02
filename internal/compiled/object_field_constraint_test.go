package compiled

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/birdie-ai/katschema/ks"
)

// Check both AST and compiled data, including a value from a different arena.
func checkObjectFieldValue(t *testing.T, a *Arena, schema TypeID, src string, want bool) {
	t.Helper()
	tree, root := parseText(t, src)
	target := a.Type(schema)
	if got := target.Valid(tree, root); got != want {
		t.Errorf("Valid(%s) = %t, want %t", src, got, want)
	}
	value := compileText(t, a, src)
	checked, err := a.TypeCheck(schema, value)
	if (err == nil) != want {
		t.Errorf("TypeCheck(%s) error = %v, want success = %t", src, err, want)
	} else if want && !a.Type(checked).Equivalent(a.Type(value)) {
		t.Errorf("TypeCheck(%s) changed the accepted value", src)
	}
	b := NewArena()
	// Shift local IDs so matching objects cannot rely on ID identity.
	compileText(t, b, `{"padding": [17]}`)
	cross := b.Type(compileText(t, b, src))
	if got := target.ValidType(cross); got != want {
		t.Errorf("ValidType(%s) = %t, want %t", src, got, want)
	}
	if got := cross.SubtypeOf(target); got != want {
		t.Errorf("SubtypeOf(%s, schema) = %t, want %t", src, got, want)
	}
}

func TestRequiredObjectFieldLength(t *testing.T) {
	t.Parallel()
	a, b := NewArena(), NewArena()
	projected := compileText(t, a, `({"tags": [(string)]}, len(x.tags) > 0)`)
	directTree, directRoot, err := ks.Build(ks.Object(
		ks.Field("tags", ks.Where(ks.List(ks.String()), ks.Binary(ks.Funcall("len", ks.X()), ks.Gt, ks.IntExpr(0)))),
	))
	if err != nil {
		t.Fatal(err)
	}
	direct, err := Compile(b, directTree, directRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Type(projected).Equivalent(b.Type(direct)) {
		t.Fatal("object-field predicate and direct field refinement must subtype each other")
	}
	wide := b.Type(compileText(t, b, `{"tags": [(string)]}`))
	if !a.Type(projected).SubtypeOf(wide) || wide.SubtypeOf(a.Type(projected)) {
		t.Fatal("requiring nonempty tags must strictly narrow the object")
	}
	for _, tc := range []struct {
		src  string
		want bool
	}{
		{src: `{"tags": [""]}`, want: true},
		{src: `{"tags": ["a", "b"]}`, want: true},
		{src: `{"tags": []}`, want: false},
		{src: `{}`, want: false},
		{src: `{"tags": null}`, want: false},
		{src: `{"tags": [1]}`, want: false},
	} {
		t.Run(tc.src, func(t *testing.T) {
			checkObjectFieldValue(t, a, projected, tc.src, tc.want)
			checkObjectFieldValue(t, b, direct, tc.src, tc.want)
		})
	}
}

func TestRequiredObjectFieldsAcrossDisjunction(t *testing.T) {
	t.Parallel()
	a := NewArena()
	tree, root := parseText(t, `(
		{
			"tags": [(string)],
			"labels": [(label)],
			"text": (string),
			"kind": (string)
		},
		len(x.tags) > 0 || len(x.labels) > 0,
		len(x.kind) > 0 && x.kind in ["support_ticket", "nps"],
		len(x.text) > 0,
	)`)
	label, labelRoot := parseText(t, `(string, x in ["billing", "sales"])`)
	schema, err := CompileWithResolver(a, tree, root, func(name string) (ResolvedType, error) {
		if name != "label" {
			return ResolvedType{}, ErrUnknownType
		}
		return ResolvedType{Tree: label, Root: labelRoot, Name: name}, nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		src  string
		want bool
	}{
		{name: "tags only", src: `{"tags":["issue"],"labels":[],"text":"t","kind":"support_ticket"}`, want: true},
		{name: "labels only", src: `{"tags":[],"labels":["sales"],"text":"é","kind":"nps"}`, want: true},
		{name: "both", src: `{"tags":["issue"],"labels":["billing"],"text":"ok","kind":"nps"}`, want: true},
		{name: "neither", src: `{"tags":[],"labels":[],"text":"t","kind":"nps"}`, want: false},
		{name: "missing labels", src: `{"tags":["issue"],"text":"t","kind":"nps"}`, want: false},
		{name: "empty text", src: `{"tags":["issue"],"labels":[],"text":"","kind":"nps"}`, want: false},
		{name: "empty kind", src: `{"tags":["issue"],"labels":[],"text":"t","kind":""}`, want: false},
		{name: "unknown kind", src: `{"tags":[],"labels":["sales"],"text":"t","kind":"other"}`, want: false},
		{name: "invalid label despite tags", src: `{"tags":["issue"],"labels":["unknown"],"text":"t","kind":"nps"}`, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkObjectFieldValue(t, a, schema, tc.src, tc.want)
		})
	}

	b := NewArena()
	target := a.Type(schema)
	// All objects in these source schemas have valid text, kind and label elements.
	for _, tc := range []struct {
		tags, labels string
		want         bool
	}{
		{tags: `([(string)], len(x) >= 2)`, labels: `[(string, x in ["sales"])]`, want: true},
		{tags: `[(string)]`, labels: `([(string, x in ["sales"])], len(x) > 0)`, want: true},
		{tags: `[(string)]`, labels: `[(string, x in ["sales"])]`, want: false},
	} {
		src := `{"tags":` + tc.tags + `,"labels":` + tc.labels + `,"text":(string,len(x)>0),"kind":"nps"}`
		source := b.Type(compileText(t, b, src))
		if got := source.SubtypeOf(target); got != tc.want {
			t.Errorf("SubtypeOf(%s, feedback) = %t, want %t", src, got, tc.want)
		}
	}
}

func TestRequiredObjectFieldTypeCheckInterpretation(t *testing.T) {
	t.Parallel()
	a := NewArena()
	value := compileText(t, a, `{"tags": [1]}`)
	want := compileText(t, a, `{"tags": [1.0]}`)
	for _, src := range []string{
		`({"tags": [(real)]}, len(x.tags) > 0)`,
		`{"tags": ([(real)], len(x) > 0)}`,
	} {
		schema := compileText(t, a, src)
		got, err := a.TypeCheck(schema, value)
		if err != nil || got != want {
			t.Errorf("TypeCheck with %s = %d, %v; want interpreted real element", src, got, err)
		}
	}
}

func TestRequiredObjectFieldInheritedRefinements(t *testing.T) {
	t.Parallel()
	a := NewArena()
	def, defRoot := parseText(t, `({
		"tags": ([(string)], len(x) <= 2, owner="field"),
		"note": (string, optional)
	}, len(x) <= 1, owner="object")`)
	resolve := func(name string) (ResolvedType, error) {
		if name != "record" {
			return ResolvedType{}, ErrUnknownType
		}
		return ResolvedType{Tree: def, Root: defRoot, Name: name}, nil
	}
	cache := map[string]TypeID{}
	tree, root := parseText(t, `(record, len(x.tags) > 0)`)
	id, err := CompileWithResolver(a, tree, root, resolve, cache)
	if err != nil {
		t.Fatal(err)
	}
	schema := a.Type(id)
	if schema.Name() != "record" {
		t.Fatalf("lost object name: %q", schema.Name())
	}
	if owner, _ := schema.Metadata().Get("owner"); owner != "object" {
		t.Fatalf("object owner = %v", owner)
	}
	object := schema
	for object.Kind() == Refined {
		object = object.Base()
	}
	tags := object.MustGetField("tags")
	if owner, _ := tags.Metadata().Get("owner"); owner != "field" {
		t.Fatalf("tags owner = %v", owner)
	}
	if !object.MustGetField("note").Optional() || tags.Optional() {
		t.Fatal("changed optionality of inherited object fields")
	}
	checkObjectFieldValue(t, a, id, `{"tags":["ok"]}`, true)
	checkObjectFieldValue(t, a, id, `{"tags":[]}`, false)
	checkObjectFieldValue(t, a, id, `{"tags":["a","b","c"]}`, false)
	checkObjectFieldValue(t, a, id, `{"tags":["ok"],"note":"restricted by object length"}`, false)
	alias, aliasRoot := parseText(t, `(record)`)
	original, err := CompileWithResolver(a, alias, aliasRoot, resolve, cache)
	if err != nil {
		t.Fatal(err)
	}
	checkObjectFieldValue(t, a, original, `{"tags":[]}`, true)
}

func TestRequiredObjectFieldNamedString(t *testing.T) {
	t.Parallel()
	a := NewArena()
	def, defRoot := parseText(t, `(string, x in ["", "one", "two"], domain="kind")`)
	cache := map[string]TypeID{}
	compileRecord := func(src string) TypeID {
		t.Helper()
		tree, root := parseText(t, src)
		id, err := CompileWithResolver(a, tree, root, func(name string) (ResolvedType, error) {
			if name != "messageKind" {
				return ResolvedType{}, ErrUnknownType
			}
			return ResolvedType{Tree: def, Root: defRoot, Name: name}, nil
		}, cache)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	original := compileRecord(`{"kind":(messageKind)}`)
	narrow := compileRecord(`({"kind":(messageKind)}, len(x.kind) > 0)`)
	field, ok := a.Type(narrow).Traverse([]string{"kind"})
	if !ok || field.Name() != "messageKind" {
		t.Fatalf("lost field type name: %q", field.Name())
	}
	if domain, _ := field.Metadata().Get("domain"); domain != "kind" {
		t.Fatalf("lost field type metadata: %v", domain)
	}
	direct := a.Type(compileText(t, a, `{"kind":(string,x in ["one", "two"])}`))
	if !a.Type(narrow).Equivalent(direct) {
		t.Fatal("narrowing the field should remove exactly the empty enum member")
	}
	checkObjectFieldValue(t, a, narrow, `{"kind":"one"}`, true)
	checkObjectFieldValue(t, a, narrow, `{"kind":""}`, false)
	checkObjectFieldValue(t, a, narrow, `{"kind":"three"}`, false)
	checkObjectFieldValue(t, a, original, `{"kind":""}`, true)
}

func TestRequiredObjectFieldBoolean(t *testing.T) {
	t.Parallel()
	a, b := NewArena(), NewArena()
	schema := compileText(t, a, `({"valid":(bool)}, x.valid)`)
	direct := b.Type(compileText(t, b, `{"valid":true}`))
	if !a.Type(schema).Equivalent(direct) {
		t.Fatal("bare boolean field predicate must require true")
	}
	checkObjectFieldValue(t, a, schema, `{"valid":true}`, true)
	checkObjectFieldValue(t, a, schema, `{"valid":false}`, false)
}

func TestRequiredObjectFieldEnumDisjunction(t *testing.T) {
	t.Parallel()
	a, b := NewArena(), NewArena()
	projected := compileText(t, a, `({"kind": (string)}, x.kind == "support_ticket" || x.kind in ["feedback", "nps"])`)
	directSrc := `{"kind": (string, x == "support_ticket" || x in ["feedback", "nps"])}`
	direct := b.Type(compileText(t, b, directSrc))
	if !a.Type(projected).Equivalent(direct) {
		t.Fatal("the projected disjunction and the direct enum should subtype each other")
	}
	if _, err := a.TypeCheck(projected, compileText(t, a, directSrc)); err != nil {
		t.Fatalf("TypeCheck rejected the equivalent direct enum: %v", err)
	}
	checkObjectFieldValue(t, a, projected, `{"kind":"nps"}`, true)
	checkObjectFieldValue(t, a, projected, `{"kind":"support_ticket"}`, true)
	checkObjectFieldValue(t, a, projected, `{"kind":"other"}`, false)
}

func TestRequiredObjectFieldImpossibleAlternative(t *testing.T) {
	t.Parallel()
	a := NewArena()
	// Tags has a maximum length of zero, so only labels can satisfy the OR.
	const object = `{"tags": ([(string)], len(x) <= 0), "labels": [(string)]}`
	projected := a.Type(compileText(t, a, "("+object+", len(x.tags) > 0 || len(x.labels) > 0)"))
	want := a.Type(compileText(t, a, "("+object+", len(x.labels) > 0)"))
	if !projected.Equivalent(want) {
		t.Fatal("an impossible alternative must not affect the subtype relation")
	}
}

func TestRequiredObjectFieldConjunctionOfDisjunctions(t *testing.T) {
	t.Parallel()
	a := NewArena()
	schema := compileText(t, a, `({"a":(bool),"b":(bool),"c":(bool),"d":(bool)}, (x.a || x.b) && (x.c || x.d))`)
	for mask := 0; mask < 16; mask++ {
		leftA, leftB := mask&1 != 0, mask&2 != 0
		rightC, rightD := mask&4 != 0, mask&8 != 0
		src := fmt.Sprintf(`{"a":%t,"b":%t,"c":%t,"d":%t}`, leftA, leftB, rightC, rightD)
		checkObjectFieldValue(t, a, schema, src, (leftA || leftB) && (rightC || rightD))
	}
}

func TestRequiredObjectFieldDisjunctionLimit(t *testing.T) {
	t.Parallel()
	// Literal true fields make all products equivalent after expansion. This
	// exercises the branching limit without constructing 256 distinct types.
	for _, groups := range []int{8, 9} {
		var fields, clauses []string
		for i := 0; i < groups; i++ {
			fields = append(fields, fmt.Sprintf(`"a%d":true,"b%d":true`, i, i))
			clauses = append(clauses, fmt.Sprintf("(x.a%d || x.b%d)", i, i))
		}
		src := "({" + strings.Join(fields, ",") + "}, " + strings.Join(clauses, " && ") + ")"
		tree, root := parseText(t, src)
		a := NewArena()
		id, err := Compile(a, tree, root)
		if groups == 8 {
			if err != nil {
				t.Fatalf("256 products must compile: %v", err)
			}
			checkObjectFieldValue(t, a, id, "{"+strings.Join(fields, ",")+"}", true)
		} else {
			var diagnostic *CompileError
			if !errors.As(err, &diagnostic) || !strings.Contains(err.Error(), "256") {
				t.Fatalf("512 products should report the limit: %v", err)
			}
		}
	}
}

func TestRequiredObjectFieldAccessErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		src, reference string
	}{
		{src: `({"tags":[(string)]}, len(x.missing) > 0)`, reference: "x.missing"},
		{src: `({"tags":([(string)],optional)}, len(x.tags) > 0)`, reference: "x.tags"},
		{src: `({"tags":(int)}, len(x.tags) > 0)`, reference: "x.tags"},
		{src: `({"tags": (string | int)}, len(x.tags) > 0)`, reference: "x.tags"},
		{src: `({"record":{"tags":[(string)]}}, len(x.record.tags) > 0)`, reference: "x.record.tags"},
		{src: `(string, len(x.tags) > 0)`, reference: "x.tags"},
		{src: `({"valid":(string)}, x.valid)`, reference: "x.valid"},
		{src: `({"tags":[(string)]}, len(x.tags) > 0 || len(x.missing) > 0)`, reference: "x.missing"},
	} {
		t.Run(tc.src, func(t *testing.T) {
			tree, root := parseText(t, tc.src)
			_, err := Compile(NewArena(), tree, root)
			var diagnostic *CompileError
			if !errors.As(err, &diagnostic) {
				t.Fatalf("compile error = %v, want CompileError", err)
			}
			span := diagnostic.Span
			if !span.Valid() || span.End.Offset() > len(tc.src) {
				t.Fatalf("invalid diagnostic span: %+v", span)
			}
			if got := tc.src[span.Start.Offset():span.End.Offset()]; got != tc.reference {
				t.Errorf("diagnostic points to %q, want %q", got, tc.reference)
			}
		})
	}
}
