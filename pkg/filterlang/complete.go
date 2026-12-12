package filterlang

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ItemKind tells the UI how to label a completion.
type ItemKind int

const (
	ItemField ItemKind = iota
	ItemOperator
	ItemValue
	ItemKeyword
)

func (k ItemKind) String() string {
	switch k {
	case ItemField:
		return "field"
	case ItemOperator:
		return "op"
	case ItemValue:
		return "value"
	case ItemKeyword:
		return "keyword"
	}
	return ""
}

// Item is one completion candidate. Insert replaces the text between the
// Completion's Start and End.
type Item struct {
	Label  string
	Insert string
	Detail string
	Kind   ItemKind
}

// Completion is the result of Complete. Start and End are rune offsets.
type Completion struct {
	Start, End int
	Prefix     string
	Items      []Item
	// Auto is true when the menu is worth showing without the user asking
	// (they are typing a word, or just typed an operator).
	Auto bool
}

// StandardFields are the LogEntry fields every project has.
var StandardFields = []struct{ Name, Detail string }{
	{"severity", "DEBUG .. EMERGENCY"},
	{"timestamp", "RFC 3339 time"},
	{"resource.type", "e.g. k8s_container"},
	{"logName", "projects/P/logs/NAME"},
	{"textPayload", "plain text payload"},
	{"jsonPayload.message", "structured message"},
	{"labels", "labels.KEY"},
	{"resource.labels", "resource.labels.KEY"},
	{"trace", "projects/P/traces/ID"},
	{"spanId", "span id"},
	{"insertId", "unique entry id"},
	{"httpRequest.status", "HTTP status code"},
	{"httpRequest.requestMethod", "GET, POST, ..."},
	{"httpRequest.requestUrl", "request URL"},
	{"httpRequest.latency", "e.g. \"1.2s\""},
	{"protoPayload.methodName", "audit log method"},
	{"protoPayload.authenticationInfo.principalEmail", "audit log caller"},
	{"sourceLocation.file", "source file"},
	{"operation.id", "operation id"},
}

var operatorItems = []Item{
	{Label: "=", Insert: "=", Detail: "equals", Kind: ItemOperator},
	{Label: ":", Insert: ":", Detail: "has / contains", Kind: ItemOperator},
	{Label: "!=", Insert: "!=", Detail: "not equal", Kind: ItemOperator},
	{Label: ">=", Insert: ">=", Detail: "at least", Kind: ItemOperator},
	{Label: "<=", Insert: "<=", Detail: "at most", Kind: ItemOperator},
	{Label: ">", Insert: ">", Detail: "greater than", Kind: ItemOperator},
	{Label: "<", Insert: "<", Detail: "less than", Kind: ItemOperator},
	{Label: "=~", Insert: "=~", Detail: "matches regex", Kind: ItemOperator},
	{Label: "!~", Insert: "!~", Detail: "does not match regex", Kind: ItemOperator},
}

var keywordItems = []Item{
	{Label: "AND", Insert: "AND ", Detail: "both terms", Kind: ItemKeyword},
	{Label: "OR", Insert: "OR ", Detail: "either term", Kind: ItemKeyword},
	{Label: "NOT", Insert: "NOT ", Detail: "negate next term", Kind: ItemKeyword},
}

// CommonResourceTypes are offered for resource.type even before any
// results have been seen.
var CommonResourceTypes = []string{
	"k8s_container", "k8s_pod", "k8s_node", "k8s_cluster", "cloud_run_revision", "cloud_run_job",
	"gce_instance", "cloud_function", "cloudsql_database", "http_load_balancer", "gae_app",
	"gcs_bucket", "bigquery_resource", "pubsub_topic", "pubsub_subscription", "project", "global",
}

var staticValues = map[string][]string{
	"httpRequest.requestMethod": {"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"},
	"httpRequest.status":        {"200", "301", "304", "400", "401", "403", "404", "429", "500", "502", "503"},
}

