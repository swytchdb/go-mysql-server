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

package memory

import (
	"bytes"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/google/btree"

	"github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/expression"
)

// Table rows and secondary indexes are kept in ordered trees. The primary tree orders rows by primary key (keyless
// tables: by partition, then insertion order), and each secondary index tree orders entries by the index's extended
// key (the index columns followed by any primary key columns not already in the index). Keys compare with each
// column type's Compare, so ordering follows the column's collation. Rows whose keys compare equal are ordered by
// insertion; row identity (for example, whether an insert replaces an existing primary key) is still decided by exact
// value equality, as before.
//
// Like the rest of this package, the trees assume a single writer. TableData.copy clones them in constant time; the
// clones share nodes and storedRows copy-on-write.

const orderedStorageDegree = 32

// storedRow is a row as held in table storage. A storedRow is never modified after it is inserted: an update replaces
// it. Index entries and cloned trees may therefore share it.
type storedRow struct {
	// row is the row as it was written, in schema layout, including the values of virtual columns, which secondary
	// indexes on virtual columns use. Readers see virtual columns as NULL (see TableData.readRow) or omitted (see
	// TableData.toStorageRow).
	row sql.Row
	// part is the index, in TableData.partitionKeys, of the partition the row belongs to.
	part int
	// seq orders rows whose keys compare equal. It is unique across all tables.
	seq uint64
}

var storedRowSeq atomic.Uint64

func newStoredRow(row sql.Row, part int) *storedRow {
	return &storedRow{row: row, part: part, seq: storedRowSeq.Add(1)}
}

// pivotBound positions a lookup pivot relative to the stored keys that share its (possibly shorter) key.
type pivotBound int8

const (
	// pivotBelow sorts before every stored key that has the pivot's key as a prefix.
	pivotBelow pivotBound = -1
	// pivotAbove sorts after every stored key that has the pivot's key as a prefix.
	pivotAbove pivotBound = 1
)

// orderedItem is an element of an ordered tree: a row in the primary tree, an entry in a secondary index, or a
// lookup pivot (row == nil).
type orderedItem struct {
	key   sql.Row
	row   *storedRow
	bound pivotBound
}

// aboveNullValue is a pivot key value that sorts after NULL and before every non-NULL value.
type aboveNullValue struct{}

var aboveNull = aboveNullValue{}

var compareContext = sync.OnceValue(func() *sql.Context { return sql.NewEmptyContext() })

// keyOrder compares keys column by column.
type keyOrder struct {
	types  []sql.Type
	orders []sql.IndexColumnOrder
	// partitioned orders by partition before key; used for keyless tables, which have no key.
	partitioned bool
	// compared is the number of leading key columns that determine order; rows equal on them are ordered by
	// insertion. Zero means all key columns.
	compared int
}

func (o keyOrder) columnOrder(i int) sql.IndexColumnOrder {
	if i < len(o.orders) {
		return o.orders[i]
	}
	return sql.IndexColumnOrder{}
}

// compareValues compares two values of key column |i|. NULLs sort first unless the column stores them last;
// descending columns reverse the order of non-NULL values. A Compare error panics, as sorting did before.
func (o keyOrder) compareValues(i int, a, b any) int {
	_, aAboveNull := a.(aboveNullValue)
	_, bAboveNull := b.(aboveNullValue)
	if aAboveNull || bAboveNull {
		switch {
		case aAboveNull && bAboveNull:
			return 0
		case aAboveNull:
			if b == nil {
				return 1
			}
			return -1
		default:
			if a == nil {
				return -1
			}
			return 1
		}
	}

	ord := o.columnOrder(i)
	if a == nil || b == nil {
		switch {
		case a == nil && b == nil:
			return 0
		case a == nil:
			if ord.NullsLast {
				return 1
			}
			return -1
		default:
			if ord.NullsLast {
				return -1
			}
			return 1
		}
	}

	c, err := o.types[i].Compare(compareContext(), a, b)
	if err != nil {
		panic(err)
	}
	switch {
	case c < 0:
		c = -1
	case c > 0:
		c = 1
	}
	if ord.Descending {
		c = -c
	}
	return c
}

func (o keyOrder) compare(a, b *orderedItem) int {
	if o.partitioned && a.row != nil && b.row != nil {
		if a.row.part != b.row.part {
			if a.row.part < b.row.part {
				return -1
			}
			return 1
		}
	}
	n := len(a.key)
	if len(b.key) < n {
		n = len(b.key)
	}
	if o.compared > 0 && o.compared < n {
		n = o.compared
	}
	for i := 0; i < n; i++ {
		if c := o.compareValues(i, a.key[i], b.key[i]); c != 0 {
			return c
		}
	}
	if a.row == nil {
		return int(a.bound)
	}
	if b.row == nil {
		return -int(b.bound)
	}
	switch {
	case a.row.seq < b.row.seq:
		return -1
	case a.row.seq > b.row.seq:
		return 1
	}
	return 0
}

