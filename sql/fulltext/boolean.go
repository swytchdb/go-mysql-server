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

package fulltext

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/dolthub/go-mysql-server/sql"
)

// SearchQuery is the search string of a MATCH ... AGAINST, parsed into the terms that a document is matched against.
// It follows InnoDB, whose behavior is the reference for everything here.
//
// In boolean mode, the search string has these operators:
//
//	+term     the term must be present
//	-term     the term must not be present
//	term      the term is optional, and a document that has it ranks higher
//	>term     the term adds more to the rank of a document; <term adds less
//	~term     the term lowers the rank of a document that matches, and matches no document itself
//	term*     any word that begins with the term
//	"a b"     the words of the phrase, in that order with no word between them, in one column
//	"a b"@N   the words within N words of each other, in any order
//	( ... )   a group of terms, which the operators above apply to as a whole
//
// A term takes one operator at most, and an operator needs a term: anything else is a syntax error. A term is a run
// of characters other than spaces and operators, so it may hold several words (as "one.two" does); the operator of the
// term then applies to each of them.
//
// In natural language mode the search string has no operators: it is words and phrases, each of them optional.
//
// A search matches the words that are indexed (see IsIndexedWord), so a word that isn't, such as a stopword, is a word
// that no document has: required, it matches nothing; optional or excluded, it changes nothing. A phrase is matched
// against all of the words of a column, with the words that aren't indexed dropped from its ends only.
type SearchQuery struct {
	root      searchGroup
	collation sql.CollationID
	hasPhrase bool
}

// searchGroup is the terms of a search string, or of a parenthesized part of one.
type searchGroup struct {
	terms []searchTerm
}

type searchTermKind byte

const (
	searchTermKind_Word searchTermKind = iota
	searchTermKind_Prefix
	searchTermKind_Phrase
	searchTermKind_Proximity
	searchTermKind_Group
)

// searchTerm is one term of a search: a word, a word prefix, a phrase, a proximity search, or a group.
type searchTerm struct {
	group    *searchGroup
	prefix   string   // the term of a prefix search
	words    []uint64 // the collation hashes of the word, or of the words of a phrase or proximity search
	distance int      // the distance of a proximity search
	weight   float32
	kind     searchTermKind
	required bool
	excluded bool
	negated  bool // the term only lowers the rank of documents that other terms match
	never    bool // the term has no word that is indexed, so no document has it
}

type searchTokenKind byte

const (
	searchToken_End searchTokenKind = iota
	searchToken_Operator
	searchToken_Term
	searchToken_Number
	searchToken_Text
)

type searchToken struct {
	text string
	kind searchTokenKind
}

// String returns the token as an error of the search string's syntax names it.
func (t searchToken) String() string {
	switch t.kind {
	case searchToken_Operator:
		return "'" + t.text + "'"
	case searchToken_Term:
		return "FTS_TERM"
	case searchToken_Number:
		return "FTS_NUMB"
	case searchToken_Text:
		return "FTS_TEXT"
	default:
		return "$end"
	}
}

const (
	booleanOperators = "*()+-<>~@"
	// A term ends at one of these characters. A tab doesn't end a term, it only separates terms where one starts.
	booleanTermEnd  = "\" \n%" + booleanOperators
	naturalTermEnd  = "\" \n%"
	prefixOperators = "+-~<>"
)

// lexSearch splits a search string into tokens, as the lexers of InnoDB do: in boolean mode, operators, numbers,
// terms and quoted text; in natural language mode, terms and quoted text.
func lexSearch(query string, boolean bool) []searchToken {
	termEnd := naturalTermEnd
	if boolean {
		termEnd = booleanTermEnd
	}
	var tokens []searchToken
	for pos := 0; pos < len(query); {
		// The longest match wins, and of matches of one length the first of: whitespace, operator, number, term, text
		whitespace := 0
		for pos+whitespace < len(query) && (query[pos+whitespace] == ' ' || query[pos+whitespace] == '\t') {
			whitespace++
		}
		number := 0
		for boolean && pos+number < len(query) && query[pos+number] >= '0' && query[pos+number] <= '9' {
			number++
		}
		term := 0
		for pos+term < len(query) && !strings.ContainsRune(termEnd, rune(query[pos+term])) {
			term++
		}
		text := 0
		if query[pos] == '"' {
			if end := strings.IndexAny(query[pos+1:], "\"\n"); end >= 0 && query[pos+1+end] == '"' {
				text = end + 2
			}
		}
		switch {
		case term > whitespace && term > number:
			tokens = append(tokens, searchToken{kind: searchToken_Term, text: query[pos : pos+term]})
			pos += term
		case whitespace > 0:
			pos += whitespace
		case boolean && strings.IndexByte(booleanOperators, query[pos]) >= 0:
			tokens = append(tokens, searchToken{kind: searchToken_Operator, text: query[pos : pos+1]})
			pos++
		case number > 0:
			tokens = append(tokens, searchToken{kind: searchToken_Number, text: query[pos : pos+number]})
			pos += number
		case text > 0:
			tokens = append(tokens, searchToken{kind: searchToken_Text, text: query[pos+1 : pos+text-1]})
			pos += text
		default:
			// A character that starts no token, such as a quote that isn't closed, is skipped
			pos++
		}
	}
	return tokens
}

