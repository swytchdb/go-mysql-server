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

package planbuilder

import (
	"fmt"
	"strings"
	"time"

	ast "github.com/dolthub/vitess/go/vt/sqlparser"

	"github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/expression"
	"github.com/dolthub/go-mysql-server/sql/plan"
	"github.com/dolthub/go-mysql-server/sql/procedures"
	"github.com/dolthub/go-mysql-server/sql/types"
)

// buildCreateFunction builds CREATE FUNCTION. As for a procedure, the CREATE statement is stored, and the function's
// body is checked here, with MySQL's restrictions on what a function may do.
func (b *Builder) buildCreateFunction(inScope *scope, subQuery string, c *ast.DDL) (outScope *scope) {
	if b.qFlags.IsSet(sql.QFlagCreateEvent) || b.qFlags.IsSet(sql.QFlagCreateTrigger) || b.qFlags.IsSet(sql.QFlagCreateProcedure) {
		b.handleErr(fmt.Errorf("can't create a FUNCTION from within another stored routine"))
	}

	spec := c.FunctionSpec
	var db sql.Database
	if dbName := spec.FuncName.Qualifier.String(); dbName != "" {
		db = b.resolveDb(dbName)
	} else {
		db = b.currentDb()
	}
	name := strings.ToLower(spec.FuncName.Name.String())
	b.validateCreateFunction(inScope, db.Name(), name, spec)

	// A built-in function takes precedence over a stored function of the same name, unless the database is named.
	_, native := b.cat.Function(b.ctx, "", name)
	if !native {
		isAggregate, _ := IsAggregateFunc(b.ctx, name)
		isWindow, _ := IsWindowFunc(b.ctx, name)
		native = isAggregate || isWindow
	}

	now := time.Now()
	outScope = inScope.push()
	outScope.node = &plan.CreateFunction{
		Db: db,
		StoredFunctionDetails: sql.StoredFunctionDetails{
			Name:            name,
			CreateStatement: subQuery,
			CreatedAt:       now,
			ModifiedAt:      now,
			SqlMode:         sql.LoadSqlMode(b.ctx).String(),
		},
		IfNotExists: c.IfNotExists,
		NativeName:  native,
	}
	return outScope
}

// storedFunctionSignature returns the parameters and return type of a stored function.
func (b *Builder) storedFunctionSignature(spec *ast.FunctionSpec) ([]plan.StoredFunctionParam, sql.Type) {
	params := make([]plan.StoredFunctionParam, len(spec.Params))
	for i, param := range spec.Params {
		typ, err := types.ColumnTypeToType(&param.Type)
		if err != nil {
			b.handleErr(err)
		}
		params[i] = plan.StoredFunctionParam{Name: strings.ToLower(param.Name), Type: typ}
	}
	returnType, err := types.ColumnTypeToType(&spec.Returns)
	if err != nil {
		b.handleErr(err)
	}
	return params, returnType
}

// validateCreateFunction checks the parameters and body of a stored function, as MySQL does when one is created.
func (b *Builder) validateCreateFunction(inScope *scope, dbName, name string, spec *ast.FunctionSpec) {
	params, _ := b.storedFunctionSignature(spec)
	seen := make(map[string]struct{}, len(params))
	inScope.initProc()
	for _, param := range params {
		if _, ok := seen[param.Name]; ok {
			b.handleErr(sql.ErrDeclareVariableDuplicate.New(param.Name))
		}
		seen[param.Name] = struct{}{}
		inScope.proc.AddVar(b.ctx, expression.NewProcedureParam(param.Name, param.Type))
	}

	hasReturn := false
	var check func(stmt ast.Statement)
	checkAll := func(stmts ast.Statements) {
		for _, stmt := range stmts {
			check(stmt)
		}
	}
	check = func(stmt ast.Statement) {
		if err := procedures.SubStatementError(b.ctx, nil, stmt); err != nil {
			b.handleErr(err)
		}
		switch s := stmt.(type) {
		case *ast.Return:
			hasReturn = true
		case *ast.Select:
			if s.Into == nil {
				b.handleErr(sql.ErrStoredFunctionResultSet.New())
			}
		case *ast.SetOp, *ast.Show, *ast.Explain:
			b.handleErr(sql.ErrStoredFunctionResultSet.New())
		case *ast.Prepare, *ast.Execute, *ast.Deallocate:
			b.handleErr(sql.ErrDynamicSqlInStoredFunction.New())
		case *ast.BeginEndBlock:
			checkAll(s.Statements)
		case *ast.IfStatement:
			for _, cond := range s.Conditions {
				checkAll(cond.Statements)
			}
			checkAll(s.Else)
		case *ast.CaseStatement:
			for _, c := range s.Cases {
				checkAll(c.Statements)
			}
			checkAll(s.Else)
		case *ast.While:
			checkAll(s.Statements)
		case *ast.Repeat:
			checkAll(s.Statements)
		case *ast.Loop:
			checkAll(s.Statements)
		case *ast.Declare:
			if s.Handler != nil {
				check(s.Handler.Statement)
			}
		}
	}
	check(spec.Body)
	if !hasReturn {
		b.handleErr(sql.ErrStoredFunctionNoReturn.New(dbName + "." + name))
	}

	b.validatingFunction = true
	defer func() {
		b.validatingFunction = false
	}()
	b.validateStatement(inScope, spec.Body)
}

