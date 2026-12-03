package mql

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Query is a parsed query: what it reads, what rows it keeps and the words
// those rows' text must hold.
type Query struct {
	Source string
	Filter Expr     // nil when the query has no filter
	Search string   // the search words, as one string
	Words  []string // the search words and phrases, each to be found
}

// Expr is a filter: an And, Or, Not or Cmp.
type Expr interface{ expr() }

// And keeps rows every term keeps.
type And struct{ Terms []Expr }

// Or keeps rows any term keeps.
type Or struct{ Terms []Expr }

// Not keeps rows its term doesn't.
type Not struct{ Term Expr }

// Cmp compares a field, or an @attribute when Attr, with a value.
type Cmp struct {
	Field    string
	Attr     bool
	Op       string
	Value    string
	Pos      int // the field's offset
	ValuePos int
}

func (And) expr() {}
func (Or) expr()  {}
func (Not) expr() {}
func (Cmp) expr() {}

// Parse reads a query. The grammar is
//
//	query  := source? filter? search*
//	source := "logs" | "build_logs" | "http"
//	filter := "{" or "}"
//	or     := and ( "or" and )*
//	and    := term ( ","? "and"? term )*
//	term   := "not" term | "(" or ")" | name op value
//	name   := field | "@" attribute
//	op     := "=" | "!=" | "=~" | "!~" | ">" | ">=" | "<" | "<="
//	value  := word | "quoted"
//	search := word | "quoted phrase"
//
// Words with no source search logs. A word is a source when it is one of
// the source names or is followed by a brace.
func Parse(src string) (*Query, error) {
	if len(src) > MaxQueryBytes {
		return nil, errorAt(EParse, MaxQueryBytes, "Queries can be at most 4 KB.")
	}
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	q := &Query{Source: SourceLogs}
	if t := p.peek(); t.kind == tWord && (p.at(1).kind == tLBrace || isSourceName(t.text)) {
		switch {
		case notYet[t.text]:
			return nil, errorAt(ENotSupportedYet, t.pos, "%s isn't collected yet. The sources are logs, build_logs and http.", t.text)
		case sources[t.text].table == "":
			return nil, errorAt(EUnknownSource, t.pos, "unknown source %s. The sources are logs, build_logs and http.", t.text)
		}
		q.Source = t.text
		p.next()
	}
	if p.peek().kind == tLBrace {
		open := p.next()
		if p.peek().kind == tRBrace {
			p.next()
		} else {
			f, err := p.or(q.Source)
			if err != nil {
				return nil, err
			}
			if t := p.peek(); t.kind != tRBrace {
				if t.kind == tEOF {
					return nil, errorAt(EParse, open.pos, "this brace isn't closed")
				}
				return nil, errorAt(EParse, t.pos, "unexpected %q in the filter", t.text)
			}
			p.next()
			q.Filter = f
		}
	}
	for {
		t := p.next()
		switch t.kind {
		case tEOF:
			q.Search = strings.Join(q.Words, " ")
			return q, nil
		case tPipe:
			return nil, errorAt(ENotSupportedYet, t.pos, "stages after | aren't supported yet")
		case tLBrace:
			return nil, errorAt(EParse, t.pos, "a query has one filter, in braces right after the source")
		case tRBrace:
			return nil, errorAt(EParse, t.pos, "this brace closes nothing")
		case tWord:
			if t.text == "rollup" {
				return nil, errorAt(ENotSupportedYet, t.pos, "rollup isn't supported yet; queries return rows")
			}
			if strings.Contains("+-*/", t.text) && len(t.text) == 1 && isSourceName(p.peek().text) && p.peek().kind == tWord {
				return nil, errorAt(ENotSupportedYet, t.pos, "arithmetic between queries isn't supported yet")
			}
			if len(q.Words) == MaxWords {
				return nil, errorAt(EParse, t.pos, "Queries can search for at most %d words.", MaxWords)
			}
			q.Words = append(q.Words, t.text)
		case tString:
			if len(q.Words) == MaxWords {
				return nil, errorAt(EParse, t.pos, "Queries can search for at most %d words.", MaxWords)
			}
			if t.text != "" {
				q.Words = append(q.Words, t.text)
			}
		default:
			return nil, errorAt(EParse, t.pos, "unexpected %q", t.text)
		}
	}
}