func (o keyOrder) less(a, b *orderedItem) bool {
	return o.compare(a, b) < 0
}

// orderedTree is a btree with the order it was built with. The btree is created on first insert, so that tables
// without rows hold no btree (which, holding a func, never compares equal with reflect.DeepEqual).
type orderedTree struct {
	order keyOrder
	tree  *btree.BTreeG[*orderedItem]
	// cloneMu serializes clones: btree.Clone modifies the tree it clones, and sessions may copy the same table data
	// concurrently.
	cloneMu sync.Mutex
}

func newOrderedTree(order keyOrder) *orderedTree {
	return &orderedTree{order: order}
}

func (t *orderedTree) clone() *orderedTree {
	t.cloneMu.Lock()
	defer t.cloneMu.Unlock()
	if t.tree == nil {
		return &orderedTree{order: t.order}
	}
	return &orderedTree{order: t.order, tree: t.tree.Clone()}
}

func (t *orderedTree) len() int {
	if t.tree == nil {
		return 0
	}
	return t.tree.Len()
}

func (t *orderedTree) insert(item *orderedItem) {
	if t.tree == nil {
		t.tree = btree.NewG[*orderedItem](orderedStorageDegree, t.order.less)
	}
	t.tree.ReplaceOrInsert(item)
}

func (t *orderedTree) delete(item *orderedItem) (*orderedItem, bool) {
	if t.tree == nil {
		return nil, false
	}
	return t.tree.Delete(item)
}

func (t *orderedTree) ascend(f func(*orderedItem) bool) {
	if t.tree != nil {
		t.tree.Ascend(f)
	}
}

// ascendRange calls |f| for items in [lo, hi), in order, until |f| returns false.
func (t *orderedTree) ascendRange(lo, hi *orderedItem, f func(*orderedItem) bool) {
	if t.tree != nil {
		t.tree.AscendRange(lo, hi, f)
	}
}

// equalRun calls |f| for each item whose key compares equal to |key|, in order, until |f| returns false.
func (t *orderedTree) equalRun(key sql.Row, f func(*orderedItem) bool) {
	lo := &orderedItem{key: key, bound: pivotBelow}
	hi := &orderedItem{key: key, bound: pivotAbove}
	t.ascendRange(lo, hi, f)
}

// primaryOrder returns the order of the primary row tree for |td|'s schema.
func (td *TableData) primaryOrder() keyOrder {
	if len(td.schema.PkOrdinals) == 0 {
		return keyOrder{partitioned: true}
	}
	types := make([]sql.Type, len(td.schema.PkOrdinals))
	for i, ord := range td.schema.PkOrdinals {
		types[i] = td.schema.Schema[ord].Type
	}
	return keyOrder{types: types}
}

// primaryKey returns the primary key of |row|, which is in full (not storage) layout.
func (td *TableData) primaryKey(row sql.Row) sql.Row {
	key := make(sql.Row, len(td.schema.PkOrdinals))
	for i, ord := range td.schema.PkOrdinals {
		key[i] = row[ord]
	}
	return key
}

// readRow returns |r| as readers see it: in schema layout, with NULL for virtual columns.
func (td *TableData) readRow(r *storedRow) sql.Row {
	if !td.schema.HasVirtualColumns() {
		return r.row
	}
	return normalizeRowForRead(td.toStorageRow(r.row), len(td.schema.Schema), td.virtualColIndexes())
}

// storageRow returns |r| in storage layout: virtual columns omitted.
func (td *TableData) storageRow(r *storedRow) sql.Row {
	return td.toStorageRow(r.row)
}

// indexOrder returns the order of the secondary index tree for |idx|. Entries hold the values of the index's extended
// expressions (the index columns, then primary key columns not among them), so lookups can filter on all of them, but
// are ordered by the index columns only, then by insertion.
func (td *TableData) indexOrder(idx *Index) keyOrder {
	exprs := td.indexKeyExprs(idx)
	types := make([]sql.Type, len(exprs))
	for i, e := range exprs {
		types[i] = e.Type(compareContext())
	}
	return keyOrder{types: types, orders: idx.ColOrders, compared: len(idx.Exprs)}
}

