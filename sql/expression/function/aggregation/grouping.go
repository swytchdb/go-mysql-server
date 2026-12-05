// Copyright 2026 Dolthub, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package aggregation

import (
	"fmt"
	"strings"

	"github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/types"
)

// Grouping is GROUPING(expr [, expr] ...), which is only allowed with GROUP BY ... WITH ROLLUP. Each argument must be
// one of the GROUP BY expressions. For each result row it returns a bitmask with one bit per argument, the first
// argument being the most significant: a bit is 1 if its GROUP BY expression is rolled up in that row, which makes it
// a super-aggregate row in which the expression is NULL, and 0 if not.
//
// The GROUP BY ... WITH ROLLUP iterator computes its value; GroupByIndexes says which GROUP BY expression each
// argument is.
//
// https://dev.mysql.com/doc/refman/8.0/en/miscellaneous-functions.html#function_grouping
type Grouping struct {
	args []sql.Expression
	// GroupByIndexes holds, for each argument, the index of the GROUP BY expression it matches.
	GroupByIndexes []int
	id             sql.ColumnId
}

var _ sql.FunctionExpression = (*Grouping)(nil)
var _ sql.Aggregation = (*Grouping)(nil)
var _ sql.CollationCoercible = (*Grouping)(nil)

// NewGrouping returns GROUPING(args...).
func NewGrouping(args ...sql.Expression) (sql.Expression, error) {
	if len(args) == 0 {
		return nil, sql.ErrInvalidArgumentNumber.New("GROUPING", "at least 1", 0)
	}
	return &Grouping{args: args}, nil
}

// Value returns GROUPING's result for a row in which the GROUP BY expressions from index |rolledUpFrom| on are rolled
// up.
func (g *Grouping) Value(rolledUpFrom int) int64 {
	var mask int64
	for _, idx := range g.GroupByIndexes {
		mask <<= 1
		if idx >= rolledUpFrom {
			mask |= 1
		}
	}
	return mask
}

// Id implements sql.IdExpression.
func (g *Grouping) Id() sql.ColumnId {
	return g.id
}

// WithId implements sql.IdExpression.
func (g *Grouping) WithId(id sql.ColumnId) sql.IdExpression {
	ret := *g
	ret.id = id
	return &ret
}

// FunctionName implements sql.FunctionExpression.
func (g *Grouping) FunctionName() string {
	return "grouping"
}

// Description implements sql.FunctionExpression.
func (g *Grouping) Description() string {
	return "returns whether GROUP BY ... WITH ROLLUP rolled up its arguments in the current row."
}

// Resolved implements sql.Expression.
func (g *Grouping) Resolved() bool {
	for _, arg := range g.args {
		if !arg.Resolved() {
			return false
		}
	}
	return true
}

func (g *Grouping) String() string {
	args := make([]string, len(g.args))
	for i, arg := range g.args {
		args[i] = arg.String()
	}
	return fmt.Sprintf("grouping(%s)", strings.Join(args, ", "))
}

// Type implements sql.Expression.
func (g *Grouping) Type(ctx *sql.Context) sql.Type {
	return types.Int64
}

// CollationCoercibility implements sql.CollationCoercible.
func (g *Grouping) CollationCoercibility(ctx *sql.Context) (collation sql.CollationID, coercibility byte) {
	return sql.Collation_binary, 5
}

// IsNullable implements sql.Expression. MySQL reports GROUPING's result as nullable.
func (g *Grouping) IsNullable(ctx *sql.Context) bool {
	return true
}

// Children implements sql.Expression.
func (g *Grouping) Children() []sql.Expression {
	return g.args
}

// WithChildren implements sql.Expression.
func (g *Grouping) WithChildren(ctx *sql.Context, children ...sql.Expression) (sql.Expression, error) {
	if len(children) != len(g.args) {
		return nil, sql.ErrInvalidChildrenNumber.New(g, len(children), len(g.args))
	}
	ng := *g
	ng.args = children
	return &ng, nil
}

// WithWindow implements sql.WindowAdaptableExpression. GROUPING isn't a window function, so it ignores the window.
func (g *Grouping) WithWindow(ctx *sql.Context, window *sql.WindowDefinition) sql.WindowAdaptableExpression {
	return g
}

// Window implements sql.WindowAdaptableExpression.
func (g *Grouping) Window() *sql.WindowDefinition {
	return nil
}

// NewBuffer implements sql.Aggregation. The buffer is only a placeholder: the GROUP BY ... WITH ROLLUP iterator
// computes GROUPING's value from GroupByIndexes, and there's no value without ROLLUP.
func (g *Grouping) NewBuffer(ctx *sql.Context) (sql.AggregationBuffer, error) {
	return groupingBuffer{}, nil
}

// NewWindowFunction implements sql.WindowAdaptableExpression.
func (g *Grouping) NewWindowFunction(ctx *sql.Context) (sql.WindowFunction, error) {
	return nil, sql.ErrInvalidGroupFuncUse.New()
}

// Eval implements sql.Expression.
func (g *Grouping) Eval(ctx *sql.Context, row sql.Row) (interface{}, error) {
	return nil, ErrEvalUnsupportedOnAggregation.New("Grouping")
}

