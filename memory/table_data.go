// Copyright 2023 Dolthub, Inc.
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
	"fmt"
	"strconv"
	"strings"

	"github.com/cespare/xxhash/v2"

	"github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/expression"
	"github.com/dolthub/go-mysql-server/sql/hash"
	"github.com/dolthub/go-mysql-server/sql/transform"
	"github.com/dolthub/go-mysql-server/sql/types"
)

// TableData encapsulates all schema and data for a table's schema and rows. Other aspects of a table can change
// freely as needed for different views on a table (column projections, index lookups, filters, etc.) but the
// storage of underlying data lives here.
type TableData struct {
	indexes map[string]sql.Index
	fkColl  *ForeignKeyCollection
	// rows holds the table's rows in primary key order (see ordered_storage.go).
	rows *orderedTree
	// partCounts holds the number of rows in each partition, indexed like partitionKeys.
	partCounts []int
	// indexStorage holds an ordered tree for each secondary index, keyed by lowercase index ID.
	indexStorage            map[indexName]*orderedTree
	fullTextConfigTableName string
	tableName               string
	comment                 string
	dbName                  string
	schema                  sql.PrimaryKeySchema
	checks                  []sql.CheckDefinition
	partitionKeys           [][]byte
	autoColIdx              int
	autoIncVal              uint64
	targetRowSize           uint64
	collation               sql.CollationID
}

type indexName string

// Table returns a table with this data
func (td TableData) Table(database *BaseDatabase) *Table {
	return &Table{
		db:   database,
		name: td.tableName,
		data: &td,
	}
}

func (td TableData) copy() *TableData {
	sch := td.schema.Schema.Copy()
	pkSch := sql.NewPrimaryKeySchema(sch, td.schema.PkOrdinals...)
	td.schema = pkSch

	keys := make([][]byte, len(td.partitionKeys))
	for i := range td.partitionKeys {
		keys[i] = make([]byte, len(td.partitionKeys[i]))
		copy(keys[i], td.partitionKeys[i])
	}
	td.partitionKeys = keys
	td.cloneStorage()

	if td.checks != nil {
		checks := make([]sql.CheckDefinition, len(td.checks))
		copy(checks, td.checks)
		td.checks = checks
	}

	return &td
}

// partition returns the partition for the row given. Uses the primary key columns if they exist, or all columns
// otherwise
func (td TableData) partition(ctx *sql.Context, row sql.Row) (int, error) {
	var keyColumns []int
	if len(td.schema.PkOrdinals) > 0 {
		keyColumns = td.schema.PkOrdinals
	} else {
		keyColumns = make([]int, len(td.schema.Schema))
		for i := range keyColumns {
			keyColumns[i] = i
		}
	}

	hash := xxhash.New()
	var err error
	for i := range keyColumns {
		v := row[keyColumns[i]]
		if i > 0 {
			// separate each column with a null byte
			if _, err = hash.Write([]byte{0}); err != nil {
				return 0, err
			}
		}

		t, isStringType := td.schema.Schema[keyColumns[i]].Type.(sql.StringType)
		if isStringType && v != nil {
			v, _, err = types.ConvertToString(ctx, v, t, nil)
			if err == nil {
				err = t.Collation().WriteWeightString(hash, v.(string))
			}
		} else {
			_, err = fmt.Fprintf(hash, "%v", v)
		}
		if err != nil {
			return 0, err
		}
	}

	sum64 := hash.Sum64()
	return int(sum64 % uint64(len(td.partitionKeys))), nil
}

func (td *TableData) truncate(ctx *sql.Context, schema sql.PrimaryKeySchema, renames ...sql.ColumnRename) *TableData {
	var keys [][]byte
	numParts := len(td.partitionKeys)

	for i := 0; i < numParts; i++ {
		keys = append(keys, []byte(strconv.Itoa(i)))
	}

	td.partitionKeys = keys
	td.schema = schema

	td.indexes = rewriteIndexes(ctx, td.indexes, schema, renames...)
	td.initStorage()

	td.autoIncVal = 0
	if schema.HasAutoIncrement() {
		td.autoIncVal = 1
	}
	for i, col := range schema.Schema {
		if col.AutoIncrement {
			td.autoColIdx = i
			break
		}
	}

	return td
}