// Complete returns candidates for the cursor position in input. now is
// used for timestamp suggestions.
func Complete(input string, cursor int, vocab *Vocabulary, now time.Time) Completion {
	rs := []rune(input)
	if cursor > len(rs) {
		cursor = len(rs)
	}
	toks := Lex(string(rs[:cursor]))
	c := Completion{Start: cursor, End: cursor}

	// The token under the cursor is the partial word being typed, unless
	// the cursor sits after whitespace or punctuation.
	var partial *Token
	if n := len(toks); n > 0 {
		switch last := toks[n-1]; last.Kind {
		case Field, Value, Text, String, Keyword:
			partial = &toks[n-1]
			toks = toks[:n-1]
		case Comment:
			return c
		}
	}
	// Extend the replacement over the rest of the word to the right.
	if partial != nil {
		c.Start = partial.Start
		c.Prefix = partial.Text
		for c.End < len(rs) && isWordRune(rs[c.End]) {
			c.End++
		}
	}
	prev := lastSignificant(toks)

	switch {
	case prev != nil && prev.Kind == Operator:
		field := ""
		if before := lastSignificant(toks[:indexOf(toks, prev)]); before != nil && (before.Kind == Text || before.Kind == Field) {
			field = before.Text
		}
		c.Items = valueItems(field, prev.Text, strings.TrimPrefix(c.Prefix, `"`), vocab, now)
		c.Auto = true
	case partial == nil && prev != nil && (prev.Kind == Text || prev.Kind == Field) && looksLikeField(prev.Text, vocab):
		// "severity |" -> operators
		c.Items = operatorItems
		c.Auto = true
	default:
		completeTerm := prev != nil && (prev.Kind == Value || prev.Kind == String || prev.Kind == RParen ||
			prev.Kind == Text)
		c.Items = fieldItems(c.Prefix, vocab)
		if completeTerm {
			c.Items = append(matchKeywords(c.Prefix), c.Items...)
		}
		if partial != nil && len(c.Items) == 1 && c.Items[0].Insert == c.Prefix && exactField(c.Prefix, vocab) {
			// The word is already a complete field: offer operators next.
			c.Start, c.End, c.Prefix = cursor, cursor, ""
			c.Items = operatorItems
		}
		c.Auto = partial != nil && partial.Kind != Keyword
	}
	return c
}

func indexOf(toks []Token, t *Token) int {
	for i := range toks {
		if &toks[i] == t {
			return i
		}
	}
	return len(toks)
}

func lastSignificant(toks []Token) *Token {
	for i := len(toks) - 1; i >= 0; i-- {
		if toks[i].Kind != Space && toks[i].Kind != Comment {
			return &toks[i]
		}
	}
	return nil
}

func looksLikeField(word string, vocab *Vocabulary) bool {
	if exactField(word, vocab) {
		return true
	}
	return strings.Contains(word, ".")
}

func exactField(word string, vocab *Vocabulary) bool {
	for _, f := range StandardFields {
		if f.Name == word {
			return true
		}
	}
	return vocab != nil && vocab.hasField(word)
}

func matchKeywords(prefix string) []Item {
	var out []Item
	for _, k := range keywordItems {
		if prefix == "" || (strings.HasPrefix(k.Label, prefix) && k.Label != prefix) {
			out = append(out, k)
		}
	}
	return out
}

func fieldItems(prefix string, vocab *Vocabulary) []Item {
	seen := map[string]bool{}
	var candidates []Item
	add := func(name, detail string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		candidates = append(candidates, Item{Label: name, Insert: name, Detail: detail, Kind: ItemField})
	}
	for _, f := range StandardFields {
		add(f.Name, f.Detail)
	}
	if vocab != nil {
		for _, f := range vocab.FieldNames() {
			add(f, "seen in results")
		}
	}
	return rank(candidates, prefix)
}

// rank keeps items whose label starts with prefix, then items where a
// path segment starts with it, then (for fields) plain substring matches.
// Quotes are ignored so labels.k8 finds labels."k8s-pod/app".
func rank(items []Item, prefix string) []Item {
	if prefix == "" {
		return items
	}
	p := strings.ToLower(strings.ReplaceAll(prefix, `"`, ""))
	var starts, segment, contains []Item
	for _, it := range items {
		l := strings.ToLower(strings.ReplaceAll(it.Label, `"`, ""))
		switch {
		case strings.HasPrefix(l, p):
			starts = append(starts, it)
		case strings.Contains(l, "."+p) || strings.Contains(l, "/"+p) || strings.Contains(l, "_"+p):
			segment = append(segment, it)
		case it.Kind == ItemField && strings.Contains(l, p):
			contains = append(contains, it)
		}
	}
	return append(append(starts, segment...), contains...)
}

