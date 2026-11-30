package compiled

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"

	"github.com/birdie-ai/katschema/math/decimal"
	"github.com/birdie-ai/katschema/parser/ast"
	"github.com/birdie-ai/katschema/parser/token"
)

type CompileError struct {
	Span token.Span
	Err  error
}

var (
	ErrOptionalUnexpected = errors.New("optional is only valid in the object field")
	ErrUnknownType        = errors.New("unknown type")
	ErrResolveCycle       = errors.New("cycle detection when resolving type")
)

// TypeResolver expands a non-builtin named type into an AST definition. Name
// is an optional name for the resolved refinement.
// Implementations must not mutate shared compiler or resolver state.
// The CacheKey is optional and is only useful in the case the user has "dynamic"
// type resolution, one such example could be a type that has different shape per
// customer. If not used, the type name is used as key.
type ResolvedType struct {
	Tree     *ast.Tree
	Root     ast.NodeID
	Name     string
	CacheKey string
}

type TypeResolver func(name string) (ResolvedType, error)

func (e *CompileError) Error() string { return fmt.Sprintf("compile: %s", e.Err.Error()) }
func (e *CompileError) Unwrap() error { return e.Err }

// Compile lowers root into a canonical semantic type in the arena.
func Compile(a *Arena, t *ast.Tree, root ast.NodeID) (TypeID, error) {
	return CompileWithResolver(a, t, root, nil, nil)
}

func CompileWithResolver(a *Arena, t *ast.Tree, root ast.NodeID, resolve TypeResolver, cache map[string]TypeID) (TypeID, error) {
	a.init()
	c := compiler{a: a, t: t, resolve: resolve, resolving: make(map[string]bool), resolved: cache}
	id, optional, err := c.value(root, false)
	if err != nil {
		return 0, err
	}

	// TODO(i4k): we have to decide if we allow optional in any value.
	// The problem is that if whole schema is (string, optional)
	// how does you provide emptiness? does it make sense to accept
	// a literal `null` for such type? I don't like this because null is
	// a literal value in Katschema, not the absense.
	// So maybe we should allow parsing an empty string into a ks.Never and
	// then consider this as a valid emptiness? we can easily address this
	// in the future, blocking now such usage until we decide what to do!
	if optional {
		return 0, c.error(root, ErrOptionalUnexpected)
	}
	return id, nil
}

type compiler struct {
	a         *Arena
	t         *ast.Tree
	resolve   TypeResolver
	resolving map[string]bool // used for cycle-detection.
	resolved  map[string]TypeID
}

func (c *compiler) errorf(id ast.NodeID, format string, args ...any) error {
	return &CompileError{Span: c.t.Node(id).Span(), Err: fmt.Errorf(format, args...)}
}

func (c *compiler) error(id ast.NodeID, err error) error {
	return &CompileError{Span: c.t.Node(id).Span(), Err: err}
}

func (c *compiler) value(id ast.NodeID, field bool) (TypeID, bool, error) {
	n := c.t.Node(id)
	switch n.Kind() {
	case ast.Null, ast.Bool, ast.Int, ast.Decimal, ast.String:
		t, err := c.scalarLiteral(id)
		return t, false, err
	case ast.List:
		t, err := c.list(id)
		return t, false, err
	case ast.Tuple:
		t, err := c.tuple(c.t.Tuple(id))
		return t, false, err
	case ast.Object:
		t, err := c.object(id)
		return t, false, err
	case ast.Sum:
		t, err := c.sum(id, false)
		return t, false, err
	case ast.Schema:
		return c.schema(id, field)
	default:
		return 0, false, c.errorf(id, "%s is not a value or schema", n.Kind())
	}
}

func (c *compiler) scalarLiteral(id ast.NodeID) (TypeID, error) {
	atom, err := c.scalarLiteralAtom(id)
	if err != nil {
		return 0, err
	}

	var base TypeID
	switch c.t.Node(id).Kind() {
	case ast.Null:
		base = c.a.Null()
	case ast.Bool:
		base = c.a.Bool()
	case ast.Int:
		base = c.a.Int()
	case ast.Decimal:
		base = c.a.Real()
	case ast.String:
		base = c.a.String()
	default:
		panic("not a scalar literal")
	}
	return c.a.internLiteral(base, atom), nil
}