// indexKeyExprs returns the expressions whose values make up an entry of |idx|: Index.ExtendedExprs, computed with
// this table's schema rather than the schema of the table the index was created from.
func (td *TableData) indexKeyExprs(idx *Index) []sql.Expression {
	exprs := make([]sql.Expression, 0, len(idx.Exprs)+len(td.schema.PkOrdinals))
	found := make(map[string]struct{}, len(idx.Exprs))
	for _, e := range idx.Exprs {
		found[strings.ToLower(e.(*expression.GetField).Name())] = struct{}{}
		exprs = append(exprs, e)
	}
	for _, ord := range td.schema.PkOrdinals {
		col := td.schema.Schema[ord]
		if _, ok := found[strings.ToLower(col.Name)]; !ok {
			exprs = append(exprs, expression.NewGetFieldWithTable(ord, 0, col.Type, idx.DB, td.tableName, col.Name, col.Nullable))
		}
	}
	return exprs
}

// indexKey returns the entry of |idx| for |row|, which is in schema layout.
func (td *TableData) indexKey(idx *Index, row sql.Row) (sql.Row, error) {
	exprs := td.indexKeyExprs(idx)
	key := make(sql.Row, len(exprs))
	for i, expr := range exprs {
		var err error
		key[i], err = expr.Eval(nil, row)
		if err != nil {
			return nil, err
		}
	}
	return key, nil
}

func storageIndexName(idx *Index) indexName {
	return indexName(strings.ToLower(idx.ID()))
}

// initStorage resets |td| to hold no rows, for its current schema and partitions.
func (td *TableData) initStorage() {
	td.rows = newOrderedTree(td.primaryOrder())
	td.partCounts = make([]int, len(td.partitionKeys))
	td.indexStorage = make(map[indexName]*orderedTree)
}

// cloneStorage gives |td| its own copy-on-write copies of the storage it shares with the TableData it was copied from.
func (td *TableData) cloneStorage() {
	td.rows = td.rows.clone()
	counts := make([]int, len(td.partCounts))
	copy(counts, td.partCounts)
	td.partCounts = counts
	indexStorage := make(map[indexName]*orderedTree, len(td.indexStorage))
	for k, v := range td.indexStorage {
		indexStorage[k] = v.clone()
	}
	td.indexStorage = indexStorage
}

// storedRows returns all rows in primary order.
func (td *TableData) storedRows() []*storedRow {
	rows := make([]*storedRow, 0, td.rows.len())
	td.rows.ascend(func(item *orderedItem) bool {
		rows = append(rows, item.row)
		return true
	})
	return rows
}

// rebuildStorage replaces the contents of |td| with |rows|, keeping each row's partition and its position among equal
// keys. Used after the schema or rows change in place.
func (td *TableData) rebuildStorage(rows []*storedRow) error {
	td.initStorage()
	for _, r := range rows {
		if err := td.insertStoredRow(r); err != nil {
			return err
		}
	}
	return nil
}

// insertStoredRow adds |r| to the primary tree and all secondary indexes.
func (td *TableData) insertStoredRow(r *storedRow) error {
	var key sql.Row
	if len(td.schema.PkOrdinals) > 0 {
		key = td.primaryKey(r.row)
	}
	td.rows.insert(&orderedItem{key: key, row: r})
	td.partCounts[r.part]++
	return td.addToIndexes(r)
}

// deleteStoredRow removes |item|, an item of the primary tree, and its index entries.
func (td *TableData) deleteStoredRow(item *orderedItem) error {
	if _, ok := td.rows.delete(item); !ok {
		return nil
	}
	td.partCounts[item.row.part]--
	return td.removeFromIndexes(item.row)
}

func (td *TableData) indexTree(idx *Index) *orderedTree {
	name := storageIndexName(idx)
	t, ok := td.indexStorage[name]
	if !ok {
		t = newOrderedTree(td.indexOrder(idx))
		td.indexStorage[name] = t
	}
	return t
}

// addToIndexes adds index entries for |r|.
func (td *TableData) addToIndexes(r *storedRow) error {
	for _, idx := range td.indexes {
		memIdx := idx.(*Index)
		if memIdx.Name == "PRIMARY" {
			continue
		}
		key, err := td.indexKey(memIdx, r.row)
		if err != nil {
			return err
		}
		td.indexTree(memIdx).insert(&orderedItem{key: key, row: r})
	}
	return nil
}

// removeFromIndexes removes the index entries for |r|.
func (td *TableData) removeFromIndexes(r *storedRow) error {
	for _, idx := range td.indexes {
		memIdx := idx.(*Index)
		if memIdx.Name == "PRIMARY" {
			continue
		}
		t, ok := td.indexStorage[storageIndexName(memIdx)]
		if !ok {
			continue
		}
		key, err := td.indexKey(memIdx, r.row)
		if err != nil {
			return err
		}
		t.delete(&orderedItem{key: key, row: r})
	}
	return nil
}

