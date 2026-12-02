package compiled

import (
	"slices"
	"strings"

	"github.com/birdie-ai/katschema/parser/ast"
	"github.com/birdie-ai/katschema/parser/token"
)

// constrainObject applies predicates on one field to that field's type.
// A choice between fields, such as x.a > 0 || x.b > 0, produces a sum of
// object types so each alternative keeps its own field requirements.
func (c *compiler) constrainObject(object refinement, terms []ast.NodeID) (TypeID, error) {
	branches := [][]ast.NodeID{nil}
	for _, expr := range terms {
		var err error
		branches, err = c.objectBranches(branches, expr)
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
			// A required never field makes this whole object impossible.
			// Drop it so subtype checks consider only alternatives that can accept values.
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

// Each independent choice between two fields doubles the number of branches.
// For example, (x.a || x.b) && (x.c || x.d) produces four branches.
// Limit expansion before copying their terms.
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
			// Keep x.a < 0 || x.a > 0 on field a. Expanding it here would
			// duplicate whole objects for every independent field choice.
			if c.predicateField(expr) != "" {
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

// predicateField returns the field name when every part of an && or || tests
// the same field. It returns "" if the parts use different fields or no field.
func (c *compiler) predicateField(expr ast.NodeID) string {
	if c.t.Node(expr).Kind() == ast.Group {
		return c.predicateField(c.t.Group(expr))
	}
	if c.t.Node(expr).Kind() == ast.Binary {
		b := c.t.Binary(expr)
		if b.Op == token.Or || b.Op == token.And {
			if field := c.predicateField(b.Left); field != "" && field == c.predicateField(b.Right) {
				return field
			}
			return ""
		}
	}
	if ref := c.fieldReference(expr); ref != 0 {
		return c.t.Ident(ref)
	}
	return ""
}

func (c *compiler) firstFieldReference(terms []ast.NodeID) ast.NodeID {
	for _, term := range terms {
		if ref := c.fieldReference(term); ref != 0 {
			return ref
		}
	}
	return 0
}

// fieldReference finds the first field selector in an expression.
// The parser stores x.tags as Ident("x.tags"), so check the "x." prefix.
// The normalizer rejects comparisons such as x.a < x.b because bounds must be literals.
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
	byField := make(map[int][]ast.NodeID)
	for _, expr := range terms {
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
			if !c.a.hasCommonPredicateBase(fields[i].Value) {
				return 0, c.errorf(ref, "%s cannot select a sum-typed field", target)
			}
			byField[i] = append(byField[i], expr)
			continue
		}
		if err := root.consume(expr); err != nil {
			return 0, err
		}
	}

	base := object.base
	if len(byField) != 0 {
		fields = slices.Clone(fields) // the original object can be a cached named type
		for i := range fields {
			if terms := byField[i]; len(terms) > 0 {
				target := "x." + c.a.StringValue(fields[i].Name)
				value, err := c.constrainTarget(fields[i].Value, target, terms)
				if err != nil {
					return 0, err
				}
				fields[i].Value = value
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