type groupingBuffer struct{}

func (groupingBuffer) Update(ctx *sql.Context, row sql.Row) error {
	return nil
}

func (groupingBuffer) Eval(ctx *sql.Context) (interface{}, error) {
	return nil, sql.ErrInvalidGroupFuncUse.New()
}

func (groupingBuffer) Dispose(ctx *sql.Context) {}

// RollupGroupItem is a GROUP BY expression of a GROUP BY ... WITH ROLLUP, as the select list, HAVING and ORDER BY see
// it: its value is the GROUP BY expression's value for the group, except in super-aggregate rows that roll the
// expression up, where it's NULL. The planner replaces the occurrences of GROUP BY expressions in those clauses with
// references to RollupGroupItems, as MySQL does, so that an expression that contains a kept GROUP BY expression, such
// as a + 1 for GROUP BY a, a + 1, can still be NULL. The GROUP BY ... WITH ROLLUP iterator computes its value.
type RollupGroupItem struct {
	Child sql.Expression
	// Index is the index of the GROUP BY expression.
	Index int
	id    sql.ColumnId
}

var _ sql.Aggregation = (*RollupGroupItem)(nil)
var _ sql.CollationCoercible = (*RollupGroupItem)(nil)

// NewRollupGroupItem returns the RollupGroupItem of |child|, the GROUP BY expression at |index|.
func NewRollupGroupItem(child sql.Expression, index int) *RollupGroupItem {
	return &RollupGroupItem{Child: child, Index: index}
}

// Value returns the item's value in a row whose first |len(prefix)| GROUP BY expressions are kept, and have the
// values |prefix|.
func (r *RollupGroupItem) Value(prefix sql.Row) interface{} {
	if r.Index < len(prefix) {
		return prefix[r.Index]
	}
	return nil
}

// Id implements sql.IdExpression.
func (r *RollupGroupItem) Id() sql.ColumnId {
	return r.id
}

// WithId implements sql.IdExpression.
func (r *RollupGroupItem) WithId(id sql.ColumnId) sql.IdExpression {
	ret := *r
	ret.id = id
	return &ret
}

// Resolved implements sql.Expression.
func (r *RollupGroupItem) Resolved() bool {
	return r.Child.Resolved()
}

// String implements sql.Expression. The item has the name of its GROUP BY expression, which is how the planner names
// the references to it.
func (r *RollupGroupItem) String() string {
	return r.Child.String()
}

// DebugString implements sql.DebugStringer.
func (r *RollupGroupItem) DebugString(ctx *sql.Context) string {
	return fmt.Sprintf("rollup_group_item(%d, %s)", r.Index, sql.DebugString(ctx, r.Child))
}

// Type implements sql.Expression.
func (r *RollupGroupItem) Type(ctx *sql.Context) sql.Type {
	return r.Child.Type(ctx)
}

// CollationCoercibility implements sql.CollationCoercible.
func (r *RollupGroupItem) CollationCoercibility(ctx *sql.Context) (collation sql.CollationID, coercibility byte) {
	return sql.GetCoercibility(ctx, r.Child)
}

// IsNullable implements sql.Expression. The item is NULL in the rows that roll it up.
func (r *RollupGroupItem) IsNullable(ctx *sql.Context) bool {
	return true
}

// Children implements sql.Expression.
func (r *RollupGroupItem) Children() []sql.Expression {
	return []sql.Expression{r.Child}
}

// WithChildren implements sql.Expression.
func (r *RollupGroupItem) WithChildren(ctx *sql.Context, children ...sql.Expression) (sql.Expression, error) {
	if len(children) != 1 {
		return nil, sql.ErrInvalidChildrenNumber.New(r, len(children), 1)
	}
	nr := *r
	nr.Child = children[0]
	return &nr, nil
}

// WithWindow implements sql.WindowAdaptableExpression. The item isn't a window function, so it ignores the window.
func (r *RollupGroupItem) WithWindow(ctx *sql.Context, window *sql.WindowDefinition) sql.WindowAdaptableExpression {
	return r
}

// Window implements sql.WindowAdaptableExpression.
func (r *RollupGroupItem) Window() *sql.WindowDefinition {
	return nil
}

// NewBuffer implements sql.Aggregation. The buffer is only a placeholder: the GROUP BY ... WITH ROLLUP iterator
// computes the item's value.
func (r *RollupGroupItem) NewBuffer(ctx *sql.Context) (sql.AggregationBuffer, error) {
	return groupingBuffer{}, nil
}

// NewWindowFunction implements sql.WindowAdaptableExpression.
func (r *RollupGroupItem) NewWindowFunction(ctx *sql.Context) (sql.WindowFunction, error) {
	return nil, sql.ErrInvalidGroupFuncUse.New()
}

// Eval implements sql.Expression.
func (r *RollupGroupItem) Eval(ctx *sql.Context, row sql.Row) (interface{}, error) {
	return nil, ErrEvalUnsupportedOnAggregation.New("RollupGroupItem")
}
