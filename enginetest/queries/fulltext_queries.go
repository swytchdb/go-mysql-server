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

package queries

import (
	"github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/go-mysql-server/sql/plan"
	"github.com/dolthub/go-mysql-server/sql/types"
)

var FulltextTests = []ScriptTest{
	{
		Name: "MATCH ... AGAINST ... IN BOOLEAN MODE",
		SetUpScript: []string{
			"CREATE TABLE themes (extra INT, url CHAR(11) PRIMARY KEY, title VARCHAR(101) NOT NULL, description VARCHAR(1100), installs INT NOT NULL DEFAULT 0, FULLTEXT KEY title (title, description)) COLLATE=utf8mb4_0900_ai_ci;",
			"CREATE TABLE owners (name VARCHAR(20) PRIMARY KEY, theme CHAR(11));",
			"INSERT INTO themes (url, title, description) VALUES ('t1', 'Dark blue theme', 'a very dark theme for night owls'), ('t2', 'Light theme', 'bright and airy'), ('t3', 'Darkness falls', 'blue sky at night'), ('t4', 'Untitled', NULL);",
			"INSERT INTO owners VALUES ('alice', 't1'), ('bob', 't2'), ('carol', 't3');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('theme' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{"t1"}, {"t2"}},
			},
			{
				// A required word and an excluded one
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('+theme -blue' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{"t2"}},
			},
			{
				// Words are compared as the collation of the columns compares them
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('+THEME +Night' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{"t1"}},
			},
			{
				// Without a required word, any of the words matches
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('airy owls' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{"t1"}, {"t2"}},
			},
			{
				// A whole word doesn't match a longer one, a prefix does
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('dark' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{"t1"}},
			},
			{
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('dark*' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{"t1"}, {"t3"}},
			},
			{
				// A phrase is its words in order
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('\"blue theme\"' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{"t1"}},
			},
			{
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('\"theme blue\"' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('+(light darkness) -airy' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{"t3"}},
			},
			{
				// Excluded words match nothing by themselves, and neither does an empty search
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('-dark' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				// The rank orders the matches: more occurrences rank higher, and < and ~ lower the rank of their word
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('dark* night' IN BOOLEAN MODE) ORDER BY MATCH(title, description) AGAINST ('dark* night' IN BOOLEAN MODE) DESC;",
				Expected: []sql.Row{{"t1"}, {"t3"}},
			},
			{
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('theme ~airy' IN BOOLEAN MODE) ORDER BY MATCH(title, description) AGAINST ('theme ~airy' IN BOOLEAN MODE) DESC;",
				Expected: []sql.Row{{"t1"}, {"t2"}},
			},
			{
				Query:    "SELECT url, MATCH(title, description) AGAINST ('+falls' IN BOOLEAN MODE) > 0 FROM themes ORDER BY 1;",
				Expected: []sql.Row{{"t1", false}, {"t2", false}, {"t3", true}, {"t4", false}},
			},
			{
				// Combined with other conditions, and with the table joined to another
				Query:    "SELECT COUNT(*) FROM themes WHERE installs = 0 AND MATCH(title, description) AGAINST ('theme' IN BOOLEAN MODE);",
				Expected: []sql.Row{{2}},
			},
			{
				Query:    "SELECT o.name FROM owners o JOIN themes t ON t.url = o.theme WHERE MATCH(t.title, t.description) AGAINST ('+night -owls' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{"carol"}},
			},
			{
				// Rows written after the index was created are searched too
				Query:    "UPDATE themes SET description = 'a theme of sorts' WHERE url = 't4';",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 1, Info: plan.UpdateInfo{Matched: 1, Updated: 1}}}},
			},
			{
				Query:    "SELECT url FROM themes WHERE MATCH(title, description) AGAINST ('+theme +sorts' IN BOOLEAN MODE);",
				Expected: []sql.Row{{"t4"}},
			},
		},
	},
	{
		// Every result here is the result of MySQL 8.0 for the same statements
		Name: "MATCH ... AGAINST follows the words, phrases and syntax of InnoDB",
		SetUpScript: []string{
			"CREATE TABLE d (id INT PRIMARY KEY, a VARCHAR(200), b VARCHAR(200), FULLTEXT KEY ft (a, b)) COLLATE=utf8mb4_0900_ai_ci;",
			"INSERT INTO d VALUES (1, 'it''s fine don''t stop', 'alpha beta gamma delta epsilon zeta'), (2, 'fox''s den', 'one two three four five six seven eight nine ten'), (3, 'rock ''n'' roll o''brien', 'alpha x beta'), (4, 'alpha', 'beta'), (5, 'is it on', 'go up we do'), (6, 'gamma alpha', 'epsilon and delta with zeta'), (7, 'year 2024 v12 a1b', 'pi 3.14 12345 où été'), (8, 'beta', 'alpha');",
			"CREATE TABLE e (id INT PRIMARY KEY, a VARCHAR(200), FULLTEXT KEY ft (a)) COLLATE=utf8mb4_bin;",
			"INSERT INTO e VALUES (1, 'The Quick brown'), (2, 'the quick BROWN'), (3, 'About THE fox');",
		},
		Assertions: []ScriptTestAssertion{
			// An apostrophe ends a word
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('don' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('brien') ORDER BY 1;",
				Expected: []sql.Row{{3}},
			},
			// A stopword, or a word of fewer than three characters, is a word that no row has
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('with') ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('+the +alpha' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('-the +alpha' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {3}, {4}, {6}, {8}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('wit*' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('où' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('+(the alpha)' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {3}, {4}, {6}, {8}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('+(the) +alpha' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			// A phrase is within one column, and keeps the words that aren't indexed except at its ends
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha beta\"' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha x beta\"' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{3}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"with zeta\"' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {6}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"delta with zeta\"' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{6}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"delta zeta\"' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('+\"the\" +alpha' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('+\"\" alpha' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {3}, {4}, {6}, {8}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('-\"alpha beta\" alpha' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{3}, {4}, {6}, {8}},
			},
			// The words of a proximity search are within that many words, in any order, across the columns
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha beta\"@1' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha beta\"@2' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {4}, {8}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha the beta\"@3' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {3}, {4}, {8}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha zeta\"@5' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"zeta alpha\"@6' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {6}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha beta\"@0' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}},
			},
			// The operator of a term with several words applies to each, except that it can't exclude them
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('+alpha:zeta' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {6}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('+x:alpha' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('-alpha:zeta gamma' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {6}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('alpha-beta' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{6}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('+alpha%zeta' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {3}, {4}, {6}, {8}},
			},
			// A term that ~ is before matches no row, it lowers the rank of the rows that other terms match
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('~alpha' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('~alpha zeta' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {6}},
			},
			// A quote that isn't closed, and an asterisk before a word, mean nothing
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha\" \"zeta' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {3}, {4}, {6}, {8}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('*zeta' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}, {6}},
			},
			// In natural language mode a row that has several words of the search is one row, the operators of boolean
			// mode are not operators, and quoted text is a phrase
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('gamma zeta') ORDER BY 1;",
				Expected: []sql.Row{{1}, {6}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('+zeta -alpha') ORDER BY 1;",
				Expected: []sql.Row{{1}, {3}, {4}, {6}, {8}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('alp*') ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha beta\"') ORDER BY 1;",
				Expected: []sql.Row{{1}},
			},
			{
				Query:    "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha beta\" zeta') ORDER BY 1;",
				Expected: []sql.Row{{1}, {6}},
			},
			// An operator needs a term, and a term takes one operator
			{
				Query:          "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('++alpha' IN BOOLEAN MODE);",
				ExpectedErrStr: "syntax error, unexpected '+'",
			},
			{
				Query:          "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('alpha +' IN BOOLEAN MODE);",
				ExpectedErrStr: "syntax error, unexpected $end",
			},
			{
				Query:          "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('alpha**' IN BOOLEAN MODE);",
				ExpectedErrStr: "syntax error, unexpected $end, expecting FTS_TERM or FTS_NUMB or '*'",
			},
			{
				Query:          "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('(alpha))' IN BOOLEAN MODE);",
				ExpectedErrStr: "syntax error, unexpected ')', expecting $end",
			},
			{
				Query:          "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('user@example.com' IN BOOLEAN MODE);",
				ExpectedErrStr: "syntax error, unexpected '@', expecting $end",
			},
			{
				Query:          "SELECT id FROM d WHERE MATCH(a, b) AGAINST ('\"alpha beta\"@x' IN BOOLEAN MODE);",
				ExpectedErrStr: "syntax error, unexpected FTS_TERM, expecting FTS_NUMB",
			},
			{
				// A stopword is one whatever the collation is, though other words are compared by it
				Query:    "SELECT id FROM e WHERE MATCH(a) AGAINST ('The' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT id FROM e WHERE MATCH(a) AGAINST ('Quick' IN BOOLEAN MODE) ORDER BY 1;",
				Expected: []sql.Row{{1}},
			},
		},
	},
	{
		// Like MySQL, the tables that back a FULLTEXT index aren't listed as tables of the database.
		Name: "FULLTEXT index tables aren't listed",
		SetUpScript: []string{
			"CREATE TABLE doc (id INT PRIMARY KEY, title VARCHAR(100), body TEXT, FULLTEXT ft_body (body));",
			"CREATE TABLE other (id INT PRIMARY KEY);",
			"INSERT INTO doc VALUES (1, 'one', 'alpha beta'), (2, 'two', 'gamma delta');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "SHOW TABLES;",
				Expected: []sql.Row{{"doc"}, {"other"}},
			},
			{
				Query:    "SHOW FULL TABLES;",
				Expected: []sql.Row{{"doc", "BASE TABLE"}, {"other", "BASE TABLE"}},
			},
			{
				Query:    "SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() ORDER BY 1;",
				Expected: []sql.Row{{"doc"}, {"other"}},
			},
			{
				Query:    "SELECT DISTINCT table_name FROM information_schema.columns WHERE table_schema = DATABASE() ORDER BY 1;",
				Expected: []sql.Row{{"doc"}, {"other"}},
			},
			{
				Query:    "SELECT id FROM doc WHERE MATCH(body) AGAINST ('gamma');",
				Expected: []sql.Row{{2}},
			},
			{
				Query:    "ALTER TABLE doc ADD FULLTEXT ft_title (title);",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:    "SHOW TABLES;",
				Expected: []sql.Row{{"doc"}, {"other"}},
			},
			{
				Query:    "SELECT id FROM doc WHERE MATCH(title) AGAINST ('one');",
				Expected: []sql.Row{{1}},
			},
			{
				Query:    "ALTER TABLE doc DROP INDEX ft_body;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:    "SHOW TABLES;",
				Expected: []sql.Row{{"doc"}, {"other"}},
			},
		},
	},
	{
		Name: "Basic matching 1 PK",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT pk, v1 FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi"}},
			},
			{
				Query:              "SELECT v1, v2 FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{"ghi", "jkl"}},
			},
			{
				Query:              "SELECT pk, v1, v2 FROM test WHERE MATCH(v2, v1) AGAINST ('jkl');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT pk, v2 FROM test WHERE MATCH(v2, v1) AGAINST ('jkl');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "jkl"}},
			},
			{
				Query:              "SELECT v1 FROM test WHERE MATCH(v2, v1) AGAINST ('jkl');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{"ghi"}},
			},
			{
				Query:              "SELECT v2 FROM test WHERE MATCH(v2, v1) AGAINST ('jkl');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{"jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl') = 0;",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{uint64(1), "abc", "def pqr"}, {uint64(3), "mno", "mno"}, {uint64(4), "stu vwx", "xyz zyx yzx"}, {uint64(5), "ghs", "mno shg"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl') > 0;",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}, {uint64(3), "mno", "mno"}, {uint64(5), "ghs", "mno shg"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno') AND pk = 3;",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(3), "mno", "mno"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno') OR pk = 1;",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{uint64(1), "abc", "def pqr"}, {uint64(2), "ghi", "jkl"}, {uint64(3), "mno", "mno"}, {uint64(5), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "Basic matching 1 UK",
		SetUpScript: []string{
			"CREATE TABLE test (uk BIGINT UNSIGNED NOT NULL UNIQUE, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT uk, v1 FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi"}},
			},
			{
				Query:              "SELECT uk, v2, v1 FROM test WHERE MATCH(v2, v1) AGAINST ('jkl');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "jkl", "ghi"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}, {uint64(3), "mno", "mno"}, {uint64(5), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "Basic matching No Keys",
		SetUpScript: []string{
			"CREATE TABLE test (v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES ('abc', 'def pqr'), ('ghi', 'jkl'), ('mno', 'mno'), ('stu vwx', 'xyz zyx yzx'), ('ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"ghi", "jkl"}},
			},
			{
				Query:              "SELECT v1 FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"ghi"}},
			},
			{
				Query:              "SELECT v2 FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"jkl"}},
			},
			{
				Query:              "SELECT v2, v1 FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"jkl", "ghi"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"ghi", "jkl"}, {"mno", "mno"}, {"ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "Basic matching 2 PKs",
		SetUpScript: []string{
			"CREATE TABLE test (pk1 BIGINT UNSIGNED, pk2 BIGINT UNSIGNED, v1 VARCHAR(200), v2 VARCHAR(200), PRIMARY KEY (pk1, pk2), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 1, 'abc', 'def pqr'), (2, 1, 'ghi', 'jkl'), (3, 1, 'mno', 'mno'), (4, 1, 'stu vwx', 'xyz zyx yzx'), (5, 1, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), uint64(1), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), uint64(1), "ghi", "jkl"}, {uint64(3), uint64(1), "mno", "mno"}, {uint64(5), uint64(1), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "Basic matching 2 PKs Reversed",
		SetUpScript: []string{
			"CREATE TABLE test (pk1 BIGINT UNSIGNED, pk2 BIGINT UNSIGNED, v1 VARCHAR(200), v2 VARCHAR(200), PRIMARY KEY (pk2, pk1), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 1, 'abc', 'def pqr'), (2, 1, 'ghi', 'jkl'), (3, 1, 'mno', 'mno'), (4, 1, 'stu vwx', 'xyz zyx yzx'), (5, 1, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), uint64(1), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), uint64(1), "ghi", "jkl"}, {uint64(3), uint64(1), "mno", "mno"}, {uint64(5), uint64(1), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "Basic matching 2 PKs Non-Sequential",
		SetUpScript: []string{
			"CREATE TABLE test (pk1 BIGINT UNSIGNED, v1 VARCHAR(200), pk2 BIGINT UNSIGNED, v2 VARCHAR(200), PRIMARY KEY (pk2, pk1), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 1, 'def pqr'), (2, 'ghi', 1, 'jkl'), (3, 'mno', 1, 'mno'), (4, 'stu vwx', 1, 'xyz zyx yzx'), (5, 'ghs', 1, 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", uint64(1), "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", uint64(1), "jkl"}, {uint64(3), "mno", uint64(1), "mno"}, {uint64(5), "ghs", uint64(1), "mno shg"}},
			},
		},
	},
	{
		Name: "Basic matching 2 UKs",
		SetUpScript: []string{
			"CREATE TABLE test (uk1 BIGINT UNSIGNED NOT NULL, uk2 BIGINT UNSIGNED NOT NULL, v1 VARCHAR(200), v2 VARCHAR(200), UNIQUE KEY (uk1, uk2), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 1, 'abc', 'def pqr'), (2, 1, 'ghi', 'jkl'), (3, 1, 'mno', 'mno'), (4, 1, 'stu vwx', 'xyz zyx yzx'), (5, 1, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), uint64(1), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT v2, uk2 FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{"jkl", uint64(1)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), uint64(1), "ghi", "jkl"}, {uint64(3), uint64(1), "mno", "mno"}, {uint64(5), uint64(1), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "Basic matching 2 UKs Reversed",
		SetUpScript: []string{
			"CREATE TABLE test (uk1 BIGINT UNSIGNED NOT NULL, uk2 BIGINT UNSIGNED NOT NULL, v1 VARCHAR(200), v2 VARCHAR(200), UNIQUE KEY (uk2, uk1), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 1, 'abc', 'def pqr'), (2, 1, 'ghi', 'jkl'), (3, 1, 'mno', 'mno'), (4, 1, 'stu vwx', 'xyz zyx yzx'), (5, 1, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), uint64(1), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), uint64(1), "ghi", "jkl"}, {uint64(3), uint64(1), "mno", "mno"}, {uint64(5), uint64(1), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "Basic matching 2 UKs Non-Sequential",
		SetUpScript: []string{
			"CREATE TABLE test (uk1 BIGINT UNSIGNED NOT NULL, v1 VARCHAR(200), uk2 BIGINT UNSIGNED NOT NULL, v2 VARCHAR(200), UNIQUE KEY (uk1, uk2), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 1, 'def pqr'), (2, 'ghi', 1, 'jkl'), (3, 'mno', 1, 'mno'), (4, 'stu vwx', 1, 'xyz zyx yzx'), (5, 'ghs', 1, 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", uint64(1), "jkl"}},
			},
			{
				Query:              "SELECT v2, uk2 FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{"jkl", uint64(1)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", uint64(1), "jkl"}, {uint64(3), "mno", uint64(1), "mno"}, {uint64(5), "ghs", uint64(1), "mno shg"}},
			},
		},
	},
	{
		Name: "Basic UPDATE and DELETE checks",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:    "UPDATE test SET v1 = 'rgb' WHERE pk = 2;",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 1, Info: plan.UpdateInfo{Matched: 1, Updated: 1}}}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('rgb');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "rgb", "jkl"}},
			},
			{
				Query:    "UPDATE test SET v2 = 'mno' WHERE pk = 2;",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 1, Info: plan.UpdateInfo{Matched: 1, Updated: 1}}}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "rgb", "mno"}, {uint64(3), "mno", "mno"}, {uint64(5), "ghs", "mno shg"}},
			},
			{
				Query:    "DELETE FROM test WHERE pk = 3;",
				Expected: []sql.Row{{types.NewOkResult(1)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "rgb", "mno"}, {uint64(5), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "NULL handling",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', NULL), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, NULL, NULL), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{ // Full-Text handles NULL values by ignoring them, meaning non-null values are still added to the document
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('abc');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(1), "abc", nil}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:    "UPDATE test SET v1 = NULL WHERE pk = 2;",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 1, Info: plan.UpdateInfo{Matched: 1, Updated: 1}}}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('jkl');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), nil, "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST (NULL);",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{},
			},
			{
				Query:              "SELECT pk, v1, v2, MATCH(v1, v2) AGAINST (NULL) FROM test;",
				CheckIndexedAccess: false,
				Expected: []sql.Row{
					{uint64(1), "abc", nil, float32(0)},
					{uint64(2), nil, "jkl", float32(0)},
					{uint64(3), "mno", "mno", float32(0)},
					{uint64(4), nil, nil, float32(0)},
					{uint64(5), "ghs", "mno shg", float32(0)},
				},
			},
			{
				Query:    "DROP INDEX idx ON test;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:    "ALTER TABLE test ADD FULLTEXT INDEX idx (v1, v2);",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
		},
	},
	{
		Name: "Collation handling",
		SetUpScript: []string{
			"CREATE TABLE test1 (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200) COLLATE utf8mb4_0900_bin, v2 VARCHAR(200) COLLATE utf8mb4_0900_bin, FULLTEXT idx (v1, v2));",
			"CREATE TABLE test2 (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200) COLLATE utf8mb4_0900_ai_ci, v2 VARCHAR(200) COLLATE utf8mb4_0900_ai_ci, FULLTEXT idx (v1, v2));",
			"INSERT INTO test1 VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
			"INSERT INTO test2 VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test1 WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test1 WHERE MATCH(v2, v1) AGAINST ('jkl') = 0;",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{uint64(1), "abc", "def pqr"}, {uint64(3), "mno", "mno"}, {uint64(4), "stu vwx", "xyz zyx yzx"}, {uint64(5), "ghs", "mno shg"}},
			},
			{
				Query:              "SELECT * FROM test1 WHERE MATCH(v2, v1) AGAINST ('jkl mno') AND pk = 3;",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{uint64(3), "mno", "mno"}},
			},
			{
				Query:              "SELECT * FROM test1 WHERE MATCH(v1, v2) AGAINST ('GHI');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{},
			},
			{
				Query:              "SELECT * FROM test1 WHERE MATCH(v2, v1) AGAINST ('JKL') = 0;",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{uint64(1), "abc", "def pqr"}, {uint64(2), "ghi", "jkl"}, {uint64(3), "mno", "mno"}, {uint64(4), "stu vwx", "xyz zyx yzx"}, {uint64(5), "ghs", "mno shg"}},
			},
			{
				Query:              "SELECT * FROM test1 WHERE MATCH(v2, v1) AGAINST ('JKL MNO') AND pk = 3;",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{},
			},
			{
				Query:              "SELECT * FROM test2 WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test2 WHERE MATCH(v2, v1) AGAINST ('jkl') = 0;",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{uint64(1), "abc", "def pqr"}, {uint64(3), "mno", "mno"}, {uint64(4), "stu vwx", "xyz zyx yzx"}, {uint64(5), "ghs", "mno shg"}},
			},
			{
				Query:              "SELECT * FROM test2 WHERE MATCH(v2, v1) AGAINST ('jkl mno') AND pk = 3;",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(3), "mno", "mno"}},
			},
			{
				Query:              "SELECT * FROM test2 WHERE MATCH(v1, v2) AGAINST ('GHI');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test2 WHERE MATCH(v2, v1) AGAINST ('JKL') = 0;",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{uint64(1), "abc", "def pqr"}, {uint64(3), "mno", "mno"}, {uint64(4), "stu vwx", "xyz zyx yzx"}, {uint64(5), "ghs", "mno shg"}},
			},
			{
				Query:              "SELECT * FROM test2 WHERE MATCH(v2, v1) AGAINST ('JKL MNO') AND pk = 3;",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(3), "mno", "mno"}},
			},
		},
	},
	{ // We should not have many relevancy tests since the values are subject to change if/when the algorithm gets updated
		Name: "Relevancy Ordering",
		SetUpScript: []string{
			"CREATE TABLE test (pk INT PRIMARY KEY, doc TEXT, FULLTEXT idx (doc)) COLLATE=utf8mb4_general_ci;",
			"INSERT INTO test VALUES (2, 'g hhhh aaaab ooooo aaaa'), (1, 'bbbb ff cccc ddd eee'), (4, 'AAAA aaaa aaaac aaaa Aaaa aaaa'), (3, 'aaaA ff j kkkk llllllll');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query: "SELECT MATCH(doc) AGAINST('aaaa') AS relevance FROM test ORDER BY relevance DESC;",
				Expected: []sql.Row{
					{float32(5.9636202)},
					{float32(4.0278959)},
					{float32(3.3721533)},
					{float32(0)},
				},
			},
			{
				Query: "SELECT MATCH(doc) AGAINST('aaaa') AS relevance, pk FROM test ORDER BY relevance DESC;",
				Expected: []sql.Row{
					{float32(5.9636202), int32(4)},
					{float32(4.0278959), int32(2)},
					{float32(3.3721533), int32(3)},
					{float32(0), int32(1)},
				},
			},
			{
				Query: "SELECT pk, MATCH(doc) AGAINST('aaaa') AS relevance FROM test ORDER BY relevance ASC;",
				Expected: []sql.Row{
					{int32(1), float32(0)},
					{int32(3), float32(3.3721533)},
					{int32(2), float32(4.0278959)},
					{int32(4), float32(5.9636202)},
				},
			},
			{
				Query: "SELECT pk, doc, MATCH(doc) AGAINST('aaaa') AS relevance FROM test ORDER BY relevance DESC;",
				Expected: []sql.Row{
					{int32(4), "AAAA aaaa aaaac aaaa Aaaa aaaa", float32(5.9636202)},
					{int32(2), "g hhhh aaaab ooooo aaaa", float32(4.0278959)},
					{int32(3), "aaaA ff j kkkk llllllll", float32(3.3721533)},
					{int32(1), "bbbb ff cccc ddd eee", float32(0)},
				},
			},
			{
				Query: "SELECT pk, doc, MATCH(doc) AGAINST('aaaa') AS relevance FROM test ORDER BY relevance ASC;",
				Expected: []sql.Row{
					{int32(1), "bbbb ff cccc ddd eee", float32(0)},
					{int32(3), "aaaA ff j kkkk llllllll", float32(3.3721533)},
					{int32(2), "g hhhh aaaab ooooo aaaa", float32(4.0278959)},
					{int32(4), "AAAA aaaa aaaac aaaa Aaaa aaaa", float32(5.9636202)},
				},
			},
			{
				Query: "SELECT pk FROM test ORDER BY MATCH(doc) AGAINST('aaaa') DESC;",
				Expected: []sql.Row{
					{int32(4)},
					{int32(2)},
					{int32(3)},
					{int32(1)},
				},
			},
			{
				Query: "SELECT pk, doc FROM test ORDER BY MATCH(doc) AGAINST('aaaa') ASC;",
				Expected: []sql.Row{
					{int32(1), "bbbb ff cccc ddd eee"},
					{int32(3), "aaaA ff j kkkk llllllll"},
					{int32(2), "g hhhh aaaab ooooo aaaa"},
					{int32(4), "AAAA aaaa aaaac aaaa Aaaa aaaa"},
				},
			},
			{
				Query: "SELECT 1 FROM test ORDER BY MATCH(doc) AGAINST('aaaa') DESC;",
				Expected: []sql.Row{
					{int32(1)},
					{int32(1)},
					{int32(1)},
					{int32(1)},
				},
			},
			{
				Query: "SELECT pk, MATCH(doc) AGAINST('aaaa') AS relevance FROM test HAVING relevance > 4 ORDER BY relevance DESC;",
				Expected: []sql.Row{
					{int32(4), float32(5.9636202)},
					{int32(2), float32(4.0278959)},
				},
			},
			{ // Test with an added column to ensure that unnecessary columns do not affect the results
				Query:    "ALTER TABLE test ADD COLUMN extracol INT DEFAULT 7;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query: "SELECT pk FROM test ORDER BY MATCH(doc) AGAINST('aaaa') DESC;",
				Expected: []sql.Row{
					{int32(4)},
					{int32(2)},
					{int32(3)},
					{int32(1)},
				},
			},
			{ // Drop the primary key to ensure that results are still consistent without a primary key
				Query:    "ALTER TABLE test DROP PRIMARY KEY;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query: "SELECT pk FROM test ORDER BY MATCH(doc) AGAINST('aaaa') ASC;",
				Expected: []sql.Row{
					{int32(1)},
					{int32(3)},
					{int32(2)},
					{int32(4)},
				},
			},
			{
				Query: "SELECT pk, MATCH(doc) AGAINST('aaaa') AS relevance FROM test ORDER BY relevance DESC;",
				Expected: []sql.Row{
					{int32(4), float32(5.9636202)},
					{int32(2), float32(4.0278959)},
					{int32(3), float32(3.3721533)},
					{int32(1), float32(0)},
				},
			},
		},
	},
	{
		Name: "CREATE INDEX before insertions",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200));",
			"CREATE FULLTEXT INDEX idx ON test (v1, v2);",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}, {uint64(3), "mno", "mno"}, {uint64(5), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "CREATE INDEX after insertions",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
			"CREATE FULLTEXT INDEX idx ON test (v1, v2);",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}, {uint64(3), "mno", "mno"}, {uint64(5), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "ALTER TABLE CREATE INDEX before insertions",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200));",
			"ALTER TABLE test ADD FULLTEXT INDEX idx (v1, v2);",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}, {uint64(3), "mno", "mno"}, {uint64(5), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "ALTER TABLE CREATE INDEX after insertions",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
			"ALTER TABLE test ADD FULLTEXT INDEX idx (v1, v2);",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('jkl mno');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}, {uint64(3), "mno", "mno"}, {uint64(5), "ghs", "mno shg"}},
			},
		},
	},
	{
		Name: "DROP INDEX",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:    "DROP INDEX idx ON test;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				ExpectedErr:        sql.ErrNoFullTextIndexFound,
			},
		},
	},
	{
		Name: "ALTER TABLE DROP INDEX",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
			"CREATE FULLTEXT INDEX idx ON test (v1, v2);",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:    "ALTER TABLE test DROP INDEX idx;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				ExpectedErr:        sql.ErrNoFullTextIndexFound,
			},
		},
	},
	{
		Name: "ALTER TABLE ADD COLUMN",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "ALTER TABLE test ADD COLUMN v3 FLOAT DEFAULT 7 FIRST;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{float32(7), uint64(2), "ghi", "jkl"}},
			},
		},
	},
	{
		Name: "ALTER TABLE MODIFY COLUMN not used by index",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), v3 BIGINT UNSIGNED, FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr', 7), (2, 'ghi', 'jkl', 7), (3, 'mno', 'mno', 7), (4, 'stu vwx', 'xyz zyx yzx', 7), (5, 'ghs', 'mno shg', 7);",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "ALTER TABLE test MODIFY COLUMN v3 FLOAT AFTER pk;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), float32(7), "ghi", "jkl"}},
			},
		},
	},
	{
		Name: "ALTER TABLE MODIFY COLUMN used by index to valid type",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "ALTER TABLE test MODIFY COLUMN v2 TEXT;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
		},
	},
	{
		Name: "ALTER TABLE MODIFY COLUMN used by index to invalid type",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:       "ALTER TABLE test MODIFY COLUMN v2 VARBINARY(200);",
				ExpectedErr: sql.ErrFullTextInvalidColumnType,
			},
		},
	},
	{
		Name: "ALTER TABLE DROP COLUMN not used by index",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), v3 BIGINT UNSIGNED, FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr', 7), (2, 'ghi', 'jkl', 7), (3, 'mno', 'mno', 7), (4, 'stu vwx', 'xyz zyx yzx', 7), (5, 'ghs', 'mno shg', 7);",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "ALTER TABLE test DROP COLUMN v3;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
		},
	},
	{
		Name: "ALTER TABLE DROP COLUMN used by index",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), v3 VARCHAR(200), FULLTEXT idx1 (v1, v2), FULLTEXT idx2 (v2), FULLTEXT idx3 (v2, v3));",
			"INSERT INTO test VALUES (1, 'abc', 'def', 'ghi');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('abc');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(1), "abc", "def", "ghi"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2) AGAINST ('def');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(1), "abc", "def", "ghi"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v3) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(1), "abc", "def", "ghi"}},
			},
			{
				Query:    "SHOW CREATE TABLE test;",
				Expected: []sql.Row{{"test", "CREATE TABLE `test` (\n  `pk` bigint unsigned NOT NULL,\n  `v1` varchar(200),\n  `v2` varchar(200),\n  `v3` varchar(200),\n  PRIMARY KEY (`pk`),\n  FULLTEXT KEY `idx1` (`v1`,`v2`),\n  FULLTEXT KEY `idx2` (`v2`),\n  FULLTEXT KEY `idx3` (`v2`,`v3`)\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin"}},
			},
			{
				Query:    "ALTER TABLE test DROP COLUMN v2;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('abc');",
				CheckIndexedAccess: true,
				ExpectedErr:        sql.ErrColumnNotFound,
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2) AGAINST ('def');",
				CheckIndexedAccess: true,
				ExpectedErr:        sql.ErrColumnNotFound,
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v3) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				ExpectedErr:        sql.ErrColumnNotFound,
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1) AGAINST ('abc');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(1), "abc", "ghi"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v3) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(1), "abc", "ghi"}},
			},
			{
				Query:    "SHOW CREATE TABLE test;",
				Expected: []sql.Row{{"test", "CREATE TABLE `test` (\n  `pk` bigint unsigned NOT NULL,\n  `v1` varchar(200),\n  `v3` varchar(200),\n  PRIMARY KEY (`pk`),\n  FULLTEXT KEY `idx1` (`v1`),\n  FULLTEXT KEY `idx3` (`v3`)\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin"}},
			},
			{
				Query:    "ALTER TABLE test DROP COLUMN v3;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1) AGAINST ('abc');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(1), "abc"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v3) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				ExpectedErr:        sql.ErrColumnNotFound,
			},
			{
				Query:    "SHOW CREATE TABLE test;",
				Expected: []sql.Row{{"test", "CREATE TABLE `test` (\n  `pk` bigint unsigned NOT NULL,\n  `v1` varchar(200),\n  PRIMARY KEY (`pk`),\n  FULLTEXT KEY `idx1` (`v1`)\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin"}},
			},
		},
	},
	{
		Name: "ALTER TABLE ADD PRIMARY KEY",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "ALTER TABLE test ADD PRIMARY KEY (pk);",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
		},
	},
	{
		Name: "ALTER TABLE DROP PRIMARY KEY",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "ALTER TABLE test DROP PRIMARY KEY;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
		},
	},
	{
		Name: "ALTER TABLE DROP TABLE",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{ // This is mainly to check for a panic
				Query:    "DROP TABLE test;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
		},
	},
	{
		Name: "TRUNCATE TABLE",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED PRIMARY KEY, v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test VALUES (1, 'abc', 'def pqr'), (2, 'ghi', 'jkl'), (3, 'mno', 'mno'), (4, 'stu vwx', 'xyz zyx yzx'), (5, 'ghs', 'mno shg');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{{uint64(2), "ghi", "jkl"}},
			},
			{
				Query:    "TRUNCATE TABLE test;",
				Expected: []sql.Row{{types.NewOkResult(5)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: true,
				Expected:           []sql.Row{},
			},
		},
	},
	{
		Name: "No prefix needed for TEXT columns",
		Assertions: []ScriptTestAssertion{
			{
				Query:    "CREATE TABLE `film_text` (`film_id` SMALLINT NOT NULL, `title` VARCHAR(255) NOT NULL, `description` TEXT, PRIMARY KEY (`film_id`), FULLTEXT KEY `idx_title_description` (`title`,`description`));",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:    "CREATE TABLE other_table (pk BIGINT PRIMARY KEY, v1 TEXT);",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:    "ALTER TABLE other_table ADD FULLTEXT INDEX idx (v1);",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
		},
	},
	{
		Name: "Rename new table to match old table",
		SetUpScript: []string{
			"CREATE TABLE test1 (v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
			"INSERT INTO test1 VALUES ('abc', 'def');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "RENAME TABLE test1 TO test2;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test2 WHERE MATCH(v1, v2) AGAINST ('abc');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"abc", "def"}},
			},
			{
				Query:    "CREATE TABLE test1 (v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v2));",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:    "INSERT INTO test1 VALUES ('ghi', 'jkl');",
				Expected: []sql.Row{{types.NewOkResult(1)}},
			},
			{
				Query:              "SELECT * FROM test1 WHERE MATCH(v1, v2) AGAINST ('abc');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{},
			},
			{
				Query:              "SELECT * FROM test2 WHERE MATCH(v1, v2) AGAINST ('abc');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"abc", "def"}},
			},
			{
				Query:              "SELECT * FROM test1 WHERE MATCH(v1, v2) AGAINST ('jkl');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"ghi", "jkl"}},
			},
			{
				Query:              "SELECT * FROM test2 WHERE MATCH(v1, v2) AGAINST ('jkl');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{},
			},
		},
	},
	{
		Name: "Rename index",
		SetUpScript: []string{
			"CREATE TABLE test (v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v2, v1));",
			"INSERT INTO test VALUES ('abc', 'def');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "SHOW CREATE TABLE test;",
				Expected: []sql.Row{{"test", "CREATE TABLE `test` (\n  `v1` varchar(200),\n  `v2` varchar(200),\n  FULLTEXT KEY `idx` (`v2`,`v1`)\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin"}},
			},
			{
				Query:    "ALTER TABLE test RENAME INDEX idx TO new_idx;",
				Expected: []sql.Row{{types.NewOkResult(0)}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v1) AGAINST ('abc');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"abc", "def"}},
			},
			{
				Query:    "SHOW CREATE TABLE test;",
				Expected: []sql.Row{{"test", "CREATE TABLE `test` (\n  `v1` varchar(200),\n  `v2` varchar(200),\n  FULLTEXT KEY `new_idx` (`v2`,`v1`)\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin"}},
			},
		},
	},
	{
		Name: "Multiple overlapping indexes",
		SetUpScript: []string{
			"CREATE TABLE test (v1 TEXT, v2 VARCHAR(200), v3 MEDIUMTEXT, FULLTEXT idx1 (v1, v2), FULLTEXT idx2 (v1, v3), FULLTEXT idx3 (v2, v3));",
			"INSERT INTO test VALUES ('abc', 'def', 'ghi');",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query: "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('abc');",
				// TODO keyColumns are null type, blocks index access
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"abc", "def", "ghi"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('def');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"abc", "def", "ghi"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v2) AGAINST ('ghi');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v3) AGAINST ('abc');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"abc", "def", "ghi"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v3) AGAINST ('def');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v1, v3) AGAINST ('ghi');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"abc", "def", "ghi"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v3) AGAINST ('abc');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v3) AGAINST ('def');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"abc", "def", "ghi"}},
			},
			{
				Query:              "SELECT * FROM test WHERE MATCH(v2, v3) AGAINST ('ghi');",
				CheckIndexedAccess: false,
				Expected:           []sql.Row{{"abc", "def", "ghi"}},
			},
		},
	},
	{
		Name: "Duplicate column names",
		Assertions: []ScriptTestAssertion{
			{
				Query:       "CREATE TABLE test (v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v1, v1));",
				ExpectedErr: sql.ErrDuplicateColumn,
			},
		},
	},
	{
		Name: "References missing column",
		Assertions: []ScriptTestAssertion{
			{
				Query:       "CREATE TABLE test (v1 VARCHAR(200), v2 VARCHAR(200), FULLTEXT idx (v3));",
				ExpectedErr: sql.ErrKeyColumnDoesNotExist,
			},
		},
	},
	{
		Name: "Creating an index on an invalid type",
		Assertions: []ScriptTestAssertion{
			{
				Query:       "CREATE TABLE test (v1 VARCHAR(200), v2 BIGINT, FULLTEXT idx (v1, v2));",
				ExpectedErr: sql.ErrFullTextInvalidColumnType,
			},
		},
	},
	{
		Name: "Foreign keys ignore Full-Text indexes",
		SetUpScript: []string{
			"CREATE TABLE parent (pk BIGINT, v1 VARCHAR(200), FULLTEXT idx (v1));",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:       "CREATE TABLE child1 (pk BIGINT, v1 VARCHAR(200), FULLTEXT idx (v1), CONSTRAINT fk FOREIGN KEY (v1) REFERENCES parent(v1));",
				ExpectedErr: sql.ErrForeignKeyMissingReferenceIndex,
			},
			{
				Query:       "CREATE TABLE child2 (pk BIGINT, v1 VARCHAR(200), INDEX idx (v1), CONSTRAINT fk FOREIGN KEY (v1) REFERENCES parent(v1));",
				ExpectedErr: sql.ErrForeignKeyMissingReferenceIndex,
			},
		},
	},
	{
		Name: "Full-Text with autoincrement",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, v1 VARCHAR(200), PRIMARY KEY(pk), FULLTEXT idx (v1));",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "INSERT INTO test (v1) VALUES ('abc'), ('def');",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 2, InsertID: 1}}},
			},
			{
				Query:    "SELECT * FROM test;",
				Expected: []sql.Row{{uint64(1), "abc"}, {uint64(2), "def"}},
			},
		},
	},
	{
		Name: "Full-Text with default columns",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED NOT NULL DEFAULT '1', v1 VARCHAR(200) DEFAULT 'def', PRIMARY KEY(pk), FULLTEXT idx (v1));",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "INSERT INTO test (v1) VALUES ('abc');",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 1}}},
			},
			{
				Query:    "INSERT INTO test (pk, v1) VALUES (2, 'def');",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 1}}},
			},
			{
				Query:    "SELECT * FROM test;",
				Expected: []sql.Row{{uint64(1), "abc"}, {uint64(2), "def"}},
			},
			{
				Query:    "SELECT * FROM test WHERE MATCH(v1) AGAINST ('def');",
				Expected: []sql.Row{{uint64(2), "def"}},
			},
		},
	},
	{
		Name: "large tokens",
		SetUpScript: []string{
			"CREATE TABLE test (pk BIGINT UNSIGNED NOT NULL DEFAULT '1', v1 VARCHAR(200) DEFAULT 'def', PRIMARY KEY(pk), FULLTEXT idx (v1));",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "INSERT INTO test (v1) VALUES ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 1}}},
			},
			{
				Query:    "SELECT * FROM test WHERE MATCH(v1) AGAINST ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT * FROM test WHERE MATCH(v1) AGAINST ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');",
				Expected: []sql.Row{},
			},
			{
				Query:    "REPLACE INTO test (v1) VALUES ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 2}}},
			},
			{
				Query:    "SELECT * FROM test;",
				Expected: []sql.Row{{uint64(1), "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
			},
			{
				Query:    "SELECT * FROM test WHERE MATCH(v1) AGAINST ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');",
				Expected: []sql.Row{},
			},
			{
				Query:    "SELECT * FROM test WHERE MATCH(v1) AGAINST ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');",
				Expected: []sql.Row{},
			},
		},
	},
	{
		// https://github.com/dolthub/dolt/issues/10882
		Name: "REPLACE INTO/INSERT...ON DUPLICATE KEY UPDATE when words are in the same position",
		SetUpScript: []string{
			"CREATE TABLE t (id INT PRIMARY KEY, body LONGTEXT NOT NULL)",
			"CREATE FULLTEXT INDEX ft ON t(body)",
			"INSERT INTO t VALUES (1, 'hello world')",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "REPLACE INTO t VALUES (1, 'hello earth')",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 2}}},
			},
			{
				Query:    "select * from t",
				Expected: []sql.Row{{1, "hello earth"}},
			},
			{
				Query:    "INSERT INTO t VALUES (1, 'hello world') ON DUPLICATE KEY UPDATE body = VALUES(body)",
				Expected: []sql.Row{{types.OkResult{RowsAffected: 2}}},
			},
			{
				Query:    "select * from t",
				Expected: []sql.Row{{1, "hello world"}},
			},
		},
	},
	{
		// https://github.com/dolthub/dolt/issues/12175
		Name: "null fulltext index",
		SetUpScript: []string{
			"CREATE TABLE t (a VARCHAR(100), b INT, FULLTEXT INDEX fa(a), INDEX ib(b));",
			"INSERT INTO t VALUES ('alpha',1),('alpha',1),(NULL,2),('',3),('bravo',4),('alpha bravo',5);",
		},
		Assertions: []ScriptTestAssertion{
			{
				Query:    "SELECT COUNT(*) FROM t WHERE a IS NULL;",
				Expected: []sql.Row{{1}},
			},
			{
				Query:    "SELECT a FROM t WHERE a='alpha';",
				Expected: []sql.Row{{"alpha"}, {"alpha"}},
			},
		},
	},
}