// rewriteIndexes returns a new set of indexes appropriate for the new schema provided. Index expressions are adjusted
// as necessary, and any indexes for columns that no longer exist are removed from the set.
func rewriteIndexes(ctx *sql.Context, indexes map[string]sql.Index, schema sql.PrimaryKeySchema, renames ...sql.ColumnRename) map[string]sql.Index {
	newIdxes := make(map[string]sql.Index)
	for name, idx := range indexes {
		newIdx := rewriteIndex(ctx, idx.(*Index), schema, renames...)
		if newIdx != nil {
			newIdxes[name] = newIdx
		}
	}
	return newIdxes
}

// rewriteIndex returns a new index appropriate for the new schema provided, or nil if no columns remain to be indexed
// in the schema
func rewriteIndex(ctx *sql.Context, idx *Index, schema sql.PrimaryKeySchema, renames ...sql.ColumnRename) *Index {
	var newExprs []sql.Expression
	for _, expr := range idx.Exprs {
		newE, _, _ := transform.Expr(ctx, expr, func(ctx *sql.Context, e sql.Expression) (sql.Expression, transform.TreeIdentity, error) {
			if gf, ok := e.(*expression.GetField); ok {
				for _, rename := range renames {
					if strings.EqualFold(gf.Name(), rename.Before) {
						gf = gf.WithName(rename.After)
						break
					}
				}

				newIdx := schema.IndexOfColName(gf.Name())
				if newIdx < 0 {
					return nil, transform.SameTree, nil
				}

				col := schema.Schema[newIdx]
				return expression.NewGetFieldWithTable(newIdx, int(gf.TableId()), col.Type, gf.Database(), gf.Table(), col.Name, col.Nullable), transform.NewTree, nil
			}

			return e, transform.SameTree, nil
		})
		if newE != nil {
			newExprs = append(newExprs, newE)
		}
	}

	if len(newExprs) == 0 {
		return nil
	}

	newIdx := *idx
	newIdx.Exprs = newExprs
	return &newIdx
}

func (td *TableData) columnIndexes(colNames []string) ([]int, error) {
	columns := make([]int, 0, len(colNames))

	for _, name := range colNames {
		i := td.schema.IndexOf(name, td.tableName)
		if i == -1 {
			return nil, errColumnNotFound.New(name)
		}

		columns = append(columns, i)
	}

	return columns, nil
}

// toStorageRow returns the given row normalized for storage, omitting virtual columns
func (td *TableData) toStorageRow(row sql.Row) sql.Row {
	if !td.schema.HasVirtualColumns() {
		return row
	}

	storageRow := make(sql.Row, len(td.schema.Schema))
	storageRowIdx := 0
	for i, col := range td.schema.Schema {
		if col.Virtual {
			continue
		}
		storageRow[storageRowIdx] = row[i]
		storageRowIdx++
	}

	return storageRow[:storageRowIdx]
}

func (td *TableData) numRows(ctx *sql.Context) (uint64, error) {
	return uint64(td.rows.len()), nil
}

// throws an error if any two or more rows share the same |cols| values.
func (td *TableData) errIfDuplicateEntryExist(ctx *sql.Context, cols []string, idxName string) error {
	columnMapping, err := td.columnIndexes(cols)

	// We currently skip validating duplicates on unique virtual columns.
	// Right now trying to validate them would just trigger a panic.
	// See https://github.com/dolthub/go-mysql-server/issues/2643
	for _, i := range columnMapping {
		if td.schema.Schema[i].Virtual {
			return nil
		}
	}

	if err != nil {
		return err
	}
	unique := make(map[uint64]struct{})
	for _, r := range td.storedRows() {
		row := r.row
		idxPrefixKey := projectOnRow(columnMapping, row)
		if hasNulls(idxPrefixKey) {
			continue
		}
		h, err := hash.HashOf(ctx, td.schema.Schema, idxPrefixKey)
		if err != nil {
			return err
		}
		if _, ok := unique[h]; ok {
			return sql.NewUniqueKeyErr(formatRow(row, columnMapping), false, nil)
		}
		unique[h] = struct{}{}
	}
	return nil
}

