// Package mql is the explorer's row language: a source, an optional filter in
// braces and search words, as in
//
//	logs{service=api (level=warn or level=error)} "checkout failed"
//
// Parse reads a query, Compile turns it into one parameterized ClickHouse
// query, and Run reads a page of rows and a histogram for it.
//
// Every value reaches ClickHouse as a query parameter. Table and column names
// come only from the constants in fields.go, chosen by field names that were
// checked against them first.
package mql

import (
	"fmt"
	"strings"
)

// Error is a query that can't be run as written, or a request that can't be
// answered, with a stable code. Pos is the byte offset in the query it is
// about, or -1 when it isn't about the query's text.
type Error struct {
	Code    string
	Message string
	Pos     int
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// The codes.
const (
	EParse           = "E_PARSE"
	EUnknownSource   = "E_UNKNOWN_SOURCE"
	EUnknownField    = "E_UNKNOWN_FIELD"
	EBadValue        = "E_BAD_VALUE"
	ENotSupportedYet = "E_NOT_SUPPORTED_YET"
	ERange           = "E_RANGE"
	EPage            = "E_PAGE"
	ELimit           = "E_LIMIT"
)

// WRangeShortened starts the warning given when a range reaches past what is
// kept.
const WRangeShortened = "W_RANGE_SHORTENED"

func errorAt(code string, pos int, format string, a ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...), Pos: pos}
}

type tokenKind int

const (
	tEOF    tokenKind = iota
	tWord             // a bare word: a source, field, value or search word
	tString           // a "quoted" value or phrase, unescaped
	tLBrace
	tRBrace
	tLParen
	tRParen
	tComma
	tPipe
	tOp // = != =~ !~ > >= < <=
)

type token struct {
	kind tokenKind
	text string
	pos  int
}

// ops are the comparison operators, longest first.
var ops = []string{"!=", "=~", "!~", ">=", "<=", "=", ">", "<"}

// lex splits src into tokens. Inside braces a word stops at an operator or
// a bracket; outside them only at a space, a brace, a quote or a pipe, so a
// search word can hold any other character.
func lex(src string) ([]token, error) {
	var out []token
	depth := 0
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
			continue
		case c == '{':
			out = append(out, token{tLBrace, "{", i})
			depth++
			i++
			continue
		case c == '}':
			out = append(out, token{tRBrace, "}", i})
			if depth > 0 {
				depth--
			}
			i++
			continue
		case c == '|':
			out = append(out, token{tPipe, "|", i})
			i++
			continue
		case c == '"':
			s, n, err := lexString(src, i)
			if err != nil {
				return nil, err
			}
			out = append(out, token{tString, s, i})
			i = n
			continue
		}
		if depth > 0 {
			switch c {
			case '(':
				out = append(out, token{tLParen, "(", i})
				i++
				continue
			case ')':
				out = append(out, token{tRParen, ")", i})
				i++
				continue
			case ',':
				out = append(out, token{tComma, ",", i})
				i++
				continue
			}
			if op := opAt(src, i); op != "" {
				out = append(out, token{tOp, op, i})
				i += len(op)
				continue
			}
			if c == '!' || c == '~' {
				return nil, errorAt(EParse, i, "unexpected %q: the operators are =, !=, =~, !~, >, >=, < and <=", string(c))
			}
		}
		start := i
		for i < len(src) && !stops(src[i], depth > 0) {
			i++
		}
		out = append(out, token{tWord, src[start:i], start})
	}
	return append(out, token{tEOF, "", len(src)}), nil
}

func opAt(src string, i int) string {
	for _, op := range ops {
		if strings.HasPrefix(src[i:], op) {
			return op
		}
	}
	return ""
}

// stops is whether c ends a word.
func stops(c byte, inBraces bool) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '{', '}', '"', '|':
		return true
	}
	if !inBraces {
		return false
	}
	switch c {
	case '(', ')', ',', '=', '!', '<', '>', '~':
		return true
	}
	return false
}

// lexString reads the quoted string starting at src[at]: \" is a quote and
// \\ a backslash; any other backslash is kept, so a regex's \d stays \d.
func lexString(src string, at int) (string, int, error) {
	var b strings.Builder
	i := at + 1
	for i < len(src) {
		c := src[i]
		switch {
		case c == '"':
			return b.String(), i + 1, nil
		case c == '\\' && i+1 < len(src) && (src[i+1] == '"' || src[i+1] == '\\'):
			b.WriteByte(src[i+1])
			i += 2
		default:
			b.WriteByte(c)
			i++
		}
	}
	return "", 0, errorAt(EParse, at, "this quote isn't closed")
}