// ParseBooleanQuery parses the search string of an IN BOOLEAN MODE search over columns that have the given collation.
func ParseBooleanQuery(ctx *sql.Context, collation sql.CollationID, query string) (*SearchQuery, error) {
	return parseSearchQuery(collation, lexSearch(query, true))
}

// ParseNaturalLanguageQuery parses the search string of an IN NATURAL LANGUAGE MODE search over columns that have the
// given collation.
func ParseNaturalLanguageQuery(ctx *sql.Context, collation sql.CollationID, query string) (*SearchQuery, error) {
	return parseSearchQuery(collation, lexSearch(query, false))
}

// IsNaturalLanguageWords returns whether an IN NATURAL LANGUAGE MODE search string is words alone, in which case the
// documents it matches are those that have one of its words.
func IsNaturalLanguageWords(query string) bool {
	for _, token := range lexSearch(query, false) {
		if token.kind == searchToken_Text {
			return false
		}
	}
	return true
}

func parseSearchQuery(collation sql.CollationID, tokens []searchToken) (*SearchQuery, error) {
	p := searchParser{collation: collation, tokens: tokens}
	root, err := p.parseGroup(0)
	if err != nil {
		return nil, err
	}
	return &SearchQuery{root: root, collation: collation, hasPhrase: p.hasPhrase}, nil
}

type searchParser struct {
	tokens    []searchToken
	pos       int
	collation sql.CollationID
	hasPhrase bool
}

func (p *searchParser) peek() searchToken {
	if p.pos >= len(p.tokens) {
		return searchToken{kind: searchToken_End}
	}
	return p.tokens[p.pos]
}

func (p *searchParser) isOperator(operators string) bool {
	token := p.peek()
	return token.kind == searchToken_Operator && strings.Contains(operators, token.text)
}

func (p *searchParser) unexpected(expecting string) error {
	message := "syntax error, unexpected " + p.peek().String()
	if expecting != "" {
		message += ", expecting " + expecting
	}
	return sql.ErrSyntaxError.New(message)
}

// parseGroup parses terms up to the end of the search string or, for a nested group, its closing parenthesis.
func (p *searchParser) parseGroup(depth int) (searchGroup, error) {
	var group searchGroup
	for {
		token := p.peek()
		if token.kind == searchToken_End {
			if depth > 0 {
				return searchGroup{}, p.unexpected("")
			}
			return group, nil
		}
		if p.isOperator(")") {
			if depth == 0 {
				return searchGroup{}, p.unexpected("$end")
			}
			p.pos++
			return group, nil
		}

		// A term has one operator before it at most
		term := searchTerm{weight: 1}
		hasPrefix := p.isOperator(prefixOperators)
		if hasPrefix {
			switch token.text {
			case "+":
				term.required = true
			case "-":
				term.excluded = true
			case "~":
				term.negated = true
				term.weight = -1
			case ">":
				term.weight = 1.5
			case "<":
				term.weight = 1 / 1.5
			}
			p.pos++
		}

		token = p.peek()
		switch {
		case p.isOperator("("):
			p.pos++
			sub, err := p.parseGroup(depth + 1)
			if err != nil {
				return searchGroup{}, err
			}
			// An empty group is no term at all
			if len(sub.terms) > 0 {
				term.kind = searchTermKind_Group
				term.group = &sub
				group.terms = append(group.terms, term)
			}
		case token.kind == searchToken_Text:
			p.pos++
			distance := -1
			if p.isOperator("@") {
				p.pos++
				if p.peek().kind != searchToken_Number {
					return searchGroup{}, p.unexpected("FTS_NUMB")
				}
				// A distance that is out of range is one that every document is within
				parsed, err := strconv.Atoi(p.peek().text)
				if err != nil {
					parsed = int(^uint(0) >> 1)
				}
				distance = parsed
				p.pos++
			}
			// Quotes with nothing between them are no term at all
			if len(token.text) == 0 {
				continue
			}
			if err := p.setPhrase(&term, token.text, distance); err != nil {
				return searchGroup{}, err
			}
			group.terms = append(group.terms, term)
		case p.isOperator("*") || token.kind == searchToken_Term || token.kind == searchToken_Number:
			// Asterisks before a term mean nothing
			for p.isOperator("*") {
				p.pos++
			}
			token = p.peek()
			if token.kind != searchToken_Term && token.kind != searchToken_Number {
				return searchGroup{}, p.unexpected("FTS_TERM or FTS_NUMB or '*'")
			}
			p.pos++
			isPrefix := p.isOperator("*")
			if isPrefix {
				p.pos++
			}
			terms, err := p.wordTerms(term, token.text, isPrefix)
			if err != nil {
				return searchGroup{}, err
			}
			group.terms = append(group.terms, terms...)
		case hasPrefix:
			return searchGroup{}, p.unexpected("")
		default:
			return searchGroup{}, p.unexpected("$end")
		}
	}
}

