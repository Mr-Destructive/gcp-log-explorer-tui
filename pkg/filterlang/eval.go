package filterlang

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Expr is a compiled filter that can be evaluated against a log entry in
// its JSON map form (the shape `gcloud logging read --format=json` emits).
type Expr interface {
	Match(entry map[string]any) bool
}

// Compile parses a filter. An empty filter matches everything. Only the
// commonly used subset of the language is supported: comparisons, bare
// text search, AND/OR/NOT, '-' negation and parentheses.
func Compile(filter string) (Expr, error) {
	var toks []Token
	for _, t := range Lex(filter) {
		if t.Kind != Space && t.Kind != Comment {
			toks = append(toks, t)
		}
	}
	p := &parser{toks: toks}
	if len(toks) == 0 {
		return matchAll{}, nil
	}
	e, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.toks) {
		return nil, fmt.Errorf("unexpected %q at position %d", p.toks[p.pos].Text, p.toks[p.pos].Start+1)
	}
	return e, nil
}

type parser struct {
	toks []Token
	pos  int
}

func (p *parser) peek() *Token {
	if p.pos < len(p.toks) {
		return &p.toks[p.pos]
	}
	return nil
}

// In the Logging query language OR binds tighter than AND, and adjacent
// terms are implicitly ANDed.
func (p *parser) parseAnd() (Expr, error) {
	left, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	terms := []Expr{left}
	for {
		t := p.peek()
		if t == nil || t.Kind == RParen {
			break
		}
		if t.Kind == Keyword && t.Text == "AND" {
			p.pos++
		}
		right, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		terms = append(terms, right)
	}
	if len(terms) == 1 {
		return left, nil
	}
	return andExpr(terms), nil
}

func (p *parser) parseOr() (Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	terms := []Expr{left}
	for {
		t := p.peek()
		if t == nil || t.Kind != Keyword || t.Text != "OR" {
			break
		}
		p.pos++
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		terms = append(terms, right)
	}
	if len(terms) == 1 {
		return left, nil
	}
	return orExpr(terms), nil
}

func (p *parser) parseUnary() (Expr, error) {
	t := p.peek()
	if t == nil {
		return nil, fmt.Errorf("the query ends where a term was expected")
	}
	switch {
	case t.Kind == Minus || (t.Kind == Keyword && t.Text == "NOT"):
		p.pos++
		inner, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return notExpr{inner}, nil
	case t.Kind == LParen:
		p.pos++
		inner, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		if c := p.peek(); c == nil || c.Kind != RParen {
			return nil, fmt.Errorf("missing closing parenthesis for the one at position %d", t.Start+1)
		}
		p.pos++
		return inner, nil
	case t.Kind == Field:
		p.pos++
		op := p.peek()
		if op == nil || op.Kind != Operator {
			return nil, fmt.Errorf("expected operator after %q", t.Text)
		}
		p.pos++
		v := p.peek()
		if v == nil || (v.Kind != Value && v.Kind != String) {
			return nil, fmt.Errorf("expected value after %s%s", t.Text, op.Text)
		}
		p.pos++
		return newCompare(t.Text, op.Text, unquote(v.Text))
	case t.Kind == Text || t.Kind == String:
		p.pos++
		return textExpr(strings.ToLower(unquote(t.Text))), nil
	case t.Kind == Keyword:
		return nil, fmt.Errorf("unexpected %s at position %d", t.Text, t.Start+1)
	case t.Kind == RParen:
		return nil, fmt.Errorf("empty or unbalanced parentheses at position %d", t.Start+1)
	}
	return nil, fmt.Errorf("unexpected %q at position %d", t.Text, t.Start+1)
}

func unquote(s string) string {
	if len(s) >= 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
		return s[1 : len(s)-1]
	}
	return strings.TrimPrefix(s, `"`)
}

type matchAll struct{}

func (matchAll) Match(map[string]any) bool { return true }

type andExpr []Expr

func (a andExpr) Match(e map[string]any) bool {
	for _, x := range a {
		if !x.Match(e) {
			return false
		}
	}
	return true
}

type orExpr []Expr