func (c *compiler) scalarLiteralAtom(id ast.NodeID) (TypeID, error) {
	switch c.t.Node(id).Kind() {
	case ast.Null:
		// NOTE(i4k): Null is both the null type and its only literal value.
		return c.a.Null(), nil
	case ast.Bool:
		return c.a.internBool(c.t.Bool(id)), nil
	case ast.Int:
		return c.intAtom(id, c.t.Int(id))
	case ast.Decimal:
		return c.realAtom(id, c.t.Decimal(id))
	case ast.String:
		return c.a.internStringAtom(c.t.String(id)), nil
	default:
		return 0, c.errorf(id, "%s is not a scalar literal", c.t.Node(id).Kind())
	}
}

func (c *compiler) intAtom(id ast.NodeID, raw string) (TypeID, error) {
	if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return c.a.internInt(v), nil
	}
	var v big.Int
	if _, ok := v.SetString(raw, 10); !ok {
		return 0, c.errorf(id, "invalid integer literal %q", raw)
	}
	// NOTE(i4k): v.Bytes() usage is important here! it gives a big-endian encoded big int.
	return c.a.internRawBigInt(v.Sign() < 0, v.Bytes()), nil
}

func (c *compiler) realAtom(id ast.NodeID, raw string) (TypeID, error) {
	input := []byte(raw)
	parts, err := decimal.Parse(input, input[:0])
	if err != nil {
		return 0, c.errorf(id, "invalid number literal %q", raw)
	}
	return c.a.internRawReal(parts.Neg, parts.Digits, parts.Exp), nil
}

func (c *compiler) list(id ast.NodeID) (TypeID, error) {
	elems := c.t.List(id)
	if len(elems) == 1 && c.hasSchemaSyntax(elems[0]) {
		elem, optional, err := c.value(elems[0], false)
		if err != nil {
			return 0, err
		}
		if optional {
			return 0, c.error(elems[0], ErrOptionalUnexpected)
		}
		return c.a.internList(elem), nil
	}
	for _, elem := range elems {
		if c.hasSchemaSyntax(elem) {
			return 0, c.errorf(id, "array schemas must contain exactly one element schema")
		}
	}
	return c.tuple(elems)
}

func (c *compiler) tuple(elems []ast.NodeID) (TypeID, error) {
	out := make([]TypeID, len(elems))
	for i, elem := range elems {
		t, optional, err := c.value(elem, false)
		if err != nil {
			return 0, err
		}
		if optional {
			return 0, c.error(elem, ErrOptionalUnexpected)
		}
		out[i] = t
	}
	return c.a.internTuple(out), nil
}

func (c *compiler) hasSchemaSyntax(id ast.NodeID) bool {
	switch c.t.Node(id).Kind() {
	case ast.Schema, ast.Sum:
		return true
	case ast.List, ast.Tuple:
		elems, _ := astElements(c.t, id)
		for _, x := range elems {
			if c.hasSchemaSyntax(x) {
				return true
			}
		}
	case ast.Object:
		for _, f := range c.t.Object(id) {
			if c.hasSchemaSyntax(f.Value) {
				return true
			}
		}
	}
	return false
}

func (c *compiler) object(id ast.NodeID) (TypeID, error) {
	src := c.t.Object(id)
	fields := make([]Field, len(src))
	seen := make(map[string]struct{}, len(src))
	for i, f := range src {
		name := c.t.Text(f.Name)
		if _, ok := seen[name]; ok {
			return 0, c.errorf(id, "duplicate object field %q", name)
		}
		seen[name] = struct{}{}

		t, optional, err := c.value(f.Value, true)
		if err != nil {
			return 0, err
		}
		var flags FieldFlags
		if optional {
			flags |= FieldOptional
		}
		metadata, err := c.metadataForValue(f.Value)
		if err != nil {
			return 0, err
		}
		fields[i] = Field{Name: c.a.internString(name), Value: t, Flags: flags, Metadata: metadata}
	}
	return c.a.internObject(fields), nil
}

func (c *compiler) sum(id ast.NodeID, typePosition bool) (TypeID, error) {
	s := c.t.Sum(id)

	var members [2]TypeID
	left, err := c.sumMember(s.Left, typePosition)
	if err != nil {
		return 0, err
	}
	members[0] = left
	right, err := c.sumMember(s.Right, typePosition)
	if err != nil {
		return 0, err
	}
	members[1] = right
	return c.a.internSum(members), nil
}

