package compiled

import (
	"github.com/birdie-ai/katschema/parser/ast"
	"github.com/birdie-ai/katschema/parser/token"
)

// If x < 0 || x > 0 splits an int field into two branches, both still use
// int as their base. A later rule like x < 10 can narrow both branches.
func (a *Arena) hasCommonPredicateBase(id TypeID) bool {
	base := a.refinementOf(id).base
	if a.Node(base).kind != Sum {
		return true
	}
	members := a.sum(base)
	first := a.refinementOf(members[0]).base
	for _, member := range members[1:] {
		if a.refinementOf(member).base != first {
			return false
		}
	}
	return true
}

// constrainTarget applies all predicates for x or one selected field.
// If an earlier predicate produced a sum, every member receives the new terms.
func (c *compiler) constrainTarget(value TypeID, target string, terms []ast.NodeID) (TypeID, error) {
	r := c.a.refinementOf(value)
	var result TypeID
	if c.a.Node(r.base).kind == Sum {
		result = c.a.Never()
		for _, member := range c.a.sum(r.base) {
			narrowed, err := c.constrainTarget(member, target, terms)
			if err != nil {
				return 0, err
			}
			result = c.a.internSum([2]TypeID{result, narrowed})
		}
	} else {
		n := c.targetNormalizer(r, target)
		narrowed, err := n.intersectTerms(terms)
		if err != nil {
			return 0, err
		}
		result = narrowed
	}
	if result == c.a.Never() || r.metadata == 0 && r.name == 0 {
		return result, nil
	}
	narrow := c.a.refinementOf(result)
	metadata := c.a.mergeMetadata(narrow.metadata, r.metadata)
	name := r.name
	if name == 0 {
		name = narrow.name
	}
	return c.a.internRefinedNamed(narrow.base, narrow.constraint, metadata, name), nil
}

func (n *normalizer) intersectTerms(terms []ast.NodeID) (TypeID, error) {
	for i, term := range terms {
		if n.requiresSum(term) {
			value, err := n.finishType()
			if err != nil {
				return 0, err
			}
			for _, expr := range terms[i:] {
				value, err = n.intersectExpr(value, expr)
				if err != nil {
					return 0, err
				}
			}
			return value, nil
		}
		if err := n.consume(term); err != nil {
			return 0, err
		}
	}
	return n.finishType()
}

func (n *normalizer) finishType() (TypeID, error) {
	ct, impossible, err := n.finish()
	if err != nil {
		return 0, err
	}
	if impossible {
		return n.c.a.Never(), nil
	}
	return n.c.a.internRefined(n.base, ct, 0), nil
}

// x == 1 || x in [2, 3] lists a few allowed values, so it fits in one enum.
// x < 0 || x > 0 needs two ranges to leave out zero.
func (n *normalizer) requiresSum(expr ast.NodeID) bool {
	expr = n.ungroup(expr)
	if n.c.t.Node(expr).Kind() != ast.Binary {
		return false
	}
	b := n.c.t.Binary(expr)
	switch b.Op {
	case token.And:
		return n.requiresSum(b.Left) || n.requiresSum(b.Right)
	case token.Or:
		return !n.isEnumExpr(expr)
	}
	return false
}

func (n *normalizer) isEnumExpr(expr ast.NodeID) bool {
	expr = n.ungroup(expr)
	if n.c.t.Node(expr).Kind() != ast.Binary {
		return false
	}
	b := n.c.t.Binary(expr)
	if b.Op == token.Or {
		return n.isEnumExpr(b.Left) && n.isEnumExpr(b.Right)
	}
	return b.Op == token.Eq || b.Op == token.In
}

func (n *normalizer) intersectExpr(value TypeID, expr ast.NodeID) (TypeID, error) {
	c := n.c
	expr = n.ungroup(expr)
	if c.t.Node(expr).Kind() == ast.Binary {
		b := c.t.Binary(expr)
		switch b.Op {
		case token.And:
			left, err := n.intersectExpr(value, b.Left)
			if err != nil {
				return 0, err
			}
			return n.intersectExpr(left, b.Right)
		case token.Or:
			if !n.isEnumExpr(expr) {
				left, err := n.intersectExpr(value, b.Left)
				if err != nil {
					return 0, err
				}
				right, err := n.intersectExpr(value, b.Right)
				if err != nil {
					return 0, err
				}
				return c.a.internSum([2]TypeID{left, right}), nil
			}
		}
	}
	if c.a.Node(value).kind == Sum {
		result := c.a.Never()
		for _, member := range c.a.sum(value) {
			part, err := n.intersectExpr(member, expr)
			if err != nil {
				return 0, err
			}
			result = c.a.internSum([2]TypeID{result, part})
		}
		return result, nil
	}
	// Even if earlier terms leave no values, check later terms for errors.
	// (int, x < 0 || x > 0, x == 0, len(x) > 1) must reject len(x).
	r := c.a.refinementOf(value)
	if value == c.a.Never() {
		r.base = n.base
	}
	next := c.targetNormalizer(r, n.target)
	if err := next.consume(expr); err != nil {
		return 0, err
	}
	if value == c.a.Never() {
		return value, nil
	}
	return next.finishType()
}
