package compiled

import (
	"slices"
	"strings"

	"github.com/birdie-ai/katschema/parser/ast"
	"github.com/birdie-ai/katschema/parser/token"
)

// A conjunction refines a single object. A disjunction denotes a sum of those
// objects, so validation and subtype checks use the same compiled field types.
func (c *compiler) constrainObject(object refinement, clauses []ast.NodeID) (TypeID, error) {
	branches := [][]ast.NodeID{nil}
	for _, id := range clauses {
		if c.t.Node(id).Kind() != ast.Constraint {
			continue
		}
		var err error
		branches, err = c.objectBranches(branches, c.t.Constraint(id))
		if err != nil {
			return 0, err
		}
	}
	result := c.a.Never()
	for _, branch := range branches {
		member, err := c.constrainObjectBranch(object, branch)
		if err != nil {
			return 0, err
		}
		if len(branches) > 1 && c.a.hasImpossibleField(member) {
			// An empty alternative cannot impose extra subtype requirements
			// on the inhabited alternatives of the sum.
			continue
		}
		if result == c.a.Never() {
			result = member
		} else {
			result = c.a.internSum([2]TypeID{result, member})
		}
	}
	return result, nil
}

func (a *Arena) hasImpossibleField(object TypeID) bool {
	base := a.refinementOf(object).base
	if a.Node(base).kind != Object {
		return false
	}
	for _, field := range a.objectFields(base) {
		if !field.Optional() && a.baseKind(field.Value) == Never {
			return true
		}
	}
	return false
}

// Distributing conjunctions over disjunctions can produce exponentially many
// object shapes from a short schema. Bound that expansion before allocating.
const maxObjectConstraintBranches = 256

func (c *compiler) objectBranches(branches [][]ast.NodeID, expr ast.NodeID) ([][]ast.NodeID, error) {
	for c.t.Node(expr).Kind() == ast.Group {
		expr = c.t.Group(expr)
	}
	if c.t.Node(expr).Kind() == ast.Binary {
		b := c.t.Binary(expr)
		switch b.Op {
		case token.And:
			left, err := c.objectBranches(branches, b.Left)
			if err != nil {
				return nil, err
			}
			return c.objectBranches(left, b.Right)
		case token.Or:
			// A disjunction of equalities on one field is an enum. Keeping it
			// on that field lets a source enum subtype it as a whole.
			if c.enumField(expr) != "" {
				break
			}
			if len(branches)*2 > maxObjectConstraintBranches {
				return nil, c.errorf(expr, "object constraints exceed %d alternatives", maxObjectConstraintBranches)
			}
			other := make([][]ast.NodeID, len(branches))
			for i, branch := range branches {
				other[i] = slices.Clone(branch)
			}
			left, err := c.objectBranches(branches, b.Left)
			if err != nil {
				return nil, err
			}
			right, err := c.objectBranches(other, b.Right)
			if err != nil {
				return nil, err
			}
			if len(left)+len(right) > maxObjectConstraintBranches {
				return nil, c.errorf(expr, "object constraints exceed %d alternatives", maxObjectConstraintBranches)
			}
			return append(left, right...), nil
		}
	}
	for i := range branches {
		branches[i] = append(branches[i], expr)
	}
	return branches, nil
}

// enumField identifies disjunctions supported by normalizer.consumeEnumOr.
func (c *compiler) enumField(expr ast.NodeID) string {
	if c.t.Node(expr).Kind() == ast.Group {
		return c.enumField(c.t.Group(expr))
	}
	if c.t.Node(expr).Kind() != ast.Binary {
		return ""
	}
	b := c.t.Binary(expr)
	switch b.Op {
	case token.Eq, token.In:
		if ref := c.fieldReference(expr); ref != 0 {
			return c.t.Ident(ref)
		}
	case token.Or:
		if field := c.enumField(b.Left); field != "" && field == c.enumField(b.Right) {
			return field
		}
	}
	return ""
}

func (c *compiler) firstFieldReference(clauses []ast.NodeID) ast.NodeID {
	for _, clause := range clauses {
		if c.t.Node(clause).Kind() == ast.Constraint {
			if ref := c.fieldReference(c.t.Constraint(clause)); ref != 0 {
				return ref
			}
		}
	}
	return 0
}

// fieldReference finds the selector that binds x for this predicate. A
// second, distinct selector within a comparison is rejected by the normalizer,
// which requires a literal bound or an enum of literals.
func (c *compiler) fieldReference(expr ast.NodeID) ast.NodeID {
	switch c.t.Node(expr).Kind() {
	case ast.Ident:
		if strings.HasPrefix(c.t.Ident(expr), "x.") {
			return expr
		}
	case ast.Group:
		return c.fieldReference(c.t.Group(expr))
	case ast.Binary:
		b := c.t.Binary(expr)
		if ref := c.fieldReference(b.Left); ref != 0 {
			return ref
		}
		return c.fieldReference(b.Right)
	case ast.Call:
		for _, arg := range c.t.Fncall(expr).Args {
			if ref := c.fieldReference(arg); ref != 0 {
				return ref
			}
		}
	}
	return 0
}

func (c *compiler) constrainObjectBranch(object refinement, terms []ast.NodeID) (TypeID, error) {
	fields := c.a.objectFields(object.base)
	root := c.targetNormalizer(object, "x")
	byField := make(map[int]*normalizer)
	for _, expr := range terms {
		n := root
		if ref := c.fieldReference(expr); ref != 0 {
			target := c.t.Ident(ref)
			name := strings.TrimPrefix(target, "x.")
			if strings.Contains(name, ".") {
				return 0, c.errorf(ref, "nested field selector %s is unsupported", target)
			}
			i := c.a.findField(fields, name)
			if i < 0 {
				return 0, c.errorf(ref, "unknown object field %q", name)
			}
			if fields[i].Optional() {
				return 0, c.errorf(ref, "%s must select a required field", target)
			}
			if c.a.baseKind(fields[i].Value) == Sum {
				return 0, c.errorf(ref, "%s cannot select a sum-typed field", target)
			}
			n = byField[i]
			if n == nil {
				n = c.targetNormalizer(c.a.refinementOf(fields[i].Value), target)
				byField[i] = n
			}
		}
		if err := n.consume(expr); err != nil {
			return 0, err
		}
	}

	base := object.base
	if len(byField) != 0 {
		fields = slices.Clone(fields) // the original object can be a cached named type
		for i := range fields {
			if n := byField[i]; n != nil {
				ct, impossible, err := n.finish()
				if err != nil {
					return 0, err
				}
				r := c.a.refinementOf(fields[i].Value)
				if impossible {
					fields[i].Value = c.a.Never()
				} else {
					fields[i].Value = c.a.internRefinedNamed(r.base, ct, r.metadata, r.name)
				}
			}
		}
		base = c.a.internObject(fields)
	}
	ct, impossible, err := root.finish()
	if err != nil {
		return 0, err
	}
	if impossible {
		return c.a.Never(), nil
	}
	return c.a.internRefined(base, ct, 0), nil
}

func (c *compiler) targetNormalizer(r refinement, target string) *normalizer {
	return &normalizer{c: c, base: r.base, target: target, n: c.a.constraintNorm(r.constraint)}
}