// findPrimary returns the primary tree item whose key is identical to |key|, if any.
func (td *TableData) findPrimary(key sql.Row) (*orderedItem, bool) {
	var found *orderedItem
	keySchema := td.primaryKeySchema()
	ords := identityOrdinals(len(key))
	td.rows.equalRun(key, func(item *orderedItem) bool {
		if columnsMatch(ords, nil, item.key, key, keySchema) {
			found = item
			return false
		}
		return true
	})
	return found, found != nil
}

func (td *TableData) primaryKeySchema() sql.Schema {
	sch := make(sql.Schema, len(td.schema.PkOrdinals))
	for i, ord := range td.schema.PkOrdinals {
		sch[i] = td.schema.Schema[ord]
	}
	return sch
}

func identityOrdinals(n int) []int {
	ords := make([]int, n)
	for i := range ords {
		ords[i] = i
	}
	return ords
}

func (td *TableData) partitionIndex(key []byte) (int, bool) {
	for i, k := range td.partitionKeys {
		if bytes.Equal(k, key) {
			return i, true
		}
	}
	return 0, false
}

// partitionRows returns the rows, in storage layout, of the partition at index |p|. Partitions are consecutive runs
// of the table in primary order, sized by the number of rows assigned to each partition.
func (td *TableData) partitionRows(p int) []sql.Row {
	offset := 0
	for i := 0; i < p; i++ {
		offset += td.partCounts[i]
	}
	n := td.partCounts[p]
	rows := make([]sql.Row, 0, n)
	if n == 0 {
		return rows
	}
	i := 0
	td.rows.ascend(func(item *orderedItem) bool {
		if i >= offset {
			rows = append(rows, td.storageRow(item.row))
		}
		i++
		return len(rows) < n
	})
	return rows
}

// scanRanges returns the items of |t| that may satisfy |ranges|, in tree order (reversed if |reverse|), each at most
// once. Only the leading |narrowable| key columns are used to bound the scan, so callers must still filter the
// returned items by the ranges.
func scanRanges(t *orderedTree, ranges sql.MySQLRangeCollection, narrowable int, reverse bool) []*orderedItem {
	var items []*orderedItem
	if len(ranges) == 1 {
		if lo, hi, ok := rangeWindow(t.order, ranges[0], narrowable); ok {
			t.ascendRange(lo, hi, func(item *orderedItem) bool {
				items = append(items, item)
				return true
			})
		}
	} else {
		seen := make(map[*storedRow]struct{})
		for _, rang := range ranges {
			lo, hi, ok := rangeWindow(t.order, rang, narrowable)
			if !ok {
				continue
			}
			t.ascendRange(lo, hi, func(item *orderedItem) bool {
				if _, dup := seen[item.row]; !dup {
					seen[item.row] = struct{}{}
					items = append(items, item)
				}
				return true
			})
		}
		sort.Slice(items, func(i, j int) bool { return t.order.less(items[i], items[j]) })
	}
	if reverse {
		for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
			items[i], items[j] = items[j], items[i]
		}
	}
	return items
}

// rangeWindow returns pivots bounding the items of a tree with order |order| that may satisfy |rang|: leading key
// columns restricted to a single value fix a prefix, and the next column's bounds narrow it further if that column is
// ascending with NULLs first. It returns false if no item can satisfy |rang|.
func rangeWindow(order keyOrder, rang sql.MySQLRange, narrowable int) (lo, hi *orderedItem, ok bool) {
	var prefix sql.Row
	i := 0
	for ; i < len(rang) && i < narrowable; i++ {
		rce := rang[i]
		if rce.Type() == sql.RangeType_Empty {
			return nil, nil, false
		}
		v, isPoint := pointValue(order, i, rce)
		if !isPoint {
			break
		}
		prefix = append(prefix, v)
	}

	lo = &orderedItem{key: prefix, bound: pivotBelow}
	hi = &orderedItem{key: append(sql.Row{}, prefix...), bound: pivotAbove}
	if i >= len(rang) || i >= narrowable {
		return lo, hi, true
	}
	if ord := order.columnOrder(i); ord.Descending || ord.NullsLast {
		return lo, hi, true
	}

	rce := rang[i]
	for _, cut := range []sql.MySQLRangeCut{rce.LowerBound, rce.UpperBound} {
		if sql.MySQLRangeCutIsBinding(cut) && !order.comparable(i, sql.GetMySQLRangeCutKey(cut)) {
			return lo, hi, true
		}
	}
	switch b := rce.LowerBound.(type) {
	case sql.BelowNull:
	case sql.AboveNull:
		lo = &orderedItem{key: append(append(sql.Row{}, prefix...), aboveNull), bound: pivotBelow}
	case sql.Below:
		lo = &orderedItem{key: append(append(sql.Row{}, prefix...), b.Key), bound: pivotBelow}
	case sql.Above:
		lo = &orderedItem{key: append(append(sql.Row{}, prefix...), b.Key), bound: pivotAbove}
	case sql.AboveAll:
		return nil, nil, false
	default:
		return lo, hi, true
	}
	switch b := rce.UpperBound.(type) {
	case sql.AboveAll:
	case sql.AboveNull:
		hi = &orderedItem{key: append(append(sql.Row{}, prefix...), aboveNull), bound: pivotBelow}
	case sql.Above:
		hi = &orderedItem{key: append(append(sql.Row{}, prefix...), b.Key), bound: pivotAbove}
	case sql.Below:
		hi = &orderedItem{key: append(append(sql.Row{}, prefix...), b.Key), bound: pivotBelow}
	case sql.BelowNull:
		return nil, nil, false
	}
	return lo, hi, true
}

