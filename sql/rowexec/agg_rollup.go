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

package rowexec

import (
	"io"
	"sort"

	"github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/expression"
	"github.com/dolthub/go-mysql-server/sql/expression/function/aggregation"
	"github.com/dolthub/go-mysql-server/sql/hash"
	"github.com/dolthub/go-mysql-server/sql/transform"
	"github.com/dolthub/go-mysql-server/sql/types"
)

// groupByRollupIter evaluates GROUP BY ... WITH ROLLUP. Besides a row for each group, it returns a super-aggregate
// row for each group of every shorter prefix of the GROUP BY expressions, down to a grand total for the empty
// prefix. In a super-aggregate row, the GROUP BY expressions after the prefix are rolled up: the columns they use are
// NULL, and GROUPING() reports them. Each row is aggregated over its own input rows, so aggregates such as
// COUNT(DISTINCT ...) are exact. Like MySQL, it returns the rows sorted by their GROUP BY values, NULL first, with
// each super-aggregate row after the rows it sums up, and returns no rows for no input.
type groupByRollupIter struct {
	selectedExprs []sql.Expression
	groupByExprs  []sql.Expression
	child         sql.RowIter

	// groups holds the groups of every prefix length, by key; ordered holds them in output order once computed.
	groups   map[uint64]*rollupGroup
	ordered  []*rollupGroup
	computed bool
	pos      int

	// nullDeps[p] holds the indexes of the selected columns that are NULL in a row whose first p GROUP BY expressions
	// are kept, because they're rolled up.
	nullDeps [][]int
	// groupingFuncs maps the index of each GROUPING() among the selected expressions to it.
	groupingFuncs map[int]*aggregation.Grouping
	// groupItems maps the index of each RollupGroupItem among the selected expressions to it.
	groupItems map[int]*aggregation.RollupGroupItem

	hashSch sql.Schema
	hashRow sql.Row
}

// rollupGroup is a group of one prefix of the GROUP BY expressions: their first len(prefix) values, and the
// aggregation buffers for the group's rows.
type rollupGroup struct {
	prefix  sql.Row
	buffers []sql.AggregationBuffer
}

func newGroupByRollupIter(ctx *sql.Context, selectedExprs, groupByExprs []sql.Expression, child sql.RowIter) *groupByRollupIter {
	n := len(groupByExprs)
	hashSch := make(sql.Schema, n+1)
	hashSch[0] = &sql.Column{Type: types.Int64}
	for i, e := range groupByExprs {
		hashSch[i+1] = &sql.Column{Type: e.Type(ctx)}
	}

	// The columns each GROUP BY expression uses, and the index of the first GROUP BY expression that is each column.
	groupByCols := make([]map[int]struct{}, n)
	columnGroupBy := make(map[int]int)
	for i, e := range groupByExprs {
		groupByCols[i] = make(map[int]struct{})
		transform.InspectExpr(ctx, e, func(ctx *sql.Context, e sql.Expression) bool {
			if gf, ok := e.(*expression.GetField); ok {
				groupByCols[i][rollupColumnKey(gf)] = struct{}{}
			}
			return false
		})
		if alias, ok := e.(*expression.Alias); ok {
			e = alias.Child
		}
		if gf, ok := e.(*expression.GetField); ok {
			if _, ok := columnGroupBy[rollupColumnKey(gf)]; !ok {
				columnGroupBy[rollupColumnKey(gf)] = i
			}
		}
	}
	nullDeps := make([][]int, n+1)
	for p := 0; p <= n; p++ {
		for j, e := range selectedExprs {
			gf, ok := e.(*expression.GetField)
			if !ok {
				continue
			}
			key := rollupColumnKey(gf)
			// As in MySQL, a column that is a GROUP BY expression is NULL when the first GROUP BY expression that is
			// the column is rolled up, even if a kept GROUP BY expression uses the column. The planner replaces the
			// other GROUP BY expressions in the select list with RollupGroupItems.
			if i, ok := columnGroupBy[key]; ok {
				if i >= p {
					nullDeps[p] = append(nullDeps[p], j)
				}
				continue
			}
			// Otherwise, it's NULL when only rolled-up GROUP BY expressions use it.
			kept, rolledUp := false, false
			for i := range groupByExprs {
				if _, ok := groupByCols[i][key]; ok {
					if i < p {
						kept = true
					} else {
						rolledUp = true
					}
				}
			}
			if rolledUp && !kept {
				nullDeps[p] = append(nullDeps[p], j)
			}
		}
	}

	groupingFuncs := make(map[int]*aggregation.Grouping)
	groupItems := make(map[int]*aggregation.RollupGroupItem)
	for j, e := range selectedExprs {
		switch e := e.(type) {
		case *aggregation.Grouping:
			groupingFuncs[j] = e
		case *aggregation.RollupGroupItem:
			groupItems[j] = e
		}
	}

	return &groupByRollupIter{
		selectedExprs: selectedExprs,
		groupByExprs:  groupByExprs,
		child:         child,
		groups:        make(map[uint64]*rollupGroup),
		nullDeps:      nullDeps,
		groupingFuncs: groupingFuncs,
		groupItems:    groupItems,
		hashSch:       hashSch,
		hashRow:       make(sql.Row, n+1),
	}
}

