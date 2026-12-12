package logsource

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		msg  string
		want ErrorKind
	}{
		{`ERROR: (gcloud.logging.read) You do not currently have an active account selected. Please run: $ gcloud auth login`, KindAuth},
		{`ERROR: (gcloud.logging.read) There was a problem refreshing your current auth tokens: Reauthentication failed.`, KindAuth},
		{`ERROR: (gcloud.logging.read) PERMISSION_DENIED: Permission 'logging.logEntries.list' denied`, KindPermission},
		{`ERROR: (gcloud.logging.read) RESOURCE_EXHAUSTED: Quota exceeded for quota metric 'Read requests'`, KindQuota},
		{`ERROR: (gcloud.logging.read) INVALID_ARGUMENT: Unparseable filter: syntax error at line 1, column 9`, KindInvalidFilter},
		{`exec: "gcloud": executable file not found in $PATH`, KindNotInstalled},
		{`something odd`, KindUnknown},
	}
	for _, c := range cases {
		e := Classify(c.msg)
		if e.Kind != c.want {
			t.Errorf("Classify(%q) = %v, want %v", c.msg, e.Kind, c.want)
		}
		if e.Hint == "" {
			t.Errorf("Classify(%q) has no hint", c.msg)
		}
	}
	if AsError(context.DeadlineExceeded).Kind != KindTimeout {
		t.Error("deadline should classify as timeout")
	}
	wrapped := errors.Join(errors.New("x"), NoProjectError())
	if AsError(wrapped).Kind != KindNoProject {
		t.Error("AsError should unwrap *Error")
	}
}

func TestEntryFromMap(t *testing.T) {
	e := EntryFromMap(map[string]any{
		"insertId":  "abc",
		"timestamp": "2026-12-12T10:00:00.123456Z",
		"resource":  map[string]any{"type": "k8s_container", "labels": map[string]any{"container_name": "api"}},
		"labels":    map[string]any{"env": "prod"},
		"jsonPayload": map[string]any{
			"msg": "hello",
		},
		"trace":          "projects/p/traces/t",
		"sourceLocation": map[string]any{"file": "a.go", "line": "12"},
	})
	if e.ID != "abc" || e.Severity != "DEFAULT" || e.Message != "hello" || e.Resource.Type != "k8s_container" ||
		e.Resource.Labels["container_name"] != "api" || e.Labels["env"] != "prod" || e.Trace == "" ||
		e.SourceLocation == nil || e.SourceLocation.Line != 12 || e.Timestamp.Nanosecond() != 123456000 {
		t.Fatalf("unexpected entry %+v", e)
	}
	audit := EntryFromMap(map[string]any{"protoPayload": map[string]any{"methodName": "SetIamPolicy", "resourceName": "projects/p"}})
	if audit.Message != "SetIamPolicy projects/p" {
		t.Fatalf("audit message = %q", audit.Message)
	}
}

func TestPagedFilter(t *testing.T) {
	if got := pagedFilter("severity=ERROR", ""); got != "severity=ERROR" {
		t.Fatal(got)
	}
	if got := pagedFilter("a OR b", "2026-12-12T10:00:00Z"); got != `(a OR b) AND timestamp<"2026-12-12T10:00:00Z"` {
		t.Fatal(got)
	}
	if got := pagedFilter("", "T"); got != `timestamp<"T"` {
		t.Fatal(got)
	}
}

func TestParseGcloudPage(t *testing.T) {
	out := `[{"insertId":"1","timestamp":"2026-12-12T10:00:00Z","textPayload":"a"},
	         {"insertId":"2","timestamp":"2026-12-12T10:00:05Z","textPayload":"b"}]`
	page, err := parseGcloudPage([]byte(out), 2)
	if err != nil {
		t.Fatal(err)
	}
	if page.Entries[0].ID != "2" || page.NextPageToken != "2026-12-12T10:00:00Z" {
		t.Fatalf("page = %+v", page)
	}
	page, _ = parseGcloudPage([]byte(out), 10)
	if page.NextPageToken != "" {
		t.Fatal("short page should have no next token")
	}
	if _, err := parseGcloudPage([]byte("not json"), 10); err == nil {
		t.Fatal("want error for bad output")
	}
}

func TestDemoPagingAndFilter(t *testing.T) {
	d := NewDemo(time.Now())
	d.Latency = 0
	ctx := context.Background()
	first, err := d.Query(ctx, Request{Project: DemoProject, PageSize: 50})
	if err != nil || len(first.Entries) != 50 || first.NextPageToken == "" {
		t.Fatalf("first page: %d entries, token %q, err %v", len(first.Entries), first.NextPageToken, err)
	}
	second, err := d.Query(ctx, Request{Project: DemoProject, PageSize: 50, PageToken: first.NextPageToken})
	if err != nil || len(second.Entries) != 50 {
		t.Fatalf("second page: %v", err)
	}
	if !second.Entries[0].Timestamp.Before(first.Entries[49].Timestamp) {
		t.Fatal("pages should continue to older entries")
	}
	errs, err := d.Query(ctx, Request{Project: DemoProject, Filter: "severity>=ERROR", PageSize: 1000})
	if err != nil || len(errs.Entries) == 0 {
		t.Fatalf("error filter: %v", err)
	}
	for _, e := range errs.Entries {
		if e.Severity != "ERROR" && e.Severity != "CRITICAL" {
			t.Fatalf("unexpected severity %s", e.Severity)
		}
	}
	var sawTrace, sawJSON, sawMultiline bool
	all, _ := d.Query(ctx, Request{Project: DemoProject, PageSize: 3000})
	for _, e := range all.Entries {
		sawTrace = sawTrace || e.Trace != ""
		sawJSON = sawJSON || e.JSONPayload != nil
		sawMultiline = sawMultiline || strings.Contains(e.TextPayload, "\n")
	}
	if !sawTrace || !sawJSON || !sawMultiline {
		t.Fatal("demo data should include traces, JSON payloads and multi-line text")
	}
}

func TestDemoErrors(t *testing.T) {
	d := NewDemo(time.Now())
	d.Latency = 0
	cases := map[string]ErrorKind{"": KindNoProject, DemoNoAccess: KindPermission, DemoOverQuota: KindQuota}
	for project, want := range cases {
		_, err := d.Query(context.Background(), Request{Project: project})
		if AsError(err).Kind != want {
			t.Errorf("project %q: got %v, want kind %v", project, err, want)
		}
	}
	_, err := d.Query(context.Background(), Request{Project: DemoProject, Filter: "severity="})
	if AsError(err).Kind != KindInvalidFilter {
		t.Errorf("bad filter: got %v", err)
	}
}
