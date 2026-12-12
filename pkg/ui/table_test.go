package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/user/log-explorer-tui/pkg/logsource"
	"github.com/user/log-explorer-tui/pkg/models"
)

func TestSummary(t *testing.T) {
	cases := []struct {
		name  string
		entry models.LogEntry
		want  string
		extra int
	}{
		{"multi-line text", logsource.EntryFromMap(map[string]any{"textPayload": "panic: boom\n\tat main.go:1\n\n\tat x.go:2\n"}), "panic: boom", 2},
		{"json message", logsource.EntryFromMap(map[string]any{"jsonPayload": map[string]any{"message": "order placed", "id": 1.0}}), "order placed", 0},
		{"json without message", logsource.EntryFromMap(map[string]any{"jsonPayload": map[string]any{"b": 2.0, "a": "x"}}), "a=x b=2", 0},
		{"request log", logsource.EntryFromMap(map[string]any{"httpRequest": map[string]any{"requestMethod": "GET", "requestUrl": "https://h.example/p?q=1", "status": 503.0, "latency": "0.2s"}}), "GET /p?q=1 503 0.2s", 0},
		{"audit log", logsource.EntryFromMap(map[string]any{"protoPayload": map[string]any{"methodName": "SetIamPolicy", "resourceName": "projects/p"}}), "SetIamPolicy projects/p", 0},
		{"escape sequences", logsource.EntryFromMap(map[string]any{"textPayload": "\x1b[31mred\x1b[0m\ttab"}), "red tab", 0},
		{"empty", models.LogEntry{}, "(no payload)", 0},
	}
	for _, c := range cases {
		got, extra := summary(c.entry)
		if got != c.want || extra != c.extra {
			t.Errorf("%s: summary = %q (+%d), want %q (+%d)", c.name, got, extra, c.want, c.extra)
		}
	}
}

func TestRowIsSingleLineAndExactWidth(t *testing.T) {
	e := logsource.EntryFromMap(map[string]any{
		"timestamp": "2026-12-12T10:00:00.5Z", "severity": "ERROR",
		"resource":    map[string]any{"type": "k8s_container", "labels": map[string]any{"container_name": "a-very-long-container-name-indeed"}},
		"textPayload": strings.Repeat("long message ", 30) + "\nsecond line",
	})
	th := newTheme()
	for _, w := range []int{50, 80, 120, 200} {
		cols := layoutColumns(w, false)
		for _, selected := range []bool{false, true} {
			row := cols.row(e, selected, false, th)
			if strings.Contains(row, "\n") {
				t.Fatalf("width %d: row has a newline", w)
			}
			if got := ansi.StringWidth(row); got != w {
				t.Errorf("width %d selected=%v: row is %d wide: %q", w, selected, got, ansi.Strip(row))
			}
		}
	}
	if layoutColumns(60, false).resource != 0 {
		t.Error("narrow terminals should drop the resource column")
	}
}

func TestResourceName(t *testing.T) {
	cases := map[string]models.Resource{
		"k8s/api":      {Type: "k8s_container", Labels: map[string]string{"container_name": "api"}},
		"run/frontend": {Type: "cloud_run_revision", Labels: map[string]string{"service_name": "frontend"}},
		"sql/orders":   {Type: "cloudsql_database", Labels: map[string]string{"database_id": "p:orders"}},
		"global":       {Type: "global"},
		"-":            {},
	}
	for want, r := range cases {
		if got := resourceName(models.LogEntry{Resource: r}); got != want {
			t.Errorf("resourceName(%v) = %q, want %q", r, got, want)
		}
	}
}

func TestParseTimeInput(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Time{
		"now":                  now,
		"":                     now,
		"2h":                   now.Add(-2 * time.Hour),
		"-30m":                 now.Add(-30 * time.Minute),
		"3d ago":               now.Add(-72 * time.Hour),
		"2026-12-01 09:30":     time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC),
		"2026-12-01":           time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		"14:05":                time.Date(2026, 12, 12, 14, 5, 0, 0, time.UTC),
		"2026-12-01T09:30:00Z": time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC),
	}
	for in, want := range cases {
		got, err := parseTimeInput(in, now, time.UTC)
		if err != nil || !got.Equal(want) {
			t.Errorf("parseTimeInput(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"yesterday", "2x", "0h", "12/01/2026"} {
		if _, err := parseTimeInput(bad, now, time.UTC); err == nil {
			t.Errorf("parseTimeInput(%q) should fail", bad)
		}
	}
}

func TestTimeRangeLabelAndFilter(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	r := TimeRange{Last: 15 * time.Minute}
	if r.Label(false) != "Last 15 minutes" || r.Filter(now) != `timestamp>="2026-12-12T11:45:00Z"` {
		t.Errorf("preset: %q %q", r.Label(false), r.Filter(now))
	}
	r = TimeRange{From: now.Add(-2 * time.Hour), To: now.Add(-time.Hour)}
	if r.Label(false) != "12-12 10:00 to 12-12 11:00" ||
		r.Filter(now) != `timestamp>="2026-12-12T10:00:00Z" AND timestamp<="2026-12-12T11:00:00Z"` {
		t.Errorf("custom: %q %q", r.Label(false), r.Filter(now))
	}
}

func TestJSONLinesFormatsNumbersPlainly(t *testing.T) {
	lines := jsonLines(map[string]any{"n": 1234567.0, "f": 0.25}, newTheme())
	got := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(got, `"n": 1234567`) || !strings.Contains(got, `"f": 0.25`) {
		t.Fatalf("got %s", got)
	}
}