func (o orExpr) Match(e map[string]any) bool {
	for _, x := range o {
		if x.Match(e) {
			return true
		}
	}
	return false
}

type notExpr struct{ inner Expr }

func (n notExpr) Match(e map[string]any) bool { return !n.inner.Match(e) }

type textExpr string

func (t textExpr) Match(e map[string]any) bool { return containsText(e, string(t)) }

func containsText(v any, needle string) bool {
	switch x := v.(type) {
	case map[string]any:
		for _, child := range x {
			if containsText(child, needle) {
				return true
			}
		}
	case []any:
		for _, child := range x {
			if containsText(child, needle) {
				return true
			}
		}
	case string:
		return strings.Contains(strings.ToLower(x), needle)
	case nil:
		return false
	default:
		return strings.Contains(strings.ToLower(fmt.Sprint(x)), needle)
	}
	return false
}

type compareExpr struct {
	path  []string
	op    string
	value string
	re    *regexp.Regexp
}

func newCompare(field, op, value string) (Expr, error) {
	c := &compareExpr{path: SplitPath(field), op: op, value: value}
	if op == "=~" || op == "!~" {
		re, err := regexp.Compile(value)
		if err != nil {
			return nil, fmt.Errorf("bad regular expression %q: %v", value, err)
		}
		c.re = re
	}
	return c, nil
}

// SplitPath splits a field path such as labels."k8s-pod/app" into segments.
func SplitPath(field string) []string {
	var parts []string
	var cur strings.Builder
	inQuote := false
	for _, r := range field {
		switch {
		case r == '"':
			inQuote = !inQuote
		case r == '.' && !inQuote:
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	return append(parts, cur.String())
}

func lookup(e map[string]any, path []string) (any, bool) {
	var cur any = e
	for _, seg := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[seg]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func (c *compareExpr) Match(e map[string]any) bool {
	got, ok := lookup(e, c.path)
	if c.op == ":" && c.value == "*" {
		return ok
	}
	if !ok {
		return c.op == "!=" || c.op == "!~"
	}
	switch c.op {
	case ":":
		return containsText(got, strings.ToLower(c.value))
	case "=~":
		return c.re.MatchString(scalar(got))
	case "!~":
		return !c.re.MatchString(scalar(got))
	}
	cmp, comparable := compareValues(c.path, got, c.value)
	if !comparable {
		return false
	}
	switch c.op {
	case "=":
		return cmp == 0
	case "!=":
		return cmp != 0
	case "<":
		return cmp < 0
	case "<=":
		return cmp <= 0
	case ">":
		return cmp > 0
	case ">=":
		return cmp >= 0
	}
	return false
}

func scalar(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// compareValues orders got against want using the most specific type that
// fits: severity rank, timestamp, number, then string.
func compareValues(path []string, got any, want string) (int, bool) {
	gs := scalar(got)
	if len(path) == 1 && path[0] == "severity" {
		g, w := SeverityRank(gs), SeverityRank(want)
		if w < 0 {
			return 0, false
		}
		return g - w, true
	}
	if gt, err := time.Parse(time.RFC3339Nano, gs); err == nil {
		if wt, err := time.Parse(time.RFC3339Nano, want); err == nil {
			return gt.Compare(wt), true
		}
	}
	if gf, err := strconv.ParseFloat(gs, 64); err == nil {
		if wf, err := strconv.ParseFloat(want, 64); err == nil {
			switch {
			case gf < wf:
				return -1, true
			case gf > wf:
				return 1, true
			}
			return 0, true
		}
	}
	return strings.Compare(gs, want), true
}

// Severities lists Cloud Logging severities from lowest to highest.
var Severities = []string{"DEFAULT", "DEBUG", "INFO", "NOTICE", "WARNING", "ERROR", "CRITICAL", "ALERT", "EMERGENCY"}

// SeverityRank returns the position of s in Severities, or -1.
func SeverityRank(s string) int {
	s = strings.ToUpper(strings.TrimSpace(s))
	for i, v := range Severities {
		if v == s {
			return i
		}
	}
	return -1
}
