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

package queries

import (
	"time"

	"github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/plan"
	"github.com/dolthub/go-mysql-server/sql/types"
)

// StoredFunctionTests are tests of stored functions, created with CREATE FUNCTION. Their results were checked against
// MySQL 8.0, except where an assertion says otherwise.
var StoredFunctionTests = []ScriptTest{
	{
		Name: "calling a stored function",
		SetUpScript: []string{
			"CREATE TABLE t (x INT);",
			"INSERT INTO t VALUES (1), (2), (3);",
			"CREATE FUNCTION f1(a INT) RETURNS INT DETERMINISTIC RETURN a * 10;",
			"CREATE FUNCTION fi(a INT) RETURNS INT DETERMINISTIC RETURN a;",
			"CREATE FUNCTION fdec() RETURNS DECIMAL(5,2) DETERMINISTIC RETURN 1/3;",
			"CREATE FUNCTION fv() RETURNS VARCHAR(3) DETERMINISTIC RETURN 'abcdef';",
			"CREATE FUNCTION fr() RETURNS INT DETERMINISTIC RETURN 'abc';",
			"CREATE FUNCTION fdt(d DATETIME) RETURNS DATETIME DETERMINISTIC RETURN d + INTERVAL 1 DAY;",
			"CREATE FUNCTION fdate(d DATE) RETURNS INT DETERMINISTIC RETURN DAYOFMONTH(d);",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "SELECT f1(2), f1(NULL);",
				Expected: []sql.Row{{20, nil}},
			},
			{
				Query:    "SELECT x, f1(x) FROM t ORDER BY x;",
				Expected: []sql.Row{{1, 10}, {2, 20}, {3, 30}},
			},
			{
				Query:    "SELECT x FROM t WHERE f1(x) > 15 ORDER BY f1(x) DESC;",
				Expected: []sql.Row{{3}, {2}},
			},
			{
				Query:    "SELECT mydb.f1(4), mydb.f1 (5);",
				Expected: []sql.Row{{40, 50}},
			},
			{
				// Arguments are converted to the types of the parameters, and the result to the return type.
				Query:    "SELECT fi(2.5), fi('7'), fdec();",
				Expected: []sql.Row{{3, 7, "0.33"}},
			},
			{
				Query:    "SELECT fdt('2024-01-31 10:00:00'), fdate('2024-02-29');",
				Expected: []sql.Row{{time.Date(2024, time.February, 1, 10, 0, 0, 0, time.UTC), 29}},
			},
			{
				// MySQL: error 1366, Incorrect integer value: 'abc' for column 'a' at row 1
				Query:       "SELECT fi('abc');",
				ExpectedErr: sql.ErrInvalidValue,
			},
			{
				// MySQL: error 1366, Incorrect integer value: 'abc' for column 'fr()' at row 1
				Query:       "SELECT fr();",
				ExpectedErr: sql.ErrInvalidValue,
			},
			{
				// MySQL: error 1406, Data too long for column 'fv()' at row 1
				Query:       "SELECT fv();",
				ExpectedErr: types.ErrLengthBeyondLimit,
			},
			{
				Query:       "SELECT f1(1, 2);",
				ExpectedErr: sql.ErrStoredFunctionArgumentCount,
			},
			{
				Query:          "SELECT f1();",
				ExpectedErrStr: "Incorrect number of arguments for FUNCTION mydb.f1; expected 1, got 0",
			},
		},
	},
	{
		Name: "stored function bodies",
		SetUpScript: []string{
			"CREATE TABLE t (x INT);",
			"INSERT INTO t VALUES (1), (2), (3);",
			`CREATE FUNCTION cnt(lim INT) RETURNS INT READS SQL DATA
BEGIN
	DECLARE n INT;
	SELECT COUNT(*) INTO n FROM t WHERE x <= lim;
	RETURN n;
END`,
			`CREATE FUNCTION nf(k INT) RETURNS INT READS SQL DATA
BEGIN
	DECLARE v INT;
	DECLARE EXIT HANDLER FOR NOT FOUND RETURN NULL;
	SELECT x INTO v FROM t WHERE x = k;
	RETURN v + 100;
END`,
			`CREATE FUNCTION loopy(n INT) RETURNS VARCHAR(100) DETERMINISTIC
BEGIN
	DECLARE i INT DEFAULT 0;
	DECLARE s VARCHAR(100) DEFAULT '';
	WHILE i < n DO
		SET i = i + 1;
		SET s = CONCAT(s, i);
		IF i = 3 THEN
			RETURN CONCAT(s, '!');
		END IF;
	END WHILE;
	RETURN s;
END`,
			`CREATE FUNCTION cur() RETURNS VARCHAR(100) READS SQL DATA
BEGIN
	DECLARE done INT DEFAULT 0;
	DECLARE v INT;
	DECLARE acc VARCHAR(100) DEFAULT '';
	DECLARE c1 CURSOR FOR SELECT x FROM t ORDER BY x DESC;
	DECLARE CONTINUE HANDLER FOR NOT FOUND SET done = 1;
	OPEN c1;
	l: LOOP
		FETCH c1 INTO v;
		IF done THEN
			LEAVE l;
		END IF;
		SET acc = CONCAT(acc, v);
	END LOOP;
	CLOSE c1;
	RETURN acc;
END`,
			`CREATE FUNCTION sig(x INT) RETURNS INT DETERMINISTIC
BEGIN
	IF x < 0 THEN
		SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'negative';
	END IF;
	RETURN x;
END`,
			"CREATE FUNCTION outer_f(x INT) RETURNS INT DETERMINISTIC RETURN cnt(x) + 100;",
			`CREATE FUNCTION no_return(a INT) RETURNS INT DETERMINISTIC
BEGIN
	IF a > 0 THEN
		RETURN 1;
	END IF;
END`,
			`CREATE FUNCTION recursive_f(a INT) RETURNS INT DETERMINISTIC
BEGIN
	IF a > 0 THEN
		RETURN recursive_f(a - 1);
	END IF;
	RETURN 0;
END`,
			"CREATE TABLE log (msg VARCHAR(20));",
			"CREATE PROCEDURE add_log() INSERT INTO log VALUES ('p');",
			`CREATE FUNCTION calls_proc() RETURNS INT MODIFIES SQL DATA
BEGIN
	CALL add_log();
	RETURN (SELECT COUNT(*) FROM log);
END`,
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "SELECT cnt(2), cnt(0);",
				Expected: []sql.Row{{2, 0}},
			},
			{
				// The body runs for every row, with the row's argument.
				Query:    "SELECT x, cnt(x) FROM t ORDER BY x;",
				Expected: []sql.Row{{1, 1}, {2, 2}, {3, 3}},
			},
			{
				// The NOT FOUND handler returns NULL.
				Query:    "SELECT nf(2), nf(9);",
				Expected: []sql.Row{{102, nil}},
			},
			{
				Query:    "SELECT loopy(2), loopy(5);",
				Expected: []sql.Row{{"12", "123!"}},
			},
			{
				Query:    "SELECT cur();",
				Expected: []sql.Row{{"321"}},
			},
			{
				Query:    "SELECT sig(1);",
				Expected: []sql.Row{{1}},
			},
			{
				Query:          "SELECT sig(-1);",
				ExpectedErrStr: "negative (errno 1644) (sqlstate 45000)",
			},
			{
				Query:    "SELECT outer_f(2);",
				Expected: []sql.Row{{102}},
			},
			{
				Query:    "SELECT no_return(1);",
				Expected: []sql.Row{{1}},
			},
			{
				Query:       "SELECT no_return(0);",
				ExpectedErr: sql.ErrStoredFunctionEndedWithoutReturn,
			},
			{
				Query:    "SELECT recursive_f(0);",
				Expected: []sql.Row{{0}},
			},
			{
				Query:       "SELECT recursive_f(2);",
				ExpectedErr: sql.ErrRecursiveStoredFunction,
			},
			{
				Query:    "SELECT calls_proc(), calls_proc();",
				Expected: []sql.Row{{1, 2}},
			},
		},
	},
	{
		Name: "CREATE FUNCTION and DROP FUNCTION",
		SetUpScript: []string{
			"CREATE FUNCTION f1(a INT) RETURNS INT DETERMINISTIC RETURN a;",
			"CREATE PROCEDURE p1() SELECT 1;",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:       "CREATE FUNCTION f1(a INT) RETURNS INT DETERMINISTIC RETURN a;",
				ExpectedErr: sql.ErrStoredFunctionAlreadyExists,
			},
			{
				Query:                 "CREATE FUNCTION IF NOT EXISTS f1(a INT) RETURNS INT DETERMINISTIC RETURN a;",
				Expected:              []sql.Row{{types.NewOkResult(0)}},
				ExpectedWarning:       1304,
				ExpectedWarningsCount: 1,
			},
			{
				// Functions and procedures are separate namespaces.
				Query:    "CREATE FUNCTION p1() RETURNS INT DETERMINISTIC RETURN 7;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:    "SELECT p1();",
				Expected: []sql.Row{{7}},
			},
			{
				Query:    "CALL p1();",
				Expected: []sql.Row{{1}},
			},
			{
				// As for procedures, the CREATE statement is shown as it was written. MySQL shows it normalized:
				// CREATE DEFINER=`root`@`localhost` FUNCTION `f1`(a INT) RETURNS int DETERMINISTIC RETURN a
				Query: "SHOW CREATE FUNCTION f1;",
				Expected: []sql.Row{{
					"f1",
					"ONLY_FULL_GROUP_BY,STRICT_TRANS_TABLES,NO_ZERO_IN_DATE,NO_ZERO_DATE,ERROR_FOR_DIVISION_BY_ZERO,NO_ENGINE_SUBSTITUTION",
					"CREATE FUNCTION f1(a INT) RETURNS INT DETERMINISTIC RETURN a",
					"utf8mb4",
					"utf8mb4_0900_bin",
					"utf8mb4_0900_bin",
				}},
			},
			{
				Query:       "SHOW CREATE FUNCTION nope;",
				ExpectedErr: sql.ErrStoredFunctionDoesNotExist,
			},
			{
				Query:    "DROP FUNCTION f1;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:          "DROP FUNCTION f1;",
				ExpectedErrStr: "FUNCTION mydb.f1 does not exist",
			},
			{
				Query:                 "DROP FUNCTION IF EXISTS f1;",
				Expected:              []sql.Row{{types.NewOkResult(0)}},
				ExpectedWarning:       1305,
				ExpectedWarningsCount: 1,
			},
			{
				Query:       "SELECT f1(1);",
				ExpectedErr: sql.ErrFunctionNotFound,
			},
			{
				// The procedure is still there.
				Query:    "CALL p1();",
				Expected: []sql.Row{{1}},
			},
		},
	},
	{
		Name:        "CREATE FUNCTION checks the function's body",
		SetUpScript: []string{},
		Assertions: []ScriptTestAssertion{
			{
				Query:       "CREATE FUNCTION f() RETURNS INT DETERMINISTIC BEGIN SELECT 1; RETURN 1; END",
				ExpectedErr: sql.ErrStoredFunctionResultSet,
			},
			{
				Query:          "CREATE FUNCTION f() RETURNS INT DETERMINISTIC BEGIN DECLARE v INT; SET v = 1; END",
				ExpectedErrStr: "No RETURN found in FUNCTION mydb.f",
			},
			{
				Query:       "CREATE FUNCTION f() RETURNS INT DETERMINISTIC BEGIN COMMIT; RETURN 1; END",
				ExpectedErr: sql.ErrCommitNotAllowedInSubStatement,
			},
			{
				Query:       "CREATE FUNCTION f() RETURNS INT DETERMINISTIC BEGIN CREATE TABLE z (a INT); RETURN 1; END",
				ExpectedErr: sql.ErrCommitNotAllowedInSubStatement,
			},
			{
				Query:       "CREATE FUNCTION f() RETURNS INT DETERMINISTIC BEGIN PREPARE s FROM 'SELECT 1'; RETURN 1; END",
				ExpectedErr: sql.ErrDynamicSqlInStoredFunction,
			},
			{
				Query:       "CREATE PROCEDURE p() BEGIN RETURN 1; END",
				ExpectedErr: sql.ErrReturnOutsideFunction,
			},
			{
				// A body with a RETURN in a handler only has a RETURN.
				Query:    "CREATE FUNCTION f(a INT) RETURNS INT DETERMINISTIC BEGIN DECLARE EXIT HANDLER FOR NOT FOUND RETURN NULL; RETURN a; END",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
		},
	},
	{
		Name: "stored function name resolution",
		SetUpScript: []string{
			"CREATE DATABASE other;",
			"CREATE FUNCTION concat(a INT) RETURNS INT DETERMINISTIC RETURN a;",
			"CREATE FUNCTION fdb() RETURNS VARCHAR(64) DETERMINISTIC RETURN DATABASE();",
			"CREATE TABLE t (x INT);",
			"INSERT INTO t VALUES (1), (2);",
			"CREATE FUNCTION cnt() RETURNS INT READS SQL DATA RETURN (SELECT COUNT(*) FROM t);",
		},
		Assertions: []ScriptTestAssertion{
			{
				// A built-in function takes precedence over a stored function of the same name, unless the database is
				// named.
				Query:    "SELECT concat('x', 'y'), mydb.concat(5);",
				Expected: []sql.Row{{"xy", 5}},
			},
			{
				Query:    "USE other;",
				Expected: []sql.Row{},
			},
			{
				// The body runs in the function's database.
				Query:    "SELECT mydb.fdb(), DATABASE(), mydb.cnt();",
				Expected: []sql.Row{{"mydb", "other", 2}},
			},
			{
				// MySQL: error 1305, FUNCTION other.fdb does not exist
				Query:       "SELECT fdb();",
				ExpectedErr: sql.ErrFunctionNotFound,
			},
			{
				Query:                 "CREATE FUNCTION upper(a INT) RETURNS INT DETERMINISTIC RETURN a + 1;",
				Expected:              []sql.Row{{types.NewOkResult(0)}},
				ExpectedWarning:       1585,
				ExpectedWarningsCount: 1,
			},
			{
				Query:    "SELECT upper('a'), other.upper(1);",
				Expected: []sql.Row{{"A", 2}},
			},
		},
	},
	{
		Name: "stored functions run in the transaction of the statement that calls them",
		SetUpScript: []string{
			"CREATE TABLE log (msg VARCHAR(20));",
			"CREATE TABLE u (id INT PRIMARY KEY);",
			"INSERT INTO u VALUES (1);",
			`CREATE FUNCTION logit(m VARCHAR(20)) RETURNS INT MODIFIES SQL DATA
BEGIN
	INSERT INTO log VALUES (m);
	RETURN (SELECT COUNT(*) FROM log);
END`,
			"CREATE FUNCTION nlog() RETURNS INT READS SQL DATA RETURN (SELECT COUNT(*) FROM log);",
			"CREATE PROCEDURE add_log(m VARCHAR(20)) INSERT INTO log VALUES (m);",
			`CREATE FUNCTION logit_proc(m VARCHAR(20)) RETURNS INT MODIFIES SQL DATA
BEGIN
	CALL add_log(m);
	RETURN (SELECT COUNT(*) FROM log);
END`,
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "SELECT logit('a');",
				Expected: []sql.Row{{1}},
			},
			{
				Query:    "START TRANSACTION;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT logit('b');",
				Expected: []sql.Row{{2}},
			},
			{
				Query:    "ROLLBACK;",
				Expected: []sql.Row{},
			},
			{
				// The function's insert was part of the rolled back transaction.
				Query:    "SELECT msg FROM log ORDER BY msg;",
				Expected: []sql.Row{{"a"}},
			},
			{
				Query:    "START TRANSACTION;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT logit('c');",
				Expected: []sql.Row{{2}},
			},
			{
				Query:    "COMMIT;",
				Expected: []sql.Row{},
			},
			{
				// With autocommit, the failed statement's transaction rolls back, including the function's insert.
				Query:       "INSERT INTO u VALUES (logit('d') * 0 + 1);",
				ExpectedErr: sql.ErrPrimaryKeyViolation,
			},
			{
				Query:    "SELECT msg FROM log ORDER BY msg;",
				Expected: []sql.Row{{"a"}, {"c"}},
			},
			{
				Query:    "SET autocommit = 0;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:    "INSERT INTO log VALUES ('e');",
				Expected: []sql.Row{{types.NewOkResult(1)}},
			},
			{
				// The function reads what the transaction wrote.
				Query:    "SELECT nlog();",
				Expected: []sql.Row{{3}},
			},
			{
				Query:    "ROLLBACK;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT nlog();",
				Expected: []sql.Row{{2}},
			},
			{
				Query:    "SET autocommit = 1;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:    "START TRANSACTION;",
				Expected: []sql.Row{},
			},
			{
				Query:    "INSERT INTO log VALUES ('f');",
				Expected: []sql.Row{{types.NewOkResult(1)}},
			},
			{
				Query:    "SELECT nlog(), logit('g');",
				Expected: []sql.Row{{3, 4}},
			},
			{
				Query:    "ROLLBACK;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT msg FROM log ORDER BY msg;",
				Expected: []sql.Row{{"a"}, {"c"}},
			},
			{
				Query:    "START TRANSACTION;",
				Expected: []sql.Row{},
			},
			{
				// A procedure that the function calls runs in the same transaction.
				Query:    "SELECT logit_proc('h');",
				Expected: []sql.Row{{3}},
			},
			{
				Query:    "ROLLBACK;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT msg FROM log ORDER BY msg;",
				Expected: []sql.Row{{"a"}, {"c"}},
			},
		},
	},
	{
		Name: "stored functions in other statements",
		SetUpScript: []string{
			"CREATE TABLE log (msg VARCHAR(20));",
			"INSERT INTO log VALUES ('a'), ('c');",
			"CREATE FUNCTION nlog() RETURNS INT READS SQL DATA RETURN (SELECT COUNT(*) FROM log);",
			"CREATE FUNCTION onef() RETURNS INT DETERMINISTIC RETURN 1;",
			"CREATE TABLE trg (a INT, b INT);",
			"CREATE TRIGGER trg_bi BEFORE INSERT ON trg FOR EACH ROW SET NEW.b = nlog() * 100 + NEW.a;",
			"CREATE TABLE u (id INT PRIMARY KEY);",
			"INSERT INTO u VALUES (1);",
			"CREATE PROCEDURE pc(IN k INT) SELECT nlog() + k AS r;",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "INSERT INTO trg (a) VALUES (1), (2);",
				Expected: []sql.Row{{types.NewOkResult(2)}},
			},
			{
				Query:    "SELECT * FROM trg ORDER BY a;",
				Expected: []sql.Row{{1, 201}, {2, 202}},
			},
			{
				Query:    "UPDATE trg SET b = nlog() WHERE a = 1;",
				Expected: []sql.Row{{NewUpdateResult(1, 1)}},
			},
			{
				Query:    "DELETE FROM trg WHERE b = nlog();",
				Expected: []sql.Row{{types.NewOkResult(1)}},
			},
			{
				Query:    "SELECT * FROM trg ORDER BY a;",
				Expected: []sql.Row{{2, 202}},
			},
			{
				Query:    "SELECT a FROM trg WHERE a IN (SELECT nlog() FROM DUAL);",
				Expected: []sql.Row{{2}},
			},
			{
				Query:    "SELECT a, (SELECT nlog()) AS n FROM trg ORDER BY nlog(), a;",
				Expected: []sql.Row{{2, 2}},
			},
			{
				Query:    "SELECT (SELECT onef() FROM DUAL WHERE onef() = 1) AS s;",
				Expected: []sql.Row{{1}},
			},
			{
				Query:    "SELECT id FROM u WHERE EXISTS (SELECT 1 FROM DUAL WHERE onef() = u.id);",
				Expected: []sql.Row{{1}},
			},
			{
				Query:    "SELECT * FROM (SELECT onef() AS a) d;",
				Expected: []sql.Row{{1}},
			},
			{
				Query:    "WITH c AS (SELECT onef() AS a) SELECT a FROM c;",
				Expected: []sql.Row{{1}},
			},
			{
				Query:    "INSERT INTO u SELECT onef() + 2 UNION ALL SELECT 10;",
				Expected: []sql.Row{{types.NewOkResult(2)}},
			},
			{
				Query:    "SELECT id, ROW_NUMBER() OVER (ORDER BY onef() + id) AS r FROM u ORDER BY id;",
				Expected: []sql.Row{{1, 1}, {3, 2}, {10, 3}},
			},
			{
				Query:    "SELECT onef() AS k, COUNT(*) FROM u GROUP BY onef();",
				Expected: []sql.Row{{1, 3}},
			},
			{
				Query:    "CALL pc(10);",
				Expected: []sql.Row{{12}},
			},
			{
				Query:    "SET @v = 5;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:    "PREPARE s FROM 'SELECT nlog() + ?';",
				Expected: []sql.Row{{types.OkResult{Info: plan.PrepareInfo{}}}},
			},
			{
				Query:    "EXECUTE s USING @v;",
				Expected: []sql.Row{{7}},
			},
		},
	},
	{
		Name: "stored functions where MySQL doesn't allow them",
		SetUpScript: []string{
			"CREATE FUNCTION onef() RETURNS INT DETERMINISTIC RETURN 1;",
			"CREATE TABLE ok1 (a INT);",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:          "CREATE TABLE d (a INT DEFAULT (onef()));",
				ExpectedErrStr: "Default value expression of column 'a' contains a disallowed function: `onef`.",
			},
			{
				Query:          "CREATE TABLE g (a INT, b INT AS (onef()));",
				ExpectedErrStr: "Expression of generated column 'b' contains a disallowed function: `onef`.",
			},
			{
				Query:          "CREATE TABLE c (a INT, CONSTRAINT ck0 CHECK (onef() > a));",
				ExpectedErrStr: "An expression of a check constraint 'ck0' contains disallowed function: `onef`.",
			},
			{
				Query:       "ALTER TABLE ok1 ADD COLUMN b INT DEFAULT (onef());",
				ExpectedErr: sql.ErrColumnDefaultDisallowedFunction,
			},
			{
				Query:       "ALTER TABLE ok1 ADD COLUMN c INT AS (onef());",
				ExpectedErr: sql.ErrGeneratedColumnDisallowedFunction,
			},
			{
				Query:       "ALTER TABLE ok1 ALTER COLUMN a SET DEFAULT (onef());",
				ExpectedErr: sql.ErrColumnDefaultDisallowedFunction,
			},
			{
				Query:       "ALTER TABLE ok1 ADD CONSTRAINT ck CHECK (onef() > 0);",
				ExpectedErr: sql.ErrCheckConstraintDisallowedFunction,
			},
		},
	},
	{
		Name: "stored functions in information_schema.ROUTINES",
		SetUpScript: []string{
			"CREATE FUNCTION f1(a INT) RETURNS INT DETERMINISTIC RETURN a * 10;",
			"CREATE FUNCTION f2(s VARCHAR(10)) RETURNS VARCHAR(20) COMMENT 'hi' READS SQL DATA RETURN CONCAT(s, s);",
			"CREATE FUNCTION f3() RETURNS DECIMAL(5,2) NO SQL SQL SECURITY INVOKER RETURN 1.5;",
			"CREATE PROCEDURE p1() SELECT 1;",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query: "SELECT ROUTINE_NAME, ROUTINE_TYPE, DATA_TYPE, CHARACTER_MAXIMUM_LENGTH, NUMERIC_PRECISION, NUMERIC_SCALE, DTD_IDENTIFIER, ROUTINE_DEFINITION, IS_DETERMINISTIC, SQL_DATA_ACCESS, SECURITY_TYPE, ROUTINE_COMMENT FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = 'mydb' AND ROUTINE_TYPE = 'FUNCTION' ORDER BY ROUTINE_NAME;",
				Expected: []sql.Row{
					{"f1", "FUNCTION", "int", nil, 10, 0, "int", "RETURN a * 10", "YES", "CONTAINS SQL", "DEFINER", ""},
					{"f2", "FUNCTION", "varchar", 20, nil, nil, "varchar(20)", "RETURN CONCAT(s, s)", "NO", "READS SQL DATA", "DEFINER", "hi"},
					{"f3", "FUNCTION", "decimal", nil, 5, 2, "decimal(5,2)", "RETURN 1.5", "NO", "NO SQL", "INVOKER", ""},
				},
			},
		},
	},
	{
		// The stored routines of the Sakila sample database, which go-jet's tests create.
		Name: "Sakila stored functions",
		SetUpScript: []string{
			"CREATE TABLE film (film_id INT PRIMARY KEY, rental_rate DECIMAL(4,2), rental_duration INT, replacement_cost DECIMAL(5,2));",
			"CREATE TABLE inventory (inventory_id INT PRIMARY KEY, film_id INT, store_id INT);",
			"CREATE TABLE rental (rental_id INT PRIMARY KEY, rental_date DATETIME, inventory_id INT, customer_id INT, return_date DATETIME);",
			"CREATE TABLE payment (payment_id INT PRIMARY KEY, customer_id INT, amount DECIMAL(5,2), payment_date DATETIME);",
			"INSERT INTO film VALUES (1, 2.99, 3, 20.99), (2, 0.99, 5, 9.99);",
			"INSERT INTO inventory VALUES (10, 1, 1), (11, 1, 1), (12, 2, 1), (13, 2, 2);",
			"INSERT INTO rental VALUES (100, '2005-05-01 10:00:00', 10, 7, '2005-05-10 10:00:00'), (101, '2005-06-01 10:00:00', 11, 7, NULL), (102, '2005-05-20 10:00:00', 12, 8, '2005-05-22 09:00:00'), (103, '2005-07-01 00:00:00', 12, 7, NULL);",
			"INSERT INTO payment VALUES (1, 7, 2.99, '2005-05-01 10:00:00'), (2, 7, 1.00, '2005-06-15 00:00:00'), (3, 8, 0.99, '2005-05-20 10:00:00');",
			`CREATE FUNCTION get_customer_balance(p_customer_id INT, p_effective_date DATETIME) RETURNS DECIMAL(5,2)
    DETERMINISTIC
    READS SQL DATA
BEGIN
  DECLARE v_rentfees DECIMAL(5,2); #FEES PAID TO RENT THE VIDEOS INITIALLY
  DECLARE v_overfees INTEGER;      #LATE FEES FOR PRIOR RENTALS
  DECLARE v_payments DECIMAL(5,2); #SUM OF PAYMENTS MADE PREVIOUSLY

  SELECT IFNULL(SUM(film.rental_rate),0) INTO v_rentfees
    FROM film, inventory, rental
    WHERE film.film_id = inventory.film_id
      AND inventory.inventory_id = rental.inventory_id
      AND rental.rental_date <= p_effective_date
      AND rental.customer_id = p_customer_id;

  SELECT IFNULL(SUM(IF((TO_DAYS(rental.return_date) - TO_DAYS(rental.rental_date)) > film.rental_duration,
        ((TO_DAYS(rental.return_date) - TO_DAYS(rental.rental_date)) - film.rental_duration),0)),0) INTO v_overfees
    FROM rental, inventory, film
    WHERE film.film_id = inventory.film_id
      AND inventory.inventory_id = rental.inventory_id
      AND rental.rental_date <= p_effective_date
      AND rental.customer_id = p_customer_id;

  SELECT IFNULL(SUM(payment.amount),0) INTO v_payments
    FROM payment
    WHERE payment.payment_date <= p_effective_date
    AND payment.customer_id = p_customer_id;

  RETURN v_rentfees + v_overfees - v_payments;
END`,
			`CREATE FUNCTION inventory_held_by_customer(p_inventory_id INT) RETURNS INT
READS SQL DATA
BEGIN
  DECLARE v_customer_id INT;
  DECLARE EXIT HANDLER FOR NOT FOUND RETURN NULL;

  SELECT customer_id INTO v_customer_id
  FROM rental
  WHERE return_date IS NULL
  AND inventory_id = p_inventory_id;

  RETURN v_customer_id;
END`,
			`CREATE FUNCTION inventory_in_stock(p_inventory_id INT) RETURNS BOOLEAN
READS SQL DATA
BEGIN
    DECLARE v_rentals INT;
    DECLARE v_out     INT;

    SELECT COUNT(*) INTO v_rentals
    FROM rental
    WHERE inventory_id = p_inventory_id;

    IF v_rentals = 0 THEN
      RETURN TRUE;
    END IF;

    SELECT COUNT(rental_id) INTO v_out
    FROM inventory LEFT JOIN rental USING(inventory_id)
    WHERE inventory.inventory_id = p_inventory_id
    AND rental.return_date IS NULL;

    IF v_out > 0 THEN
      RETURN FALSE;
    ELSE
      RETURN TRUE;
    END IF;
END`,
			`CREATE PROCEDURE film_in_stock(IN p_film_id INT, IN p_store_id INT, OUT p_film_count INT)
READS SQL DATA
BEGIN
     SELECT inventory_id
     FROM inventory
     WHERE film_id = p_film_id
     AND store_id = p_store_id
     AND inventory_in_stock(inventory_id);

     SELECT FOUND_ROWS() INTO p_film_count;
END`,
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "SELECT inventory_id, inventory_in_stock(inventory_id), inventory_held_by_customer(inventory_id) FROM inventory ORDER BY inventory_id;",
				Expected: []sql.Row{{10, 1, nil}, {11, 0, 7}, {12, 0, 7}, {13, 1, nil}},
			},
			{
				Query:    "SELECT get_customer_balance(7, '2005-05-31 00:00:00'), get_customer_balance(7, '2005-12-31 00:00:00'), get_customer_balance(9, '2005-12-31 00:00:00');",
				Expected: []sql.Row{{"6.00", "8.98", "0.00"}},
			},
			{
				Query:    "SELECT customer_id, get_customer_balance(customer_id, '2005-06-30 00:00:00') FROM (SELECT DISTINCT customer_id FROM rental) r ORDER BY customer_id;",
				Expected: []sql.Row{{7, "7.99"}, {8, "0.00"}},
			},
			{
				Query:    "SELECT inventory_id FROM inventory WHERE NOT inventory_in_stock(inventory_id) ORDER BY inventory_id;",
				Expected: []sql.Row{{11}, {12}},
			},
			{
				Query:    "CALL film_in_stock(1, 1, @n);",
				Expected: []sql.Row{{10}},
			},
			{
				Query:    "SELECT @n;",
				Expected: []sql.Row{{1}},
			},
		},
	},
}
