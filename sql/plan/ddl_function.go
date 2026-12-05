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
	"fmt"
	"strings"

	"github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/types"
)

// CreateFunction is CREATE FUNCTION, which stores a stored function in a sql.StoredFunctionDatabase.
type CreateFunction struct {
	Db                    sql.Database
	StoredFunctionDetails sql.StoredFunctionDetails
	IfNotExists           bool
	// NativeName is set when a built-in function has the same name, which takes precedence over the stored function
	// when called without a database name.
	NativeName bool
}

var _ sql.Node = (*CreateFunction)(nil)
var _ sql.Databaser = (*CreateFunction)(nil)
var _ sql.CollationCoercible = (*CreateFunction)(nil)

// Database implements sql.Databaser.
func (c *CreateFunction) Database() sql.Database {
	return c.Db
}

// WithDatabase implements sql.Databaser.
func (c *CreateFunction) WithDatabase(db sql.Database) (sql.Node, error) {
	nc := *c
	nc.Db = db
	return &nc, nil
}

// Resolved implements sql.Node.
func (c *CreateFunction) Resolved() bool {
	_, ok := c.Db.(sql.UnresolvedDatabase)
	return !ok
}

// IsReadOnly implements sql.Node.
func (c *CreateFunction) IsReadOnly() bool {
	return false
}

// Schema implements sql.Node.
func (c *CreateFunction) Schema(ctx *sql.Context) sql.Schema {
	return types.OkResultSchema
}

// Children implements sql.Node.
func (c *CreateFunction) Children() []sql.Node {
	return nil
}

// WithChildren implements sql.Node.
func (c *CreateFunction) WithChildren(ctx *sql.Context, children ...sql.Node) (sql.Node, error) {
	return NillaryWithChildren(c, children...)
}

// CollationCoercibility implements sql.CollationCoercible.
func (*CreateFunction) CollationCoercibility(ctx *sql.Context) (collation sql.CollationID, coercibility byte) {
	return sql.Collation_binary, 7
}

// String implements sql.Node.
func (c *CreateFunction) String() string {
	return c.StoredFunctionDetails.CreateStatement
}

// DropFunction is DROP FUNCTION.
type DropFunction struct {
	Db           sql.Database
	FunctionName string
	IfExists     bool
}

var _ sql.Node = (*DropFunction)(nil)
var _ sql.Databaser = (*DropFunction)(nil)
var _ sql.CollationCoercible = (*DropFunction)(nil)

// NewDropFunction returns a DropFunction node.
func NewDropFunction(db sql.Database, name string, ifExists bool) *DropFunction {
	return &DropFunction{Db: db, FunctionName: strings.ToLower(name), IfExists: ifExists}
}

// Database implements sql.Databaser.
func (d *DropFunction) Database() sql.Database {
	return d.Db
}

// WithDatabase implements sql.Databaser.
func (d *DropFunction) WithDatabase(db sql.Database) (sql.Node, error) {
	nd := *d
	nd.Db = db
	return &nd, nil
}

// Resolved implements sql.Node.
func (d *DropFunction) Resolved() bool {
	_, ok := d.Db.(sql.UnresolvedDatabase)
	return !ok
}

// IsReadOnly implements sql.Node.
func (d *DropFunction) IsReadOnly() bool {
	return false
}

// Schema implements sql.Node.
func (d *DropFunction) Schema(ctx *sql.Context) sql.Schema {
	return types.OkResultSchema
}

// Children implements sql.Node.
func (d *DropFunction) Children() []sql.Node {
	return nil
}

// WithChildren implements sql.Node.
func (d *DropFunction) WithChildren(ctx *sql.Context, children ...sql.Node) (sql.Node, error) {
	return NillaryWithChildren(d, children...)
}

// CollationCoercibility implements sql.CollationCoercible.
func (*DropFunction) CollationCoercibility(ctx *sql.Context) (collation sql.CollationID, coercibility byte) {
	return sql.Collation_binary, 7
}

// String implements sql.Node.
func (d *DropFunction) String() string {
	ifExists := ""
	if d.IfExists {
		ifExists = "IF EXISTS "
	}
	return fmt.Sprintf("DROP FUNCTION %s%s", ifExists, d.FunctionName)
}

// ShowCreateFunction is SHOW CREATE FUNCTION.
type ShowCreateFunction struct {
	Db           sql.Database
	FunctionName string
}

var _ sql.Node = (*ShowCreateFunction)(nil)
var _ sql.Databaser = (*ShowCreateFunction)(nil)
var _ sql.CollationCoercible = (*ShowCreateFunction)(nil)

// ShowCreateFunctionSchema is the schema of SHOW CREATE FUNCTION.
var ShowCreateFunctionSchema = sql.Schema{
	&sql.Column{Name: "Function", Type: types.LongText, Nullable: false},
	&sql.Column{Name: "sql_mode", Type: types.LongText, Nullable: false},
	&sql.Column{Name: "Create Function", Type: types.LongText, Nullable: false},
	&sql.Column{Name: "character_set_client", Type: types.LongText, Nullable: false},
	&sql.Column{Name: "collation_connection", Type: types.LongText, Nullable: false},
	&sql.Column{Name: "Database Collation", Type: types.LongText, Nullable: false},
}

// NewShowCreateFunction returns a ShowCreateFunction node.
func NewShowCreateFunction(db sql.Database, name string) *ShowCreateFunction {
	return &ShowCreateFunction{Db: db, FunctionName: strings.ToLower(name)}
}

// Database implements sql.Databaser.
func (s *ShowCreateFunction) Database() sql.Database {
	return s.Db
}

// WithDatabase implements sql.Databaser.
func (s *ShowCreateFunction) WithDatabase(db sql.Database) (sql.Node, error) {
	ns := *s
	ns.Db = db
	return &ns, nil
}

// Resolved implements sql.Node.
func (s *ShowCreateFunction) Resolved() bool {
	_, ok := s.Db.(sql.UnresolvedDatabase)
	return !ok
}

// IsReadOnly implements sql.Node.
func (s *ShowCreateFunction) IsReadOnly() bool {
	return true
}

// Schema implements sql.Node.
func (s *ShowCreateFunction) Schema(ctx *sql.Context) sql.Schema {
	return ShowCreateFunctionSchema
}

// Children implements sql.Node.
func (s *ShowCreateFunction) Children() []sql.Node {
	return nil
}

// WithChildren implements sql.Node.
func (s *ShowCreateFunction) WithChildren(ctx *sql.Context, children ...sql.Node) (sql.Node, error) {
	return NillaryWithChildren(s, children...)
}

// CollationCoercibility implements sql.CollationCoercible.
func (*ShowCreateFunction) CollationCoercibility(ctx *sql.Context) (collation sql.CollationID, coercibility byte) {
	return sql.Collation_binary, 7
}

// String implements sql.Node.
func (s *ShowCreateFunction) String() string {
	return fmt.Sprintf("SHOW CREATE FUNCTION %s", s.FunctionName)
}
