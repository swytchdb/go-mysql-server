package sql

import (
	"fmt"
	"testing"

	"github.com/dolthub/vitess/go/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSQLErrorCast(t *testing.T) {
	integerRangeErr := ErrIntegerOutOfRange.New("BIGINT UNSIGNED", "(value + 1)")
	assert.Equal(t, "BIGINT UNSIGNED value is out of range in '(value + 1)'", integerRangeErr.Error())
	dataTooLongErr := ErrDataTooLongForColumn.New("value", 1)
	assert.Equal(t, "Data too long for column 'value' at row 1", dataTooLongErr.Error())

	tests := []struct {
		err      error
		code     int
		sqlState string
	}{
		{ErrTableNotFound.New("table not found err"), mysql.ERNoSuchTable, mysql.SSUnknownTable},
		{ErrPrimaryKeyViolation.New(), mysql.ERDupEntry, mysql.SSDupKey},
		{ErrInsertIntoNonNullableProvidedNull.New("n"), mysql.ERBadNullError, mysql.SSConstraintViolation},
		{ErrDatabaseNotFound.New("db"), mysql.ERBadDb, mysql.SSClientError},
		{ErrKeyTooLong.New(), mysql.ERTooLongKey, mysql.SSClientError},
		{ErrDatabaseExists.New("db"), mysql.ERDbCreateExists, mysql.SSUnknownSQLState},
		{integerRangeErr, mysql.ERDataOutOfRange, mysql.SSDataOutOfRange},
		{ErrPrivilegeCheckFailed.New("'attacker'@'%'"), 1142, "42000"},
		{ErrIllegalGISValue.New("NULL"), mysql.ERIllegalValueForType, "22007"},
		{ErrInvalidType.New("unhandled mysql error"), mysql.ERUnknownError, ""},
		{fmt.Errorf("generic error"), mysql.ERUnknownError, ""},
		{nil, mysql.ERUnknownError, ""},
		{ErrGeneratedColumnValue.New("g", "t0"), 3105, "HY000"},
		{ErrNonUpdatableTable.New("p", "UPDATE"), mysql.ERNonUpdateableTable, mysql.SSUnknownSQLState},
		{ErrUnresolvedTableLock.New("t"), 3568, "HY000"},
		{ErrDuplicateTableLock.New("t"), 3569, "HY000"},
		{err: ErrUnsupportedPreparedStatement.New(), code: 1295, sqlState: "HY000"},
		{ErrSyntaxError.New("syntax error"), mysql.ERParseError, mysql.SSClientError},
		{ErrStarUnsupported.New(), mysql.ERParseError, mysql.SSClientError},
		{err: ErrLengthBeyondLimit.New("long", "varchar(2)"), code: mysql.ERDataTooLong, sqlState: mysql.SSDataTooLong},
		{err: dataTooLongErr, code: mysql.ERDataTooLong, sqlState: mysql.SSDataTooLong},
		{err: NewWrappedInsertError(Row{1, "long"}, dataTooLongErr), code: mysql.ERDataTooLong, sqlState: mysql.SSDataTooLong},
		{err: NewWrappedTypeConversionError("long", 1, "value", dataTooLongErr), code: mysql.ERDataTooLong, sqlState: mysql.SSDataTooLong},
		{err: ErrInTrigger.Wrap(ErrTableNotFound.New("t"), "trg"), code: mysql.ERNoSuchTable},
		{err: ErrInTrigger.Wrap(dataTooLongErr, "trg"), code: mysql.ERDataTooLong, sqlState: mysql.SSDataTooLong},
		{err: ErrInTrigger.Wrap(mysql.NewSQLError(mysql.ERDupEntry, mysql.SSConstraintViolation, "dup"), "trg"), code: mysql.ERDupEntry, sqlState: mysql.SSConstraintViolation},
		{err: ErrInTrigger.Wrap(fmt.Errorf("generic error"), "trg"), code: mysql.ERUnknownError},
		{err: ErrRegexpTimeOut.New(), code: mysql.ERRegexpTimeOut, sqlState: mysql.SSUnknownSQLState},
		{err: ErrRegexpStackOverflow.New(), code: mysql.ERRegexpStackOverflow, sqlState: mysql.SSUnknownSQLState},
		{ErrColumnNotFound.New("c"), mysql.ERBadFieldError, ""},
		{ErrTableColumnNotFound.New("t", "c"), mysql.ERBadFieldError, ""},
		{ErrTableAlreadyExists.New("t"), mysql.ERTableExists, ""},
		{ErrDuplicateColumn.New("c"), mysql.ERDupFieldName, ""},
		{ErrInsertIntoMismatchValueCount.New(), mysql.ERWrongValueCountOnRow, ""},
		{ErrFunctionNotFound.New("f"), mysql.ERSPDoesNotExist, ""},
		{ErrUnknownSystemVariable.New("v"), mysql.ERUnknownSystemVariable, ""},
		{ErrInvalidSystemVariableValue.New("v", "x"), mysql.ERWrongValueForVar, ""},
		{ErrSyntaxError.New("syntax error at position 6 near 'selec'"), mysql.ERParseError, mysql.SSClientError},
		{ErrMoreThanOneRow.New(), mysql.ERTooManyRows, "42000"},
	}

	for _, test := range tests {
		var nilErr *mysql.SQLError = nil
		t.Run(fmt.Sprintf("%v %v", test.err, test.code), func(t *testing.T) {
			err := CastSQLError(test.err)
			if err != nil {
				require.Error(t, err)
				assert.Equal(t, err.Number(), test.code)
				if test.sqlState != "" {
					assert.Equal(t, test.sqlState, err.SQLState())
				}
			} else {
				assert.Equal(t, err, nilErr)
			}
		})
	}
}

