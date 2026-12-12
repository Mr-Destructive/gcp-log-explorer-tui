package ui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/user/log-explorer-tui/pkg/models"
)

// columns holds the widths of the results table for one terminal width.
type columns struct {
	time, sev, resource, summary int
	withDate                     bool
}

const colGap = 2

func layoutColumns(width int, withDate bool) columns {
	c := columns{sev: 5, withDate: withDate}
	c.time = 12 // 15:04:05.000
	if withDate {
		c.time = 18 // 12-31 15:04:05.000
	}
	// marker(2) + time + gap + sev + gap
	used := 2 + c.time + colGap + c.sev + colGap
	if width >= 72 {
		c.resource = min(24, max(12, width/6))
		used += c.resource + colGap
	}
	c.summary = max(10, width-used)
	return c
}

func (c columns) header(th theme) string {
	h := "  " + fit("TIME", c.time) + gaps() + fit("SEV", c.sev) + gaps()
	if c.resource > 0 {
		h += fit("RESOURCE", c.resource) + gaps()
	}
	h += fit("SUMMARY", c.summary)
	return th.header.Render(h)
}

func gaps() string { return strings.Repeat(" ", colGap) }

func formatTime(t time.Time, local, withDate bool) string {
	if t.IsZero() {
		return "-"
	}
	if local {
		t = t.Local()
	} else {
		t = t.UTC()
	}
	if withDate {
		return t.Format("01-02 15:04:05.000")
	}
	return t.Format("15:04:05.000")
}

// row renders one results line. Every cell is styled separately so the
// selection background is not cut short by the cells' own resets.
func (c columns) row(e models.LogEntry, selected, local bool, th theme) string {
	paint := func(st lipgloss.Style, s string) string {
		if selected {
			st = st.Inherit(th.selected)
		}
		return st.Render(s)
	}
	plain := lipgloss.NewStyle()
	marker := "  "
	if selected {
		marker = "> "
	}
	text, extra := summary(e)
	more := ""
	if extra > 0 {
		more = fmt.Sprintf(" (+%d lines)", extra)
		if len(more) > c.summary/2 {
			more = ""
		}
	}
	text = truncate(text, c.summary-len(more))
	sev := shortSeverity(e.Severity)

	var sb strings.Builder
	sb.WriteString(paint(plain, marker))
	sb.WriteString(paint(th.dim, fit(formatTime(e.Timestamp, local, c.withDate), c.time)))
	sb.WriteString(paint(plain, gaps()))
	sb.WriteString(paint(th.severityStyle(e.Severity), sev))
	sb.WriteString(paint(plain, strings.Repeat(" ", max(0, c.sev-len(sev)))+gaps()))
	if c.resource > 0 {
		sb.WriteString(paint(th.accent, fit(resourceName(e), c.resource)))
		sb.WriteString(paint(plain, gaps()))
	}
	sb.WriteString(paint(plain, text))
	if more != "" {
		sb.WriteString(paint(th.faint, more))
	}
	if pad := c.summary - lipgloss.Width(text) - len(more); pad > 0 {
		sb.WriteString(paint(plain, strings.Repeat(" ", pad)))
	}
	return sb.String()
}

// resourceName gives a short, recognisable name for the entry's resource.
func resourceName(e models.LogEntry) string {
	l := e.Resource.Labels
	pick := func(prefix string, keys ...string) string {
		for _, k := range keys {
			if v := l[k]; v != "" {
				if i := strings.LastIndex(v, ":"); i >= 0 && k == "database_id" {
					v = v[i+1:]
				}
				return prefix + v
			}
		}
		return ""
	}
	var name string
	switch e.Resource.Type {
	case "k8s_container":
		name = pick("k8s/", "container_name", "pod_name")
	case "k8s_pod":
		name = pick("pod/", "pod_name")
	case "k8s_node":
		name = pick("node/", "node_name")
	case "k8s_cluster":
		name = pick("gke/", "cluster_name")
	case "cloud_run_revision":
		name = pick("run/", "service_name")
	case "cloud_run_job":
		name = pick("job/", "job_name")
	case "cloud_function":
		name = pick("fn/", "function_name")
	case "gce_instance":
		name = pick("gce/", "instance_name", "instance_id")
	case "cloudsql_database":
		name = pick("sql/", "database_id")
	case "gae_app":
		name = pick("gae/", "module_id")
	case "gcs_bucket":
		name = pick("gcs/", "bucket_name")
	case "http_load_balancer":
		name = pick("lb/", "forwarding_rule_name", "url_map_name")
	}
	if name == "" {
		name = e.Resource.Type
	}
	if name == "" {
		return "-"
	}
	return name
}

// summary returns a one-line description of an entry and how many more
// lines the full message has.
func summary(e models.LogEntry) (string, int) {
	msg := strings.TrimRight(sanitize(e.Message), "\n ")
	if msg != "" {
		lines := strings.Split(msg, "\n")
		first := oneLine(lines[0])
		extra := 0
		for _, l := range lines[1:] {
			if strings.TrimSpace(l) != "" {
				extra++
			}
		}
		if first == "" {
			first, extra = oneLine(msg), 0
		}
		return first, extra
	}
	if raw, ok := e.Raw.(map[string]any); ok {
		if hr, ok := raw["httpRequest"].(map[string]any); ok {
			return httpSummary(hr), 0
		}
	}
	if len(e.JSONPayload) > 0 {
		return compactFields(e.JSONPayload), 0
	}
	if len(e.Labels) > 0 {
		return compactFields(stringMapToAny(e.Labels)), 0
	}
	return "(no payload)", 0
}

func httpSummary(hr map[string]any) string {
	get := func(k string) string {
		if v, ok := hr[k]; ok && v != nil {
			return fmt.Sprint(v)
		}
		return ""
	}
	url := get("requestUrl")
	if i := strings.Index(url, "://"); i >= 0 {
		if j := strings.Index(url[i+3:], "/"); j >= 0 {
			url = url[i+3+j:]
		}
	}
	parts := []string{get("requestMethod"), url, get("status"), get("latency")}
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return oneLine(strings.Join(out, " "))
}

// compactFields renders top-level fields as key=value pairs.
func compactFields(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		v := m[k]
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case map[string]any, []any:
			b, _ := json.Marshal(x)
			s = string(b)
		default:
			s = fmt.Sprint(x)
		}
		parts = append(parts, k+"="+s)
	}
	return oneLine(strings.Join(parts, " "))
}

func stringMapToAny(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