func isSourceName(s string) bool { return sources[s].table != "" || notYet[s] }

// The limits on a query's size, which keep parsing and compiling it, and the
// SQL it becomes, small.
const (
	MaxQueryBytes = 4 << 10
	MaxDepth      = 32  // nots and parentheses inside one another
	MaxTerms      = 100 // comparisons
	MaxWords      = 100 // search words and phrases
)

type parser struct {
	toks  []token
	i     int
	depth int // nots and parentheses open around the next term
	terms int // comparisons so far
}

// nest notes one more not or parenthesis open at t, refusing past MaxDepth.
func (p *parser) nest(t token) error {
	if p.depth++; p.depth > MaxDepth {
		return errorAt(EParse, t.pos, "Queries can nest not and parentheses at most %d deep.", MaxDepth)
	}
	return nil
}

func (p *parser) peek() token { return p.toks[p.i] }

func (p *parser) at(n int) token {
	if p.i+n < len(p.toks) {
		return p.toks[p.i+n]
	}
	return p.toks[len(p.toks)-1]
}

func (p *parser) next() token {
	t := p.toks[p.i]
	if t.kind != tEOF {
		p.i++
	}
	return t
}

// isKeyword is whether the next token is the bare keyword w, not a field named w.
func (p *parser) isKeyword(w string) bool {
	t := p.peek()
	return t.kind == tWord && t.text == w && p.at(1).kind != tOp
}

func (p *parser) or(src string) (Expr, error) {
	first, err := p.and(src)
	if err != nil {
		return nil, err
	}
	terms := []Expr{first}
	for p.isKeyword("or") {
		p.next()
		t, err := p.and(src)
		if err != nil {
			return nil, err
		}
		terms = append(terms, t)
	}
	if len(terms) == 1 {
		return first, nil
	}
	return Or{terms}, nil
}

func (p *parser) and(src string) (Expr, error) {
	var terms []Expr
	for {
		for p.peek().kind == tComma || p.isKeyword("and") {
			p.next()
		}
		switch t := p.peek(); {
		case t.kind == tRBrace, t.kind == tRParen, t.kind == tEOF, p.isKeyword("or"):
			if len(terms) == 0 {
				return nil, errorAt(EParse, t.pos, "expected a term like level=error")
			}
			if len(terms) == 1 {
				return terms[0], nil
			}
			return And{terms}, nil
		}
		t, err := p.term(src)
		if err != nil {
			return nil, err
		}
		terms = append(terms, t)
	}
}

func (p *parser) term(src string) (Expr, error) {
	t := p.peek()
	switch {
	case p.isKeyword("not"):
		if err := p.nest(p.next()); err != nil {
			return nil, err
		}
		inner, err := p.term(src)
		if err != nil {
			return nil, err
		}
		p.depth--
		return Not{inner}, nil
	case t.kind == tLParen:
		if err := p.nest(p.next()); err != nil {
			return nil, err
		}
		inner, err := p.or(src)
		if err != nil {
			return nil, err
		}
		p.depth--
		if c := p.peek(); c.kind != tRParen {
			if c.kind == tEOF || c.kind == tRBrace {
				return nil, errorAt(EParse, t.pos, "this parenthesis isn't closed")
			}
			return nil, errorAt(EParse, c.pos, "unexpected %q", c.text)
		}
		p.next()
		return inner, nil
	case t.kind != tWord:
		return nil, errorAt(EParse, t.pos, "expected a field name, not %q", t.text)
	}
	p.next()
	if p.terms++; p.terms > MaxTerms {
		return nil, errorAt(EParse, t.pos, "Queries can have at most %d comparisons.", MaxTerms)
	}
	c := Cmp{Field: t.text, Pos: t.pos}
	f, err := lookup(src, &c)
	if err != nil {
		return nil, err
	}
	op := p.peek()
	if op.kind != tOp {
		return nil, errorAt(EParse, op.pos, "expected an operator after %s, like =", t.text)
	}
	p.next()
	c.Op = op.text
	if !slices.Contains(takes[f.kind], c.Op) {
		return nil, errorAt(EBadValue, op.pos, "%s takes %s", t.text, strings.Join(takes[f.kind], ", "))
	}
	v := p.peek()
	if v.kind != tWord && v.kind != tString {
		return nil, errorAt(EParse, v.pos, "expected a value after %s%s", t.text, c.Op)
	}
	p.next()
	c.Value, c.ValuePos = v.text, v.pos
	if _, err := convert(f, c); err != nil {
		return nil, err
	}
	return c, nil
}

