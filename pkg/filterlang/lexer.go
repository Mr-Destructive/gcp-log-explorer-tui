// Package filterlang understands just enough of the Cloud Logging query
// language to highlight it, offer completions, and evaluate simple filters
// locally (used by the demo log source).
package filterlang

import "unicode"

// Kind is the lexical class of a token.
type Kind int

const (
	Space    Kind = iota
	Comment       // -- to end of line
	Keyword       // AND, OR, NOT
	Operator      // = != : < <= > >= =~ !~
	String        // "quoted"
	Field         // word followed by an operator
	Value         // word preceded by an operator
	Text          // bare word: global text search
	LParen
	RParen
	Minus // leading '-' negation
)

// Token is a slice of the input. Start and End are rune offsets.
type Token struct {
	Kind  Kind
	Text  string
	Start int
	End   int
}

var operators = []string{">=", "<=", "!=", "=~", "!~", "=", ":", "<", ">"}

func isOperatorRune(r rune) bool {
	switch r {
	case '=', '!', ':', '<', '>', '~':
		return true
	}
	return false
}

func isWordRune(r rune) bool {
	return !unicode.IsSpace(r) && !isOperatorRune(r) && r != '(' && r != ')' && r != '"'
}

// Lex splits the input into tokens and classifies words as fields, values
// or free text depending on their neighbours. It never fails: unterminated
// strings run to the end of input and stray characters become Text.
func Lex(input string) []Token {
	rs := []rune(input)
	var toks []Token
	i := 0
	emit := func(k Kind, start, end int) {
		toks = append(toks, Token{Kind: k, Text: string(rs[start:end]), Start: start, End: end})
	}
	for i < len(rs) {
		r := rs[i]
		start := i
		switch {
		case unicode.IsSpace(r):
			for i < len(rs) && unicode.IsSpace(rs[i]) {
				i++
			}
			emit(Space, start, i)
		case r == '-' && i+1 < len(rs) && rs[i+1] == '-':
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			emit(Comment, start, i)
		case r == '(':
			i++
			emit(LParen, start, i)
		case r == ')':
			i++
			emit(RParen, start, i)
		case r == '"':
			i++
			for i < len(rs) && rs[i] != '"' {
				if rs[i] == '\\' && i+1 < len(rs) {
					i++
				}
				i++
			}
			if i < len(rs) {
				i++ // closing quote
			}
			emit(String, start, i)
		case isOperatorRune(r):
			op := ""
			for _, cand := range operators {
				cr := []rune(cand)
				if i+len(cr) <= len(rs) && string(rs[i:i+len(cr)]) == cand {
					op = cand
					break
				}
			}
			if op == "" {
				i++
				emit(Text, start, i)
				continue
			}
			i += len([]rune(op))
			emit(Operator, start, i)
		case r == '-' && atTermStart(toks) && i+1 < len(rs) && isWordRune(rs[i+1]):
			i++
			emit(Minus, start, i)
		default:
			for i < len(rs) && (isWordRune(rs[i]) || (rs[i] == '"' && i > start && rs[i-1] == '.')) {
				if rs[i] == '"' {
					// quoted path segment such as labels."k8s-pod/app"
					i++
					for i < len(rs) && rs[i] != '"' {
						i++
					}
					if i < len(rs) {
						i++
					}
					continue
				}
				i++
			}
			word := string(rs[start:i])
			if word == "AND" || word == "OR" || word == "NOT" {
				emit(Keyword, start, i)
			} else {
				emit(Text, start, i)
			}
		}
	}
	classify(toks)
	return toks
}

func atTermStart(toks []Token) bool {
	for j := len(toks) - 1; j >= 0; j-- {
		switch toks[j].Kind {
		case Space, Comment:
			continue
		case LParen, Keyword:
			return true
		default:
			return false
		}
	}
	return true
}

// classify turns Text words into Field or Value based on adjacent operators.
func classify(toks []Token) {
	for i := range toks {
		if toks[i].Kind != Text {
			continue
		}
		if next := nextSignificant(toks, i); next >= 0 && toks[next].Kind == Operator {
			toks[i].Kind = Field
			continue
		}
		if prev := prevSignificant(toks, i); prev >= 0 && toks[prev].Kind == Operator {
			toks[i].Kind = Value
		}
	}
}

func nextSignificant(toks []Token, i int) int {
	for j := i + 1; j < len(toks); j++ {
		if toks[j].Kind != Space && toks[j].Kind != Comment {
			return j
		}
	}
	return -1
}

func prevSignificant(toks []Token, i int) int {
	for j := i - 1; j >= 0; j-- {
		if toks[j].Kind != Space && toks[j].Kind != Comment {
			return j
		}
	}
	return -1
}