func TestSQLStateForCode(t *testing.T) {
	tests := []struct {
		code     int
		sqlState string
	}{
		{mysql.ERDupEntry, "23000"},
		{mysql.ErNoReferencedRow2, "23000"},
		{mysql.ERRowIsReferenced2, "23000"},
		{mysql.ERBadNullError, "23000"},
		{mysql.ERNoSuchTable, "42S02"},
		{mysql.ERBadFieldError, "42S22"},
		{mysql.ERParseError, "42000"},
		{mysql.ERSubqueryNo1Row, "21000"},
		{mysql.ERLockDeadlock, "40001"},
		{mysql.ERInvalidJSONTextInParams, "22032"},
		{mysql.ERDbCreateExists, "HY000"},
		{mysql.ERUnknownError, "HY000"},
		{-1, "HY000"},
	}
	for _, test := range tests {
		t.Run(fmt.Sprint(test.code), func(t *testing.T) {
			assert.Equal(t, test.sqlState, SQLStateForCode(test.code))
		})
	}
}

func TestWrappedInsertError(t *testing.T) {
	tests := []struct {
		err             error
		expectedErrStrs []string
	}{
		{
			err: ErrInvalidType.New("unhandled mysql error"),
			expectedErrStrs: []string{
				"TestWrappedInsertError",              // contains stack trace from this method
				"invalid type: unhandled mysql error", // contains the wrapped error
			},
		},
		{
			err: fmt.Errorf("generic error"),
			expectedErrStrs: []string{
				"generic error", // contains the wrapped error
			},
		},
	}

	for _, test := range tests {
		t.Run(fmt.Sprintf("%v", test.err), func(t *testing.T) {
			r := Row{"a", "b"}
			err := NewWrappedInsertError(r, test.err)
			require.Error(t, err)
			extendedOutput := fmt.Sprintf("%+v", err)
			for _, expectedErrStr := range test.expectedErrStrs {
				assert.Contains(t, extendedOutput, expectedErrStr)
			}
		})
	}
}
