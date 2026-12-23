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

	"github.com/dolthub/go-mysql-server/sql"
)

// TriggerTableInUse stands in for a statement of a trigger body that writes to a table the invoking statement already
// uses. MySQL rejects such a write when the statement runs, not when the trigger is loaded, so a write in a branch
// that isn't taken is no error. Running this node returns sql.ErrTriggerTableInUse.
type TriggerTableInUse struct {
	Table string
}

var _ sql.Node = (*TriggerTableInUse)(nil)
var _ sql.CollationCoercible = (*TriggerTableInUse)(nil)

// NewTriggerTableInUse returns a node that fails with sql.ErrTriggerTableInUse for |table| when it runs.
func NewTriggerTableInUse(table string) *TriggerTableInUse {
	return &TriggerTableInUse{Table: table}
}

func (n *TriggerTableInUse) String() string                 { return fmt.Sprintf("TriggerTableInUse(%s)", n.Table) }
func (n *TriggerTableInUse) Resolved() bool                 { return true }
func (n *TriggerTableInUse) IsReadOnly() bool               { return false }
func (n *TriggerTableInUse) Schema(*sql.Context) sql.Schema { return nil }
func (n *TriggerTableInUse) Children() []sql.Node           { return nil }

// WithChildren implements the Node interface.
func (n *TriggerTableInUse) WithChildren(ctx *sql.Context, children ...sql.Node) (sql.Node, error) {
	if len(children) != 0 {
		return nil, sql.ErrInvalidChildrenNumber.New(n, len(children), 0)
	}
	return n, nil
}

// CollationCoercibility implements the interface sql.CollationCoercible.
func (*TriggerTableInUse) CollationCoercibility(ctx *sql.Context) (collation sql.CollationID, coercibility byte) {
	return sql.Collation_binary, 7
}