// lookup is the field c names in src; an @attribute fills in c.Attr.
func lookup(src string, c *Cmp) (field, error) {
	s := sources[src]
	if strings.HasPrefix(c.Field, "@") {
		if !s.attrs {
			return field{}, errorAt(EUnknownField, c.Pos, "%s has no attributes. Its fields are %s.", src, fieldList(src))
		}
		if len(c.Field) == 1 {
			return field{}, errorAt(EParse, c.Pos, "expected an attribute name after @")
		}
		c.Attr = true
		c.Field = c.Field[1:]
		return field{colAttributes, kAttr}, nil
	}
	f, ok := s.fields[c.Field]
	if !ok {
		return field{}, errorAt(EUnknownField, c.Pos, "%s has no field %s. Its fields are %s.", src, c.Field, fieldList(src))
	}
	return f, nil
}

// regexOps are the operators that take a regular expression.
func isRegex(op string) bool { return op == "=~" || op == "!~" }

// convert checks c's value for its field and returns it as the parameter
// it becomes: a string, uint64, float64, []string, or a status class. A
// service's or server's name is checked by Compile, against the scope.
func convert(f field, c Cmp) (any, error) {
	v := c.Value
	bad := func(format string, a ...any) (any, error) {
		return nil, errorAt(EBadValue, c.ValuePos, format, a...)
	}
	if isRegex(c.Op) {
		if _, err := regexp.Compile(v); err != nil {
			return bad("%q isn't a regular expression: %s", v, strings.TrimPrefix(err.Error(), "error parsing regexp: "))
		}
		return v, nil
	}
	switch f.kind {
	case kLevel:
		if !slices.Contains(levels, v) {
			return bad("level is debug, info, warn or error")
		}
	case kStream:
		if !slices.Contains(streams, v) {
			return bad("stream is stdout or stderr")
		}
	case kUpper:
		return strings.ToUpper(v), nil
	case kDeployment:
		n, err := strconv.ParseUint(strings.TrimPrefix(v, "#"), 10, 64)
		if err != nil {
			return bad("deployment takes an id, like 42 or #42")
		}
		return n, nil
	case kReplica:
		if v == "" {
			return bad("replica takes a container id or its first characters")
		}
	case kStatus:
		if len(v) == 3 && v[0] >= '1' && v[0] <= '5' && strings.EqualFold(v[1:], "xx") {
			return statusClass(v[0] - '0'), nil
		}
		n, err := strconv.ParseUint(v, 10, 16)
		if err != nil || n < 100 || n > 599 {
			return bad("status takes a code from 100 to 599, or a class like 5xx")
		}
		return n, nil
	case kDuration:
		us, ok := duration(v)
		if !ok {
			return bad("duration takes a number and a unit, like 250ms or 1.5s")
		}
		return us, nil
	case kAttr:
		if c.Op[0] == '<' || c.Op[0] == '>' {
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return bad("%s compares attributes as numbers; %q isn't one", c.Op, v)
			}
			return n, nil
		}
	}
	return v, nil
}

// statusClass is a class of statuses: 5 is 500 to 599.
type statusClass uint8

// duration is v, a number with a unit (us, ms, s or m), in microseconds.
func duration(v string) (uint64, bool) {
	units := []struct {
		suffix string
		us     float64
	}{{"us", 1}, {"µs", 1}, {"ms", 1e3}, {"s", 1e6}, {"m", 60e6}}
	for _, u := range units {
		num, ok := strings.CutSuffix(v, u.suffix)
		if !ok {
			continue
		}
		n, err := strconv.ParseFloat(num, 64)
		if err != nil || n < 0 || math.IsNaN(n) || math.IsInf(n, 0) || n*u.us > math.MaxInt64 {
			return 0, false
		}
		return uint64(math.Round(n * u.us)), true
	}
	return 0, false
}