// pointValue returns the single value |rce| admits for key column |i|, if it admits exactly one (including NULL).
func pointValue(order keyOrder, i int, rce sql.MySQLRangeColumnExpr) (any, bool) {
	if rce.Type() == sql.RangeType_EqualNull {
		return nil, true
	}
	lower, ok := rce.LowerBound.(sql.Below)
	if !ok {
		return nil, false
	}
	upper, ok := rce.UpperBound.(sql.Above)
	if !ok {
		return nil, false
	}
	if !order.comparable(i, lower.Key) || !order.comparable(i, upper.Key) {
		return nil, false
	}
	if order.compareValues(i, lower.Key, upper.Key) != 0 {
		return nil, false
	}
	return lower.Key, true
}

// comparable returns whether |v| can be compared with values of key column |i|. A range bound need not be a value of
// the column's type (for example, a longer string probing a BINARY(3) key); such a bound cannot narrow a scan.
func (o keyOrder) comparable(i int, v any) bool {
	if v == nil {
		return true
	}
	_, err := o.types[i].Compare(compareContext(), v, v)
	return err == nil
}

// narrowableColumns returns how many leading columns of |idx| may bound a scan: columns stored with a prefix length
// compare differently from their full values, so the scan stops narrowing at the first of them.
func narrowableColumns(idx *Index) int {
	n := len(idx.Exprs)
	for i, l := range idx.PrefixLens {
		if l > 0 && i < n {
			return i
		}
	}
	return n
}

// candidatesByCols calls |f|, until it returns false, for each row that may have the same |cols| values as |value|.
// Values in columns with a prefix length compare by prefix, so they cannot narrow the search; callers must still
// check each candidate.
func (td *TableData) candidatesByCols(value sql.Row, cols []int, prefixLengths []uint16, f func(*storedRow) bool) {
	narrowable := len(cols)
	for i, l := range prefixLengths {
		if l > 0 && i < narrowable {
			narrowable = i
		}
	}
	key := make(sql.Row, narrowable)
	for i := range key {
		key[i] = value[cols[i]]
	}

	if narrowable > 0 && len(td.schema.PkOrdinals) >= narrowable && intsEqual(td.schema.PkOrdinals[:narrowable], cols[:narrowable]) {
		td.rows.equalRun(key, func(item *orderedItem) bool { return f(item.row) })
		return
	}
	if narrowable > 0 {
		for name, t := range td.indexStorage {
			idx, ok := td.indexes[string(name)].(*Index)
			if !ok || !indexLeadsWith(idx, cols[:narrowable]) {
				continue
			}
			t.equalRun(key, func(item *orderedItem) bool { return f(item.row) })
			return
		}
	}
	td.rows.ascend(func(item *orderedItem) bool { return f(item.row) })
}

// indexLeadsWith returns whether the leading expressions of |idx| are the columns |cols|, in order, without prefix
// lengths.
func indexLeadsWith(idx *Index, cols []int) bool {
	if len(idx.Exprs) < len(cols) {
		return false
	}
	for i, col := range cols {
		gf, ok := idx.Exprs[i].(*expression.GetField)
		if !ok || gf.Index() != col {
			return false
		}
		if i < len(idx.PrefixLens) && idx.PrefixLens[i] > 0 {
			return false
		}
	}
	return true
}

func intsEqual(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
