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
	"fmt"

	"github.com/dolthub/vitess/go/mysql"

	"github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/plan"
)

const (
	// erSpAlreadyExists is MySQL's error 1304, which is a note for CREATE FUNCTION IF NOT EXISTS.
	erSpAlreadyExists = 1304
	// erNativeFctNameCollision is MySQL's note 1585, for a stored function with the name of a built-in function.
	erNativeFctNameCollision = 1585
)

func (b *BaseBuilder) buildCreateFunction(ctx *sql.Context, n *plan.CreateFunction, row sql.Row) (sql.RowIter, error) {
	db, ok := n.Db.(sql.StoredFunctionDatabase)
	if !ok {
		return nil, sql.ErrStoredFunctionsNotSupported.New(n.Db.Name())
	}
	name := n.StoredFunctionDetails.Name
	_, exists, err := db.GetStoredFunction(ctx, name)
	if err != nil {
		return nil, err
	}
	if exists {
		if !n.IfNotExists {
			return nil, sql.ErrStoredFunctionAlreadyExists.New(name)
		}
		ctx.Session.Warn(&sql.Warning{
			Level:   "Note",
			Code:    erSpAlreadyExists,
			Message: sql.ErrStoredFunctionAlreadyExists.New(name).Error(),
		})
		return rowIterWithOkResultWithZeroRowsAffected(), nil
	}
	if err = db.SaveStoredFunction(ctx, n.StoredFunctionDetails); err != nil {
		return nil, err
	}
	if n.NativeName {
		ctx.Session.Warn(&sql.Warning{
			Level:   "Note",
			Code:    erNativeFctNameCollision,
			Message: fmt.Sprintf("This function '%s' has the same name as a native function", name),
		})
	}
	return rowIterWithOkResultWithZeroRowsAffected(), nil
}

func (b *BaseBuilder) buildDropFunction(ctx *sql.Context, n *plan.DropFunction, row sql.Row) (sql.RowIter, error) {
	qualifiedName := n.Db.Name() + "." + n.FunctionName
	db, ok := n.Db.(sql.StoredFunctionDatabase)
	exists := false
	if ok {
		var err error
		if _, exists, err = db.GetStoredFunction(ctx, n.FunctionName); err != nil {
			return nil, err
		}
	}
	if !exists {
		if !n.IfExists {
			return nil, sql.ErrStoredFunctionDoesNotExist.New(qualifiedName)
		}
		ctx.Session.Warn(&sql.Warning{
			Level:   "Note",
			Code:    mysql.ERSPDoesNotExist,
			Message: sql.ErrStoredFunctionDoesNotExist.New(qualifiedName).Error(),
		})
		return rowIterWithOkResultWithZeroRowsAffected(), nil
	}
	if err := db.DropStoredFunction(ctx, n.FunctionName); err != nil {
		return nil, err
	}
	return rowIterWithOkResultWithZeroRowsAffected(), nil
}

func (b *BaseBuilder) buildShowCreateFunction(ctx *sql.Context, n *plan.ShowCreateFunction, row sql.Row) (sql.RowIter, error) {
	var sfd sql.StoredFunctionDetails
	exists := false
	if db, ok := n.Db.(sql.StoredFunctionDatabase); ok {
		var err error
		if sfd, exists, err = db.GetStoredFunction(ctx, n.FunctionName); err != nil {
			return nil, err
		}
	}
	if !exists {
		return nil, sql.ErrStoredFunctionDoesNotExist.New(n.FunctionName)
	}

	characterSetClient, err := ctx.GetSessionVariable(ctx, "character_set_client")
	if err != nil {
		return nil, err
	}
	collationConnection, err := ctx.GetSessionVariable(ctx, "collation_connection")
	if err != nil {
		return nil, err
	}
	return sql.RowsToRowIter(sql.Row{
		sfd.Name,
		sfd.SqlMode,
		sfd.CreateStatement,
		characterSetClient,
		collationConnection,
		plan.GetDatabaseCollation(ctx, n.Db).Name(),
	}), nil
}
