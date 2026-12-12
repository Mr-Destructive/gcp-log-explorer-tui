package ui

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/user/log-explorer-tui/pkg/models"
)

// entryMap returns the entry in Cloud Logging's JSON shape.
func entryMap(e models.LogEntry) map[string]any {
	if m, ok := e.Raw.(map[string]any); ok {
		return m
	}
	m := map[string]any{
		"insertId":  e.ID,
		"timestamp": e.Timestamp.UTC().Format(time.RFC3339Nano),
		"severity":  e.Severity,
		"resource":  map[string]any{"type": e.Resource.Type, "labels": e.Resource.Labels},
	}
	if len(e.Labels) > 0 {
		m["labels"] = e.Labels
	}
	if e.TextPayload != "" {
		m["textPayload"] = e.TextPayload
	} else if e.JSONPayload != nil {
		m["jsonPayload"] = e.JSONPayload
	} else if e.Message != "" {
		m["textPayload"] = e.Message
	}
	if e.Trace != "" {
		m["trace"] = e.Trace
	}
	return m
}

// payload returns the entry's payload kind and value.
func payload(e models.LogEntry) (string, any) {
	m := entryMap(e)
	for _, k := range []string{"jsonPayload", "protoPayload", "textPayload"} {
		if v, ok := m[k]; ok {
			return k, v
		}
	}
	return "", nil
}

// payloadText is what "copy payload" puts on the clipboard.
func payloadText(e models.LogEntry) string {
	_, v := payload(e)
	switch x := v.(type) {
	case nil:
		return e.Message
	case string:
		return x
	default:
		b, _ := json.MarshalIndent(x, "", "  ")
		return string(b)
	}
}

// entryJSON is the full entry as indented JSON.
func entryJSON(e models.LogEntry) string {
	b, _ := json.MarshalIndent(entryMap(e), "", "  ")
	return string(b)
}

// shortLogName turns projects/p/logs/run.googleapis.com%2Fstderr into
// run.googleapis.com/stderr.
func shortLogName(name string) string {
	if i := strings.Index(name, "/logs/"); i >= 0 {
		name = name[i+len("/logs/"):]
	}
	if u, err := url.PathUnescape(name); err == nil {
		return u
	}
	return name
}

// detailLines renders the detail view for width columns. raw shows the
// whole entry as JSON instead of the summary.
func detailLines(e models.LogEntry, width int, local, raw bool, th theme) []string {
	var lines []string
	add := func(s string) { lines = append(lines, s) }
	m := entryMap(e)

	ts := e.Timestamp
	zone := "UTC"
	if local {
		ts = ts.Local()
		zone = ts.Format("MST")
	} else {
		ts = ts.UTC()
	}
	sev := e.Severity
	if sev == "" {
		sev = "DEFAULT"
	}
	add(th.severityStyle(sev).Render(" "+sev+" ") + "  " + th.bold.Render(ts.Format("2006-01-02 15:04:05.000000")+" "+zone))

	if raw {
		add("")
		add(section("Full entry (JSON)", width, th))
		lines = append(lines, jsonLines(m, th)...)
		return wrapAll(lines, width)
	}

	kv := func(k, v string) {
		if v == "" {
			return
		}
		const indent = 11
		wrapped := strings.Split(ansi.Wrap(v, max(10, width-indent), " "), "\n")
		add(th.dim.Render(fmt.Sprintf("%-10s", k)) + " " + wrapped[0])
		for _, l := range wrapped[1:] {
			add(strings.Repeat(" ", indent) + l)
		}
	}
	add("")
	kv("Log", sanitize(shortLogName(str(m["logName"]))))
	res := e.Resource.Type
	if len(e.Resource.Labels) > 0 {
		res += "  " + th.dim.Render(pairs(e.Resource.Labels))
	}
	kv("Resource", res)
	kv("Labels", sanitize(pairs(e.Labels)))
	if e.Trace != "" {
		t := e.Trace
		if e.SpanID != "" {
			t += th.dim.Render("  span ") + e.SpanID
		}
		kv("Trace", t)
	}
	if sl := e.SourceLocation; sl != nil && sl.File != "" {
		src := sl.File
		if sl.Line > 0 {
			src += ":" + strconv.FormatInt(sl.Line, 10)
		}
		if sl.Function != "" {
			src += "  " + th.dim.Render(sl.Function)
		}
		kv("Source", src)
	}
	kv("Insert ID", e.ID)
	if rt := str(m["receiveTimestamp"]); rt != "" {
		kv("Received", rt)
	}

	kind, v := payload(e)
	add("")
	switch x := v.(type) {
	case nil:
		add(section("Payload", width, th))
		add(th.faint.Render("(no payload)"))
	case string:
		add(section("Payload ("+kind+")", width, th))
		for _, l := range strings.Split(strings.TrimRight(sanitize(x), "\n"), "\n") {
			add(l)
		}
	default:
		add(section("Payload ("+kind+")", width, th))
		lines = append(lines, jsonLines(x, th)...)
	}
	if hr, ok := m["httpRequest"]; ok {
		add("")
		add(section("HTTP request", width, th))
		lines = append(lines, jsonLines(hr, th)...)
	}
	return wrapAll(lines, width)
}

