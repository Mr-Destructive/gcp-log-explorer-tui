package filterlang

import (
	"strings"
	"testing"
	"time"
)

func kinds(toks []Token) []Kind {
	var out []Kind
	for _, t := range toks {
		if t.Kind != Space {
			out = append(out, t.Kind)
		}
	}
	return out
}

func TestLexClassifiesWords(t *testing.T) {
	cases := []struct {
		in   string
		want []Kind
	}{
		{`severity>=ERROR`, []Kind{Field, Operator, Value}},
		{`severity >= ERROR`, []Kind{Field, Operator, Value}},
		{`resource.type="k8s_container" AND timeout`, []Kind{Field, Operator, String, Keyword, Text}},
		{`-labels.env=prod`, []Kind{Minus, Field, Operator, Value}},
		{`NOT (a OR b)`, []Kind{Keyword, LParen, Text, Keyword, Text, RParen}},
		{`labels."k8s-pod/app"=checkout`, []Kind{Field, Operator, Value}},
		{"severity=ERROR -- only errors\ntrace:*", []Kind{Field, Operator, Value, Comment, Field, Operator, Value}},
		{`textPayload:"unterminated`, []Kind{Field, Operator, String}},
	}
	for _, c := range cases {
		got := kinds(Lex(c.in))
		if len(got) != len(c.want) {
			t.Errorf("Lex(%q) kinds = %v, want %v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("Lex(%q) kinds = %v, want %v", c.in, got, c.want)
				break
			}
		}
	}
}

func TestLexOffsetsCoverInput(t *testing.T) {
	in := `severity>=WARNING  AND jsonPayload.message:"päyment failed"`
	var sb strings.Builder
	pos := 0
	for _, tok := range Lex(in) {
		if tok.Start != pos {
			t.Fatalf("gap at %d: token %+v", pos, tok)
		}
		sb.WriteString(tok.Text)
		pos = tok.End
	}
	if sb.String() != in {
		t.Fatalf("tokens do not reassemble input: %q", sb.String())
	}
}

func entry() map[string]any {
	return map[string]any{
		"severity":  "ERROR",
		"timestamp": "2026-12-12T10:00:00Z",
		"logName":   "projects/p/logs/stdout",
		"resource":  map[string]any{"type": "k8s_container", "labels": map[string]any{"cluster_name": "prod-eu"}},
		"labels":    map[string]any{"k8s-pod/app": "checkout", "env": "prod"},
		"jsonPayload": map[string]any{
			"message": "Payment Failed for order 42",
			"attempt": float64(3),
		},
		"httpRequest": map[string]any{"status": float64(503)},
	}
}

func TestCompileAndMatch(t *testing.T) {
	cases := []struct {
		filter string
		want   bool
	}{
		{``, true},
		{`severity>=WARNING`, true},
		{`severity<ERROR`, false},
		{`severity=ERROR resource.type="k8s_container"`, true},
		{`severity=INFO OR resource.type=k8s_container`, true},
		{`severity=INFO OR resource.type=gce_instance`, false},
		{`NOT severity=ERROR`, false},
		{`-labels.env=prod`, false},
		{`labels."k8s-pod/app"=checkout`, true},
		{`jsonPayload.message:"payment failed"`, true},
		{`payment`, true},
		{`"order 42"`, true},
		{`missing-word`, false},
		{`trace:*`, false},
		{`jsonPayload.attempt>2`, true},
		{`httpRequest.status>=500`, true},
		{`timestamp>="2026-12-12T09:00:00Z" AND timestamp<"2026-12-12T11:00:00Z"`, true},
		{`timestamp>"2026-12-12T10:30:00Z"`, false},
		{`logName=~"logs/std(out|err)$"`, true},
		{`(severity=INFO OR severity=ERROR) AND labels.env!=staging`, true},
		// OR binds tighter than AND.
		{`severity=INFO OR severity=ERROR AND labels.env=staging`, false},
	}
	for _, c := range cases {
		expr, err := Compile(c.filter)
		if err != nil {
			t.Errorf("Compile(%q): %v", c.filter, err)
			continue
		}
		if got := expr.Match(entry()); got != c.want {
			t.Errorf("Match(%q) = %v, want %v", c.filter, got, c.want)
		}
	}
}

func TestCompileErrors(t *testing.T) {
	for _, f := range []string{`severity=`, `(severity=ERROR`, `AND`, `logName=~"("`} {
		if _, err := Compile(f); err == nil {
			t.Errorf("Compile(%q) succeeded, want error", f)
		}
	}
}