// buildStoredFunction returns a call of the stored function |name| in the database |dbName|, or nil if there is no
// such function.
func (b *Builder) buildStoredFunction(inScope *scope, dbName, name string, v *ast.FuncExpr) sql.Expression {
	if dbName == "" {
		return nil
	}
	db, err := b.cat.Database(b.ctx, dbName)
	if err != nil {
		return nil
	}
	sfdb, ok := db.(sql.StoredFunctionDatabase)
	if !ok {
		return nil
	}
	sfd, ok, err := sfdb.GetStoredFunction(b.ctx, name)
	if err != nil {
		b.handleErr(err)
	}
	if !ok {
		return nil
	}

	stmt, _, _, err := b.parser.ParseWithOptions(b.ctx, sfd.CreateStatement, ';', false, sql.NewSqlModeFromString(sfd.SqlMode).ParserOptions())
	if err != nil {
		b.handleErr(err)
	}
	ddl, ok := stmt.(*ast.DDL)
	if !ok || ddl.FunctionSpec == nil {
		b.handleErr(fmt.Errorf("invalid CREATE FUNCTION statement for function %s.%s: %s", db.Name(), sfd.Name, sfd.CreateStatement))
	}
	spec := ddl.FunctionSpec
	params, returnType := b.storedFunctionSignature(spec)

	args := b.buildFunctionArgs(inScope, v)
	if len(args) != len(params) {
		b.handleErr(sql.ErrStoredFunctionArgumentCount.New(db.Name()+"."+strings.ToLower(sfd.Name), len(params), len(args)))
	}
	if v.Distinct || v.Over != nil || v.Filter != nil {
		b.handleErr(sql.ErrSyntaxError.New(ast.String(v)))
	}

	ops, err := procedures.Parse(spec.Body)
	if err != nil {
		b.handleErr(err)
	}

	// A stored function's body may have side effects, so every call is evaluated when the statement runs.
	b.qFlags.Set(sql.QFlagUndeferrableExprs)
	if sq := inScope.nearestSubquery(); sq != nil {
		sq.markVolatile()
	}
	return &plan.StoredFunction{
		Db:         db.Name(),
		Name:       strings.ToLower(sfd.Name),
		Params:     params,
		ReturnType: returnType,
		Ops:        ops,
		Args:       args,
	}
}

// storedFunctionIn returns the name of a stored function that |e| calls, or "" if it calls none.
func storedFunctionIn(ctx *sql.Context, e sql.Expression) string {
	name := ""
	if e == nil {
		return name
	}
	sql.Inspect(ctx, e, func(ctx *sql.Context, e sql.Expression) bool {
		if sf, ok := e.(*plan.StoredFunction); ok {
			name = sf.Name
		}
		return name == ""
	})
	return name
}

// rejectStoredFunctions fails if the default or generated expression of |col| calls a stored function. As in MySQL,
// only built-in functions are allowed there.
func (b *Builder) rejectStoredFunctions(col *sql.Column) {
	if col.Default != nil {
		if name := storedFunctionIn(b.ctx, col.Default.Expr); name != "" {
			b.handleErr(sql.ErrColumnDefaultDisallowedFunction.New(col.Name, name))
		}
	}
	if col.Generated != nil {
		if name := storedFunctionIn(b.ctx, col.Generated.Expr); name != "" {
			b.handleErr(sql.ErrGeneratedColumnDisallowedFunction.New(col.Name, name))
		}
	}
}