func (c *compiler) sumMember(id ast.NodeID, typePosition bool) (TypeID, error) {
	switch c.t.Node(id).Kind() {
	case ast.Sum:
		return c.sum(id, typePosition)
	case ast.Name, ast.Path:
		return c.typeRef(id)
	case ast.List, ast.Tuple, ast.Object:
		if typePosition {
			return c.typeRef(id)
		}
	}
	typ, optional, err := c.value(id, false)
	if err != nil {
		return 0, err
	}
	if optional {
		return 0, c.error(id, ErrOptionalUnexpected)
	}
	return typ, nil
}

func (c *compiler) schema(id ast.NodeID, field bool) (TypeID, bool, error) {
	s := c.t.Schema(id)
	base, err := c.typeRef(s.Type)
	if err != nil {
		return 0, false, err
	}

	// NOTE(i4k): When you do (int8, x >= 0) it actually means (int, x >= 0, x <= 127) because
	// (int8) is an alias for (int, -128 <= x <= 127).
	// So here we need to pull their intrinsic range into the same normalizer of this schema
	// refinement.
	initial := normConstraint{}
	var inheritedMetadata MetadataID
	var inheritedName StringID
	if n := c.a.Node(base); n.kind == Refined {
		r := c.a.refinements[n.data]
		inheritedMetadata = r.metadata
		inheritedName = r.name
		switch c.a.Node(r.base).kind {
		case Int:
			base = r.base
			initial = c.a.intConstraintNorm(r.constraint)
		case Real:
			base = r.base
			initial = c.a.realConstraintNorm(r.constraint)
		case String:
			base = r.base
			initial = c.a.stringConstraintNorm(r.constraint)
		default:
			// Metadata-only refinements are transparent. Preserve their metadata
			// while rejecting additional constraints that this normalizer cannot
			// merge.
			if r.constraint == 0 {
				base = r.base
			} else if hasConstraintClause(c.t, s.Clauses) {
				return 0, false, c.errorf(id, "cannot refine %s with additional constraints", c.a.Node(r.base).kind)
			}
		}
	}

	if c.t.Node(s.Type).Kind() == ast.Sum || c.a.Node(base).kind == Sum {
		for _, clause := range s.Clauses {
			if c.t.Node(clause).Kind() == ast.Constraint {
				return 0, false, c.errorf(clause, "constraints must be applied to individual sum alternatives")
			}
		}
	}

	optional, err := c.optionality(s.Clauses)
	if err != nil {
		return 0, false, err
	}
	if optional && !field {
		return 0, false, c.error(id, ErrOptionalUnexpected)
	}
	constraint, impossible, err := c.extendNormalizeConstraints(base, initial, s.Clauses)
	if err != nil {
		return 0, false, err
	}
	if impossible {
		return c.a.Never(), optional, nil
	}
	metadata, err := c.metadata(s.Clauses)
	if err != nil {
		return 0, false, err
	}
	metadata = c.a.mergeMetadata(inheritedMetadata, metadata)
	return c.a.internRefinedNamed(base, constraint, metadata, inheritedName), optional, nil
}

func hasConstraintClause(t *ast.Tree, clauses []ast.NodeID) bool {
	for _, id := range clauses {
		if t.Node(id).Kind() == ast.Constraint {
			return true
		}
	}
	return false
}

func (c *compiler) metadataForValue(id ast.NodeID) (MetadataID, error) {
	if c.t.Node(id).Kind() != ast.Schema {
		return 0, nil
	}
	// NOTE(i4k): schema already extracts metadata while compiling the refinement.
	for _, clause := range c.t.Schema(id).Clauses {
		if c.t.Node(clause).Kind() != ast.Attr {
			continue
		}
		if c.t.Text(c.t.Attr(clause).Name) != "optional" {
			return c.metadata(c.t.Schema(id).Clauses)
		}
	}
	return 0, nil
}

func (c *compiler) metadata(clauses []ast.NodeID) (MetadataID, error) {
	// NOTE(i4k): Keep the common metadata-free path allocation-free. In particular,
	// optional is represented on the object field and must not create an
	// empty metadata value of its own.
	var attrs []Attribute
	for _, id := range clauses {
		if c.t.Node(id).Kind() != ast.Attr {
			continue
		}
		attr := c.t.Attr(id)
		// optional is represented structurally on object fields and is not
		// duplicated in the metadata set.
		if c.t.Text(attr.Name) == "optional" {
			continue
		}
		entry := Attribute{Name: c.a.internString(c.t.Text(attr.Name)), HasValue: attr.HasValue}
		if attr.HasValue {
			value, _, err := c.value(attr.Value, false)
			if err != nil {
				return 0, c.error(id, err)
			}
			entry.Value = value
		}
		attrs = append(attrs, entry)
	}
	return c.a.internMetadata(attrs), nil
}