// wordTerms returns the terms for the words of the text of a term, each of them with the operator of |term|. The
// first word of the text is a term whatever its length is, the words after it only when they aren't too short. The
// asterisk of a prefix search applies to the last word.
func (p *searchParser) wordTerms(term searchTerm, text string, isPrefix bool) ([]searchTerm, error) {
	var words []string
	for _, word := range rawWords(text) {
		length := utf8.RuneCountInString(word.Word)
		if length > maxWordLength || (len(words) > 0 && length < minWordLength) {
			continue
		}
		words = append(words, word.Word)
	}
	// InnoDB loses the operator that excludes a term when the term has several words: the term then changes nothing
	if len(words) > 1 && term.excluded {
		return nil, nil
	}
	terms := make([]searchTerm, len(words))
	for i, word := range words {
		terms[i] = term
		if isPrefix && i == len(words)-1 {
			terms[i].kind = searchTermKind_Prefix
			terms[i].prefix = word
			continue
		}
		terms[i].kind = searchTermKind_Word
		if !IsIndexedWord(word) {
			terms[i].never = true
			continue
		}
		hash, err := p.collation.HashToUint(word)
		if err != nil {
			return nil, err
		}
		terms[i].words = []uint64{hash}
	}
	return terms, nil
}

// setPhrase makes |term| the search for the quoted text given: a proximity search when it has a distance, which is
// negative when it has none, and a phrase search otherwise.
func (p *searchParser) setPhrase(term *searchTerm, text string, distance int) error {
	p.hasPhrase = true
	words := rawWords(text)
	// The words that aren't indexed are dropped from the ends of a phrase, and stay between its other words
	first, last := 0, len(words)
	for first < last && !IsIndexedWord(words[first].Word) {
		first++
	}
	for last > first && !IsIndexedWord(words[last-1].Word) {
		last--
	}
	words = words[first:last]
	if len(words) == 0 {
		term.kind = searchTermKind_Phrase
		term.never = true
		return nil
	}

	if distance > 0 {
		// A proximity search is for the indexed words of the text, each of them once
		term.kind = searchTermKind_Proximity
		term.distance = distance
		seen := make(map[uint64]struct{})
		for _, word := range words {
			if !IsIndexedWord(word.Word) {
				continue
			}
			hash, err := p.collation.HashToUint(word.Word)
			if err != nil {
				return err
			}
			if _, ok := seen[hash]; !ok {
				seen[hash] = struct{}{}
				term.words = append(term.words, hash)
			}
		}
		return nil
	}

	term.kind = searchTermKind_Phrase
	for _, word := range words {
		hash, err := p.collation.HashToUint(word.Word)
		if err != nil {
			return err
		}
		term.words = append(term.words, hash)
	}
	return nil
}

// HasPhrase returns whether the search has quoted text, which is matched against the words of a document in the order
// they have there.
func (q *SearchQuery) HasPhrase() bool {
	return q.hasPhrase
}

// SearchDocument is a document, in the form that a SearchQuery matches against.
type SearchDocument struct {
	indexed  map[uint64]uint32 // the number of times the document has each indexed word
	words    []string          // the indexed words, for prefix searches
	columns  [][]uint64        // every word of each column, in order
	sequence []uint64          // every word of the document, in order
}

// NewSearchDocument returns the document made of the values given, which are the values that a row has in the
// columns of a Full-Text index.
func NewSearchDocument(ctx *sql.Context, collation sql.CollationID, colVals ...interface{}) (*SearchDocument, error) {
	doc := &SearchDocument{
		indexed: make(map[uint64]uint32),
		columns: make([][]uint64, 0, len(colVals)),
	}
	for _, colVal := range colVals {
		colVal, err := sql.UnwrapAny(ctx, colVal)
		if err != nil {
			return nil, err
		}
		var text string
		switch v := colVal.(type) {
		case string:
			text = v
		case []byte:
			text = string(v)
		case nil:
			continue
		default:
			return nil, fmt.Errorf("Full-Text search has encountered an unexpected type: %T", colVal)
		}
		words := rawWords(text)
		column := make([]uint64, len(words))
		for i, word := range words {
			hash, err := collation.HashToUint(word.Word)
			if err != nil {
				return nil, err
			}
			column[i] = hash
			if IsIndexedWord(word.Word) {
				doc.indexed[hash]++
				doc.words = append(doc.words, word.Word)
			}
		}
		doc.columns = append(doc.columns, column)
		doc.sequence = append(doc.sequence, column...)
	}
	return doc, nil
}