func labels(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Label)
	}
	return out
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

var now = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

func TestCompleteFieldPrefix(t *testing.T) {
	c := Complete("sev", 3, nil, now)
	if !c.Auto || c.Start != 0 || c.End != 3 {
		t.Fatalf("unexpected completion range %+v", c)
	}
	if got := labels(c.Items); len(got) == 0 || got[0] != "severity" {
		t.Fatalf("items = %v, want severity first", got)
	}
}

func TestCompleteSegmentMatchUsesVocabulary(t *testing.T) {
	var v Vocabulary
	v.Observe(entry())
	c := Complete("cluster", 7, &v, now)
	if !contains(labels(c.Items), "resource.labels.cluster_name") {
		t.Fatalf("items = %v, want resource.labels.cluster_name", labels(c.Items))
	}
	c = Complete("labels.k8", 9, &v, now)
	if got := labels(c.Items); len(got) == 0 || got[0] != `labels."k8s-pod/app"` {
		t.Fatalf("items = %v, want quoted label key first", got)
	}
}

func TestCompleteOperatorsAfterField(t *testing.T) {
	for _, in := range []string{"severity", "severity "} {
		c := Complete(in, len(in), nil, now)
		if len(c.Items) == 0 || c.Items[0].Kind != ItemOperator {
			t.Errorf("Complete(%q) = %v, want operators", in, labels(c.Items))
		}
		if c.Start != len(in) || c.End != len(in) {
			t.Errorf("Complete(%q) range = %d..%d, want insertion at end", in, c.Start, c.End)
		}
	}
}

func TestCompleteSeverityValues(t *testing.T) {
	c := Complete("severity>=", 10, nil, now)
	if got := labels(c.Items); len(got) != len(Severities) {
		t.Fatalf("items = %v, want all severities", got)
	}
	c = Complete("severity>=er", 12, nil, now)
	if got := labels(c.Items); len(got) != 1 || got[0] != "ERROR" {
		t.Fatalf("items = %v, want [ERROR]", got)
	}
	if c.Items[0].Insert != "ERROR " || c.Start != 10 {
		t.Fatalf("insert %q at %d, want \"ERROR \" at 10", c.Items[0].Insert, c.Start)
	}
}

func TestCompleteQuotesValuesSeenInResults(t *testing.T) {
	var v Vocabulary
	v.Observe(entry())
	c := Complete(`logName=`, 8, &v, now)
	if len(c.Items) == 0 || c.Items[0].Insert != `"projects/p/logs/stdout" ` {
		t.Fatalf("items = %+v", c.Items)
	}
	c = Complete(`resource.type="k8s`, 18, &v, now)
	if got := labels(c.Items); len(got) == 0 || got[0] != "k8s_container" {
		t.Fatalf("items = %v", got)
	}
}

func TestCompleteTimestampOffersRecentTimes(t *testing.T) {
	c := Complete(`timestamp>=`, 11, nil, now)
	if len(c.Items) != 4 || c.Items[1].Insert != `"2026-12-12T11:00:00Z" ` {
		t.Fatalf("items = %+v", c.Items)
	}
}

func TestCompleteKeywordsAfterTerm(t *testing.T) {
	c := Complete(`severity=ERROR A`, 16, nil, now)
	if got := labels(c.Items); len(got) == 0 || got[0] != "AND" {
		t.Fatalf("items = %v, want AND first", got)
	}
}

func TestCompleteReplacesWholeWordUnderCursor(t *testing.T) {
	c := Complete("sevxx>=ERROR", 3, nil, now)
	if c.Start != 0 || c.End != 5 {
		t.Fatalf("range = %d..%d, want 0..5", c.Start, c.End)
	}
}

func TestCompleteInsideCommentOffersNothing(t *testing.T) {
	c := Complete("-- sev", 6, nil, now)
	if len(c.Items) != 0 {
		t.Fatalf("items = %v, want none", labels(c.Items))
	}
}

func TestQuoteValue(t *testing.T) {
	cases := map[string]string{"ERROR": "ERROR", "k8s_container": "k8s_container", "a b": `"a b"`, "projects/x": `"projects/x"`, "OR": `"OR"`}
	for in, want := range cases {
		if got := QuoteValue(in); got != want {
			t.Errorf("QuoteValue(%q) = %q, want %q", in, got, want)
		}
	}
}