func (c *compiler) typeRef(id ast.NodeID) (TypeID, error) {
	switch c.t.Node(id).Kind() {
	case ast.Name:
		switch c.t.Name(id) {
		case "any":
			return c.a.Any(), nil
		case "never":
			return c.a.Never(), nil
		case "null":
			return c.a.Null(), nil
		case "bool":
			return c.a.Bool(), nil
		case "int":
			return c.a.Int(), nil
		case "real":
			return c.a.Real(), nil
		case "string":
			return c.a.String(), nil
		case "int8":
			return c.a.Int8(), nil
		case "int16":
			return c.a.Int16(), nil
		case "int32":
			return c.a.Int32(), nil
		case "int64":
			return c.a.Int64(), nil
		case "uint8":
			return c.a.Uint8(), nil
		case "uint16":
			return c.a.Uint16(), nil
		case "uint32":
			return c.a.Uint32(), nil
		case "uint64":
			return c.a.Uint64(), nil
		case "float32":
			return c.a.Float32(), nil
		case "float64", "float":
			return c.a.Float64(), nil
		case "datetime":
			return c.a.DateTime(), nil
		default:
			name := c.t.Name(id)
			if c.resolve == nil {
				return 0, c.errorf(id, "%w %q", ErrUnknownType, name)
			}
			if c.resolving[name] {
				return 0, c.errorf(id, "%w: name %q", ErrResolveCycle, name)
			}
			resolution, err := c.resolve(name)
			if err != nil {
				return 0, c.error(id, err)
			}
			cacheKey := resolution.CacheKey
			if cacheKey == "" {
				cacheKey = name
			}
			if c.resolved != nil {
				if resolved, ok := c.resolved[cacheKey]; ok {
					return resolved, nil
				}
			}
			if resolution.Tree == nil || resolution.Root == 0 {
				return 0, c.errorf(id, "%w %q", ErrUnknownType, name)
			}
			c.resolving[cacheKey] = true

			// TODO(i4k): This is hacky, we are in hurry... somehow it should be possible to
			// invoke a standalone compiler providing an arbitrary tree.
			previousTree := c.t
			c.t = resolution.Tree
			resolved, optional, compileErr := c.value(resolution.Root, false)
			c.t = previousTree
			delete(c.resolving, cacheKey)
			if compileErr != nil {
				return 0, compileErr
			}
			if optional {
				return 0, c.errorf(id, "resolved type %q cannot be optional", name)
			}
			if resolution.Name != "" {
				resolved = c.a.withRefinedName(resolved, resolution.Name)
			}
			if c.resolved != nil {
				c.resolved[cacheKey] = resolved
			}
			return resolved, nil
		}
	case ast.List:
		elems := c.t.List(id)
		if len(elems) != 1 {
			return 0, c.errorf(id, "array type must contain exactly one element schema")
		}
		elem, optional, err := c.value(elems[0], false)
		if err != nil {
			return 0, err
		}
		if optional {
			return 0, c.error(elems[0], ErrOptionalUnexpected)
		}
		return c.a.internList(elem), nil
	case ast.Tuple:
		return c.tuple(c.t.Tuple(id))
	case ast.Object:
		return c.object(id)
	case ast.Sum:
		return c.sum(id, true)
	case ast.Path:
		return 0, c.errorf(id, "type paths require a resolver")
	default:
		return 0, c.errorf(id, "%s cannot be used as a type reference", c.t.Node(id).Kind())
	}
}

func (c *compiler) optionality(clauses []ast.NodeID) (bool, error) {
	var (
		set bool
		val bool
	)
	for _, id := range clauses {
		if c.t.Node(id).Kind() != ast.Attr {
			continue
		}
		a := c.t.Attr(id)
		if c.t.Text(a.Name) != "optional" {
			continue
		}
		v := true
		if a.HasValue {
			if c.t.Node(a.Value).Kind() != ast.Bool {
				return false, c.errorf(id, "optional must be boolean")
			}
			v = c.t.Bool(a.Value)
		}
		if set && val != v {
			return false, c.errorf(id, "conflicting optional clauses")
		}
		set, val = true, v
	}
	return set && val, nil
}