func str(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func pairs(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, k+"="+m[k])
	}
	return strings.Join(parts, "  ")
}

func section(title string, width int, th theme) string {
	rule := max(0, width-lipgloss.Width(title)-4)
	return th.title.Render("── "+title+" ") + th.faint.Render(strings.Repeat("─", rule))
}

// wrapAll wraps styled lines to width at spaces where possible, indenting
// continuation lines under the start of the text.
func wrapAll(lines []string, width int) []string {
	var out []string
	for _, l := range lines {
		if ansi.StringWidth(l) <= width {
			out = append(out, l)
			continue
		}
		plain := ansi.Strip(l)
		indent := min(len(plain)-len(strings.TrimLeft(plain, " "))+2, width/2)
		parts := strings.Split(ansi.Wrap(l, width-indent, " "), "\n")
		out = append(out, parts[0])
		for _, p := range parts[1:] {
			out = append(out, strings.Repeat(" ", indent)+p)
		}
	}
	return out
}

// jsonLines pretty-prints v with syntax colours. Keys are sorted.
func jsonLines(v any, th theme) []string {
	var lines []string
	var cur strings.Builder
	flush := func() {
		lines = append(lines, cur.String())
		cur.Reset()
	}
	var walk func(v any, indent int)
	pad := func(n int) string { return strings.Repeat("  ", n) }
	walk = func(v any, indent int) {
		switch x := v.(type) {
		case map[string]any:
			if len(x) == 0 {
				cur.WriteString("{}")
				return
			}
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			cur.WriteString("{")
			flush()
			for i, k := range keys {
				cur.WriteString(pad(indent + 1))
				cur.WriteString(th.jsonKey.Render(strconv.Quote(sanitize(k))))
				cur.WriteString(": ")
				walk(x[k], indent+1)
				if i < len(keys)-1 {
					cur.WriteString(",")
				}
				flush()
			}
			cur.WriteString(pad(indent) + "}")
		case []any:
			if len(x) == 0 {
				cur.WriteString("[]")
				return
			}
			cur.WriteString("[")
			flush()
			for i, item := range x {
				cur.WriteString(pad(indent + 1))
				walk(item, indent+1)
				if i < len(x)-1 {
					cur.WriteString(",")
				}
				flush()
			}
			cur.WriteString(pad(indent) + "]")
		case map[string]string:
			m := make(map[string]any, len(x))
			for k, s := range x {
				m[k] = s
			}
			walk(m, indent)
		case string:
			cur.WriteString(th.jsonString.Render(strconv.Quote(x)))
		case float64:
			cur.WriteString(th.jsonNumber.Render(strconv.FormatFloat(x, 'f', -1, 64)))
		case int, int64, json.Number:
			cur.WriteString(th.jsonNumber.Render(fmt.Sprint(x)))
		case bool:
			cur.WriteString(th.jsonBool.Render(strconv.FormatBool(x)))
		case nil:
			cur.WriteString(th.jsonNull.Render("null"))
		default:
			b, _ := json.Marshal(x)
			cur.WriteString(sanitize(string(b)))
		}
	}
	walk(v, 0)
	flush()
	return lines
}
