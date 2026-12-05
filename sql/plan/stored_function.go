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

package plan

import (
	"context"
	"fmt"
	"strings"

	"github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/procedures"
)

// StoredFunctionParam is a parameter of a stored function.
type StoredFunctionParam struct {
	Name string
	Type sql.Type
}

// StoredFunction is a call of a stored function, created by CREATE FUNCTION. Its body runs, through the interpreter,
// every time the call is evaluated, as part of the statement that evaluates it: in that statement's transaction, and
// unable to end it. The body runs with the function's database as the current database, as in MySQL.
type StoredFunction struct {
	// Db is the name of the function's database.
	Db string
	// Name is the function's name.
	Name string
	// Params are the function's parameters.
	Params []StoredFunctionParam
	// ReturnType is the type of the value the function returns.
	ReturnType sql.Type
	// Ops is the function's body.
	Ops []*procedures.InterpreterOperation
	// Args are the arguments of this call.
	Args []sql.Expression
	// Runner runs the body's statements. The analyzer sets it.
	Runner sql.StatementRunner
}

var _ sql.Expression = (*StoredFunction)(nil)
var _ sql.NonDeterministicExpression = (*StoredFunction)(nil)
var _ procedures.InterpreterExpr = (*StoredFunction)(nil)

// activeStoredFunction is the list of stored functions that are running, innermost first, which is kept in the
// context of the statements their bodies run.
type activeStoredFunction struct {
	name string
	next *activeStoredFunction
}

type activeStoredFunctionKey struct{}

// Resolved implements sql.Expression.
func (f *StoredFunction) Resolved() bool {
	for _, arg := range f.Args {
		if !arg.Resolved() {
			return false
		}
	}
	return true
}

// String implements sql.Expression.
func (f *StoredFunction) String() string {
	args := make([]string, len(f.Args))
	for i, arg := range f.Args {
		args[i] = arg.String()
	}
	return fmt.Sprintf("%s(%s)", f.Name, strings.Join(args, ","))
}

// DebugString implements sql.DebugStringer.
func (f *StoredFunction) DebugString(ctx *sql.Context) string {
	args := make([]string, len(f.Args))
	for i, arg := range f.Args {
		args[i] = sql.DebugString(ctx, arg)
	}
	return fmt.Sprintf("%s.%s(%s)", f.Db, f.Name, strings.Join(args, ","))
}

// Type implements sql.Expression.
func (f *StoredFunction) Type(ctx *sql.Context) sql.Type {
	return f.ReturnType
}

// IsNullable implements sql.Expression.
func (f *StoredFunction) IsNullable(ctx *sql.Context) bool {
	return true
}

// IsNonDeterministic implements sql.NonDeterministicExpression. A stored function's body may read and write tables,
// whatever its characteristics say, so every call is evaluated.
func (f *StoredFunction) IsNonDeterministic() bool {
	return true
}

// Children implements sql.Expression.
func (f *StoredFunction) Children() []sql.Expression {
	return f.Args
}

// WithChildren implements sql.Expression.
func (f *StoredFunction) WithChildren(ctx *sql.Context, children ...sql.Expression) (sql.Expression, error) {
	if len(children) != len(f.Args) {
		return nil, sql.ErrInvalidChildrenNumber.New(f, len(children), len(f.Args))
	}
	nf := *f
	nf.Args = children
	return &nf, nil
}

// SetStatementRunner implements procedures.InterpreterExpr.
func (f *StoredFunction) SetStatementRunner(ctx *sql.Context, runner sql.StatementRunner) sql.Expression {
	nf := *f
	nf.Runner = runner
	return &nf
}

// Eval implements sql.Expression.
func (f *StoredFunction) Eval(ctx *sql.Context, row sql.Row) (any, error) {
	if f.Runner == nil {
		return nil, fmt.Errorf("stored function %s.%s has no statement runner", f.Db, f.Name)
	}

	params := make([]procedures.FunctionParam, len(f.Params))
	for i, param := range f.Params {
		val, err := f.Args[i].Eval(ctx, row)
		if err != nil {
			return nil, err
		}
		converted, _, err := param.Type.Convert(ctx, val)
		if err != nil {
			return nil, procedures.ConversionError(err, val, param.Type, param.Name)
		}
		val = converted
		params[i] = procedures.FunctionParam{Name: param.Name, Type: param.Type, Value: val}
	}

	// As in MySQL, a stored function can't call itself, directly or through other functions.
	qualifiedName := strings.ToLower(f.Db + "." + f.Name)
	active, _ := ctx.Context.Value(activeStoredFunctionKey{}).(*activeStoredFunction)
	for a := active; a != nil; a = a.next {
		if a.name == qualifiedName {
			return nil, sql.ErrRecursiveStoredFunction.New()
		}
	}
	bodyCtx := ctx.WithContext(context.WithValue(ctx.Context, activeStoredFunctionKey{}, &activeStoredFunction{
		name: qualifiedName,
		next: active,
	})).WithSubStatement()

	// The body runs with the function's database as the current database. GMS evaluates the expressions of a
	// statement one at a time, so the caller's database is back in place before anything else is evaluated.
	callerDb := ctx.GetCurrentDatabase()
	ctx.SetCurrentDatabase(f.Db)
	defer ctx.SetCurrentDatabase(callerDb)

	type result struct {
		val      any
		returned bool
	}
	res, err := sql.RunInterpreted(bodyCtx, func(bodyCtx *sql.Context) (result, error) {
		val, returned, err := procedures.CallFunction(bodyCtx, f.Runner, f.Ops, params)
		return result{val: val, returned: returned}, err
	})
	if err != nil {
		return nil, err
	}
	if !res.returned {
		return nil, sql.ErrStoredFunctionEndedWithoutReturn.New(f.Name)
	}
	val, _, err := f.ReturnType.Convert(ctx, res.val)
	if err != nil {
		return nil, procedures.ConversionError(err, res.val, f.ReturnType, f.String())
	}
	return val, nil
}