// Relevancy returns the rank of the document for this search, which is greater than zero when the document matches
// and zero when it doesn't. The rank orders the matches of one search; it isn't the value that MySQL computes.
func (q *SearchQuery) Relevancy(doc *SearchDocument) (float32, error) {
	matched, rank, err := q.matchGroup(&q.root, doc)
	if err != nil || !matched {
		return 0, err
	}
	// A term that lowers the rank doesn't make a document that matches into one that doesn't
	if rank < 0.01 {
		rank = 0.01
	}
	return rank, nil
}

// matchGroup returns whether the document matches the terms of the group, and the rank its terms add up to.
func (q *SearchQuery) matchGroup(group *searchGroup, doc *SearchDocument) (matched bool, rank float32, err error) {
	hasRequired, hasOptionalMatch := false, false
	for i := range group.terms {
		term := &group.terms[i]
		found, termRank, err := q.matchTerm(term, doc)
		if err != nil {
			return false, 0, err
		}
		switch {
		case term.excluded:
			if found {
				return false, 0, nil
			}
		case term.required:
			if !found {
				return false, 0, nil
			}
			hasRequired = true
			rank += termRank * term.weight
		case found:
			hasOptionalMatch = hasOptionalMatch || !term.negated
			rank += termRank * term.weight
		}
	}
	// Without a required term, one of the optional terms has to be present. Terms that exclude match nothing alone.
	return hasRequired || hasOptionalMatch, rank, nil
}

// matchTerm returns whether the document has the term, and the rank of the term before its weight is applied.
func (q *SearchQuery) matchTerm(term *searchTerm, doc *SearchDocument) (found bool, rank float32, err error) {
	if term.never {
		return false, 0, nil
	}
	switch term.kind {
	case searchTermKind_Group:
		return q.matchGroup(term.group, doc)
	case searchTermKind_Prefix:
		count, err := q.countPrefix(term.prefix, doc)
		return count > 0, float32(count), err
	case searchTermKind_Word:
		count := doc.indexed[term.words[0]]
		return count > 0, float32(count), nil
	case searchTermKind_Proximity:
		if isWithinDistance(term.words, term.distance, doc.sequence) {
			return true, 1, nil
		}
		return false, 0, nil
	default:
		count := 0
		for _, column := range doc.columns {
			count += countPhrase(term.words, column)
		}
		return count > 0, float32(count), nil
	}
}

// countPhrase returns the number of times that the words given follow each other in the words of a column.
func countPhrase(phrase []uint64, column []uint64) (count int) {
	for start := 0; start+len(phrase) <= len(column); start++ {
		isPhrase := true
		for i, hash := range phrase {
			if column[start+i] != hash {
				isPhrase = false
				break
			}
		}
		if isPhrase {
			count++
		}
	}
	return count
}

// isWithinDistance returns whether the words of a document have a run of no more than |distance| words that has
// every one of the words given.
func isWithinDistance(words []uint64, distance int, sequence []uint64) bool {
	needed := make(map[uint64]int, len(words))
	for _, word := range words {
		needed[word] = 0
	}
	// The shortest run that ends at each word of the document and has all of the words
	missing := len(needed)
	start := 0
	for end, word := range sequence {
		if count, ok := needed[word]; ok {
			if count == 0 {
				missing--
			}
			needed[word] = count + 1
		}
		for missing == 0 {
			if end-start+1 <= distance {
				return true
			}
			if count, ok := needed[sequence[start]]; ok {
				if count == 1 {
					missing++
				}
				needed[sequence[start]] = count - 1
			}
			start++
		}
	}
	return false
}

// countPrefix returns the number of indexed words of the document that begin with the prefix, compared as the
// collation compares whole words.
func (q *SearchQuery) countPrefix(prefix string, doc *SearchDocument) (count int, err error) {
	prefixHash, err := q.collation.HashToUint(prefix)
	if err != nil {
		return 0, err
	}
	prefixLen := utf8.RuneCountInString(prefix)
	for _, word := range doc.words {
		end, runes := 0, 0
		for end < len(word) && runes < prefixLen {
			_, size := utf8.DecodeRuneInString(word[end:])
			end += size
			runes++
		}
		if runes < prefixLen {
			continue
		}
		wordHash, err := q.collation.HashToUint(word[:end])
		if err != nil {
			return 0, err
		}
		if wordHash == prefixHash {
			count++
		}
	}
	return count, nil
}