func hasNulls(row sql.Row) bool {
	for _, v := range row {
		if v == nil {
			return true
		}
	}
	return false
}

// getColumnOrdinal returns the index in the schema and column with the name given, if it exists, or -1, nil otherwise.
func (td *TableData) getColumnOrdinal(col string) (int, *sql.Column) {
	i := td.schema.IndexOf(col, td.tableName)
	if i == -1 {
		return -1, nil
	}

	return i, td.schema.Schema[i]
}

func (td *TableData) generateCheckName() string {
	i := 1
Top:
	for {
		name := fmt.Sprintf("%s_chk_%d", td.tableName, i)
		for _, check := range td.checks {
			if check.Name == name {
				i++
				continue Top
			}
		}
		return name
	}
}

// indexColsForTableEditor returns three parallel slices describing the unique
// indexes defined on this table, for use when constructing a tableEditor.
//
// The first return value is the column ordinals: for each unique index, a
// slice of 0-based positions of the indexed columns within the table schema.
//
// The second return value is the prefix lengths: for each unique index, a
// slice of per-column prefix lengths (uint16). A value of 0 means the full
// column value is indexed with no prefix truncation.
//
// The third return value is the index names: the lowercased ID of each unique
// index, in the same order as the first two slices.
//
// Indexes that are not unique, and indexes whose columns are absent from the
// current schema (which can occur during a table rewrite), are silently
// omitted from all three slices.
func (td *TableData) indexColsForTableEditor() ([][]int, [][]uint16, []string) {
	var uniqIdxCols [][]int
	var prefixLengths [][]uint16
	var idxNames []string
	for _, idx := range td.indexes {
		if !idx.IsUnique() {
			continue
		}
		var colNames []string
		expressions := idx.(*Index).Exprs
		for _, exp := range expressions {
			colNames = append(colNames, exp.(*expression.GetField).Name())
		}
		colIdxs, err := td.columnIndexes(colNames)
		if err != nil {
			// this means that the column names in this index aren't in the schema, which can happen in the case of a
			// table rewrite
			continue
		}
		uniqIdxCols = append(uniqIdxCols, colIdxs)
		prefixLengths = append(prefixLengths, idx.PrefixLengths())
		idxNames = append(idxNames, strings.ToLower(idx.ID()))
	}
	return uniqIdxCols, prefixLengths, idxNames
}

func (td TableData) virtualColIndexes() []int {
	var indexes []int
	for i, col := range td.schema.Schema {
		if col.Virtual {
			indexes = append(indexes, i)
		}
	}
	return indexes
}

// insertValueInRows adds a value for the new column at |colIdx|, its position in the schema, to every row. The schema
// must already include the column.
func insertValueInRows(ctx *sql.Context, data *TableData, colIdx int, colDefault *sql.ColumnDefaultValue) error {
	oldRows := data.storedRows()
	newRows := make([]*storedRow, len(oldRows))
	for i, r := range oldRows {
		row := r.row
		var newRow sql.Row
		newRow = append(newRow, row[:colIdx]...)
		newRow = append(newRow, nil)
		newRow = append(newRow, row[colIdx:]...)
		var err error
		if !data.schema.Schema[colIdx].Nullable && colDefault == nil {
			newRow[colIdx] = data.schema.Schema[colIdx].Type.Zero()
		} else {
			newRow[colIdx], err = colDefault.Eval(ctx, newRow)
			if err != nil {
				return err
			}
		}
		newRows[i] = &storedRow{row: newRow, part: r.part, seq: r.seq}
	}
	return data.rebuildStorage(newRows)
}