// rollupColumnKey identifies the column of the input row that |gf| reads.
func rollupColumnKey(gf *expression.GetField) int {
	return gf.Index()
}

func (i *groupByRollupIter) Next(ctx *sql.Context) (sql.Row, error) {
	if !i.computed {
		if err := i.compute(ctx); err != nil {
			return nil, err
		}
		i.computed = true
	}
	if i.pos >= len(i.ordered) {
		return nil, io.EOF
	}
	group := i.ordered[i.pos]
	i.pos++

	p := len(group.prefix)
	row := make(sql.Row, len(group.buffers))
	for j, b := range group.buffers {
		if g, ok := i.groupingFuncs[j]; ok {
			row[j] = g.Value(p)
			continue
		}
		if item, ok := i.groupItems[j]; ok {
			row[j] = item.Value(group.prefix)
			continue
		}
		v, err := b.Eval(ctx)
		if err != nil {
			return nil, err
		}
		row[j] = v
	}
	for _, j := range i.nullDeps[p] {
		row[j] = nil
	}
	return row, nil
}

// compute reads all the input rows into the groups of every prefix length, then sorts the groups.
func (i *groupByRollupIter) compute(ctx *sql.Context) error {
	n := len(i.groupByExprs)
	values := make(sql.Row, n)
	hashValues := make(sql.Row, n)
	for {
		row, err := i.child.Next(ctx)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		for k, e := range i.groupByExprs {
			v, err := e.Eval(ctx, row)
			if err != nil {
				return err
			}
			values[k] = v
			// As in groupByGroupingIter.groupingKey, serialize the values HashOf can't hash canonically.
			if extTyp, ok := e.Type(ctx).(sql.ExtendedType); ok && !hash.HashesCanonically(v) {
				serialized, err := extTyp.SerializeValue(ctx, v)
				if err != nil {
					return err
				}
				v = string(serialized)
			}
			hashValues[k] = v
		}

		for p := n; p >= 0; p-- {
			i.hashRow[0] = int64(p)
			copy(i.hashRow[1:], hashValues[:p])
			key, err := hash.HashOf(ctx, i.hashSch[:p+1], i.hashRow[:p+1])
			if err != nil {
				return err
			}
			group, ok := i.groups[key]
			if !ok {
				group = &rollupGroup{
					prefix:  append(sql.Row{}, values[:p]...),
					buffers: make([]sql.AggregationBuffer, len(i.selectedExprs)),
				}
				for j, e := range i.selectedExprs {
					group.buffers[j], err = newAggregationBuffer(ctx, e)
					if err != nil {
						return err
					}
				}
				i.groups[key] = group
				i.ordered = append(i.ordered, group)
			}
			if err := updateBuffers(ctx, group.buffers, row); err != nil {
				return err
			}
		}
	}

	var sortErr error
	sort.SliceStable(i.ordered, func(a, b int) bool {
		less, err := i.groupLess(ctx, i.ordered[a], i.ordered[b])
		if err != nil && sortErr == nil {
			sortErr = err
		}
		return less
	})
	return sortErr
}

// groupLess orders groups by their GROUP BY values, NULL first. A group comes before the super-aggregate groups that
// contain it, which have shorter prefixes.
func (i *groupByRollupIter) groupLess(ctx *sql.Context, a, b *rollupGroup) (bool, error) {
	common := len(a.prefix)
	if len(b.prefix) < common {
		common = len(b.prefix)
	}
	for k := 0; k < common; k++ {
		av, bv := a.prefix[k], b.prefix[k]
		if av == nil || bv == nil {
			if av == nil && bv == nil {
				continue
			}
			return av == nil, nil
		}
		cmp, err := i.groupByExprs[k].Type(ctx).Compare(ctx, av, bv)
		if err != nil {
			return false, err
		}
		if cmp != 0 {
			return cmp < 0, nil
		}
	}
	return len(a.prefix) > len(b.prefix), nil
}

func (i *groupByRollupIter) Close(ctx *sql.Context) error {
	i.Dispose(ctx)
	return i.child.Close(ctx)
}

func (i *groupByRollupIter) Dispose(ctx *sql.Context) {
	for _, group := range i.groups {
		for _, b := range group.buffers {
			b.Dispose(ctx)
		}
	}
	i.groups = nil
	i.ordered = nil
}