func valueItems(field, op, prefix string, vocab *Vocabulary, now time.Time) []Item {
	if field == "timestamp" {
		var items []Item
		for _, d := range []struct {
			label string
			dur   time.Duration
		}{{"15m ago", 15 * time.Minute}, {"1h ago", time.Hour}, {"24h ago", 24 * time.Hour}, {"7d ago", 7 * 24 * time.Hour}} {
			ts := now.Add(-d.dur).UTC().Format(time.RFC3339)
			items = append(items, Item{Label: ts, Insert: strconv.Quote(ts) + " ", Detail: d.label, Kind: ItemValue})
		}
		return rank(items, prefix)
	}
	var values []string
	switch field {
	case "severity":
		values = Severities
	case "resource.type":
		values = append(vocabValues(vocab, field), CommonResourceTypes...)
	default:
		values = append(vocabValues(vocab, field), staticValues[field]...)
	}
	if op == ":" && field != "severity" {
		values = append([]string{"*"}, values...)
	}
	seen := map[string]bool{}
	var items []Item
	for _, v := range values {
		if seen[v] {
			continue
		}
		seen[v] = true
		detail := ""
		switch {
		case v == "*":
			detail = "field is present"
		case field != "severity" && vocab != nil && vocab.hasValue(field, v):
			detail = "seen in results"
		}
		items = append(items, Item{Label: v, Insert: QuoteValue(v) + " ", Detail: detail, Kind: ItemValue})
	}
	return rank(items, prefix)
}

func vocabValues(vocab *Vocabulary, field string) []string {
	if vocab == nil {
		return nil
	}
	return vocab.ValuesFor(field)
}

// QuoteValue quotes v when it is not a plain word.
func QuoteValue(v string) string {
	if v == "*" || v == "" {
		return v
	}
	for _, r := range v {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.') {
			return strconv.Quote(v)
		}
	}
	if v == "AND" || v == "OR" || v == "NOT" {
		return strconv.Quote(v)
	}
	return v
}

// Vocabulary collects field paths and values seen in results so that
// completion can offer them. The zero value is ready to use.
type Vocabulary struct {
	fields map[string]int
	values map[string]map[string]int
}

const (
	maxVocabFields = 400
	maxVocabValues = 60
)

// valueFields are the paths whose values are worth remembering. Free text
// such as messages would only add noise.
func wantsValues(path string) bool {
	switch path {
	case "severity", "resource.type", "logName", "httpRequest.status", "httpRequest.requestMethod":
		return true
	}
	return strings.HasPrefix(path, "labels.") || strings.HasPrefix(path, "resource.labels.")
}

// Observe records the fields and values of one entry in JSON map form.
func (v *Vocabulary) Observe(entry map[string]any) {
	if v.fields == nil {
		v.fields = map[string]int{}
		v.values = map[string]map[string]int{}
	}
	v.walk("", entry, 0)
}

func (v *Vocabulary) walk(prefix string, node any, depth int) {
	m, ok := node.(map[string]any)
	if !ok || depth > 4 {
		return
	}
	for k, child := range m {
		if prefix == "" && (k == "timestamp" || k == "receiveTimestamp" || k == "insertId") {
			continue
		}
		path := pathJoin(prefix, k)
		if _, isMap := child.(map[string]any); isMap {
			v.walk(path, child, depth+1)
			continue
		}
		if _, isList := child.([]any); isList {
			continue
		}
		if len(v.fields) < maxVocabFields || v.fields[path] > 0 {
			v.fields[path]++
		}
		if wantsValues(path) {
			s := fmt.Sprint(child)
			vals := v.values[path]
			if vals == nil {
				vals = map[string]int{}
				v.values[path] = vals
			}
			if len(vals) < maxVocabValues || vals[s] > 0 {
				vals[s]++
			}
		}
	}
}

func pathJoin(prefix, key string) string {
	needsQuote := strings.ContainsAny(key, "./- :")
	if needsQuote {
		key = strconv.Quote(key)
	}
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

// FieldNames returns seen fields, most frequent first.
func (v *Vocabulary) FieldNames() []string { return byCount(v.fields) }

// ValuesFor returns seen values of a field, most frequent first.
func (v *Vocabulary) ValuesFor(field string) []string {
	if v.values == nil {
		return nil
	}
	return byCount(v.values[field])
}

func (v *Vocabulary) hasField(f string) bool { return v.fields[f] > 0 }

func (v *Vocabulary) hasValue(f, val string) bool {
	return v.values != nil && v.values[f][val] > 0
}

func byCount(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if m[out[i]] != m[out[j]] {
			return m[out[i]] > m[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}
