package logsource

import (
	"fmt"
	"strconv"
	"time"

	"github.com/user/log-explorer-tui/pkg/models"
)

// EntryFromMap converts one LogEntry in Cloud Logging's JSON shape into the
// app model. The original map is kept in Raw for the detail view.
func EntryFromMap(m map[string]any) models.LogEntry {
	e := models.LogEntry{
		ID:       str(m["insertId"]),
		Severity: str(m["severity"]),
		Trace:    str(m["trace"]),
		SpanID:   str(m["spanId"]),
		Raw:      m,
	}
	if e.Severity == "" {
		e.Severity = "DEFAULT"
	}
	for _, key := range []string{"timestamp", "receiveTimestamp"} {
		if t, err := time.Parse(time.RFC3339Nano, str(m[key])); err == nil {
			e.Timestamp = t
			break
		}
	}
	e.Labels = strMap(m["labels"])
	if r, ok := m["resource"].(map[string]any); ok {
		e.Resource = models.Resource{Type: str(r["type"]), Labels: strMap(r["labels"])}
	}
	if sl, ok := m["sourceLocation"].(map[string]any); ok {
		line, _ := strconv.ParseInt(str(sl["line"]), 10, 64)
		e.SourceLocation = &models.SourceLocation{File: str(sl["file"]), Line: line, Function: str(sl["function"])}
	}
	if tp, ok := m["textPayload"].(string); ok {
		e.TextPayload = tp
		e.Message = tp
	}
	if jp, ok := m["jsonPayload"].(map[string]any); ok {
		e.JSONPayload = jp
		for _, k := range []string{"message", "msg", "error", "err", "event"} {
			if s := str(jp[k]); s != "" {
				e.Message = s
				break
			}
		}
	}
	if pp, ok := m["protoPayload"].(map[string]any); ok && e.Message == "" {
		e.JSONPayload = pp
		method, resource := str(pp["methodName"]), str(pp["resourceName"])
		if method != "" {
			e.Message = method
			if resource != "" {
				e.Message += " " + resource
			}
		}
	}
	return e
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

func strMap(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, val := range m {
		out[k] = str(val)
	}
	return out
}
