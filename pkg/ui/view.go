package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/user/log-explorer-tui/pkg/filterlang"
	"github.com/user/log-explorer-tui/pkg/logsource"
)

const (
	minWidth  = 50
	minHeight = 12
)

// View implements tea.Model.
func (a *App) View() string {
	w, h := a.width, a.height
	if w < minWidth || h < minHeight {
		msg := fmt.Sprintf("Terminal too small (%dx%d). Need at least %dx%d.", w, h, minWidth, minHeight)
		return truncate(msg, w)
	}
	lines := []string{a.headerLine()}
	if a.screen == screenDetail {
		lines = append(lines, a.detailBody(a.detailRows())...)
	} else {
		edTop := len(lines)
		box, _, curCol := a.editorBox()
		lines = append(lines, box...)
		lines = append(lines, a.resultsBody(h-len(lines)-2)...)
		if a.editing {
			menu := a.ed.menuView(a.th, min(8, h-edTop-len(box)-3), min(60, w-4))
			if len(menu) > 0 {
				x := min(2+curCol, max(0, w-lipgloss.Width(menu[0])))
				lines = overlay(lines, menu, x, edTop+len(box))
			}
		}
	}
	lines = append(lines, a.statusLine(), a.footer())
	if a.overlay != overlayNone {
		box := a.overlayBox()
		bw, bh := lipgloss.Width(box[0]), len(box)
		lines = overlay(lines, box, max(0, (w-bw)/2), max(1, (h-bh)/3))
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	lines = lines[:h]
	for i, l := range lines {
		lines[i] = fit(l, w)
	}
	return strings.Join(lines, "\n")
}

func (a *App) headerLine() string {
	th := a.th
	seg := func(key, value string, st lipgloss.Style) string {
		return th.key.Render(key) + " " + st.Render(value)
	}
	project := a.project
	projStyle := th.bold
	if project == "" {
		project, projStyle = "no project", th.warn
	}
	sev := "all levels"
	if a.minSev != "" {
		sev = a.minSev + " and up"
	}
	tz := "UTC"
	if a.local {
		tz = "local"
	}
	rangeLabel := a.rng.Label(a.local)
	if mentionsTimestamp(a.ranQuery) {
		rangeLabel = "set in query"
	}
	type part struct {
		text     string
		optional bool
	}
	parts := []part{{th.title.Render("GCP Logs"), true}}
	if a.demo {
		parts = append(parts, part{th.warn.Render("DEMO"), false})
	}
	parts = append(parts, part{seg("p", project, projStyle), false}, part{seg("t", rangeLabel, th.bold), false})
	if a.follow {
		parts = append(parts, part{th.ok.Render("following"), false})
	}
	parts = append(parts, part{seg("s", sev, th.bold), false}, part{seg("z", tz, th.dim), true})
	right := th.key.Render("?") + th.dim.Render(" help")
	join := func() string {
		var ss []string
		for _, p := range parts {
			ss = append(ss, p.text)
		}
		return " " + strings.Join(ss, "   ")
	}
	// Drop optional segments, last first, until the line fits.
	for lipgloss.Width(join()) > a.width-lipgloss.Width(right)-2 {
		i := len(parts) - 1
		for i >= 0 && !parts[i].optional {
			i--
		}
		if i < 0 {
			break
		}
		parts = append(parts[:i:i], parts[i+1:]...)
	}
	left := join()
	gap := a.width - lipgloss.Width(left) - lipgloss.Width(right) - 1
	if gap < 1 {
		return truncate(left, a.width)
	}
	return left + strings.Repeat(" ", gap) + right
}

// editorHeight is the number of rows the editor box takes.
func (a *App) editorHeight() int {
	if len(a.ed.buf) == 0 {
		return 3
	}
	return 2 + min(maxEditorLines, len(a.ed.layout(a.width-5)))
}

func (a *App) editorBox() ([]string, int, int) {
	th := a.th
	inner := a.width - 4
	border := th.border
	if a.editing {
		border = th.borderFocus
	}
	placeholder := "Press / to write a filter, e.g. severity>=ERROR \"timeout\""
	if a.editing {
		placeholder = "Type a filter. Tab completes, Enter runs. Empty shows everything."
	}
	rows, curRow, curCol := a.ed.View(inner, a.editing, th, placeholder)

	title := " Query "
	hint := " / to edit "
	if a.editing {
		hint = " Enter run  Alt+Enter newline  Tab complete  Esc done "
	}
	fill := a.width - 2 - lipgloss.Width(title) - lipgloss.Width(hint) - 1
	if fill < 1 {
		hint = ""
		fill = a.width - 3 - lipgloss.Width(title)
	}
	titleStyle := th.dim
	if a.editing {
		titleStyle = th.title
	}
	top := border.Render("╭─") + titleStyle.Render(title) + border.Render(strings.Repeat("─", max(0, fill))) +
		th.faint.Render(hint) + border.Render("╮")
	out := []string{top}
	for _, r := range rows {
		out = append(out, border.Render("│")+" "+fit(r, inner)+" "+border.Render("│"))
	}
	out = append(out, border.Render("╰"+strings.Repeat("─", a.width-2)+"╯"))
	return out, curRow, curCol
}

// tableRows is the number of entry rows that fit in the results table.
func (a *App) tableRows() int {
	return max(1, a.height-1-a.editorHeight()-2-1)
}

func (a *App) clampScroll() {
	rows := a.tableRows()
	if a.cursor >= len(a.entries) {
		a.cursor = max(0, len(a.entries)-1)
	}
	if a.cursor < a.offset {
		a.offset = a.cursor
	}
	if a.cursor >= a.offset+rows {
		a.offset = a.cursor - rows + 1
	}
	a.offset = max(0, a.offset)
}

func (a *App) resultsBody(height int) []string {
	th := a.th
	switch {
	case a.err != nil && len(a.entries) == 0:
		return a.messageBlock(height, a.errorLines(a.err))
	case a.loading && len(a.entries) == 0:
		return a.messageBlock(height, []string{
			a.spin.View() + " Querying " + th.bold.Render(a.project) + " (" + a.rng.Label(a.local) + ")",
			"",
			th.dim.Render("Esc cancels."),
		})
	case a.ran && len(a.entries) == 0:
		return a.messageBlock(height, []string{
			th.bold.Render("No entries in " + strings.ToLower(a.rng.Label(a.local)[:1]) + a.rng.Label(a.local)[1:] + " match this query."),
			"",
			th.dim.Render("Press t to widen the time range, s to change the severity,"),
			th.dim.Render("or / to edit the query."),
		})
	case !a.ran:
		return make([]string, height)
	}

	withDate := a.rng.Span(a.now()) >= 24*time.Hour || mentionsTimestamp(a.ranQuery)
	cols := layoutColumns(a.width, withDate)
	out := []string{cols.header(th)}
	rows := height - 1
	a.clampScroll()
	end := min(len(a.entries), a.offset+rows)
	for i := a.offset; i < end; i++ {
		out = append(out, cols.row(a.entries[i], i == a.cursor, a.local, th))
	}
	if len(out) < height {
		switch {
		case a.loadingMore:
			out = append(out, "  "+a.spin.View()+th.dim.Render(" loading older entries"))
		case a.nextToken != "":
			out = append(out, th.faint.Render("  more entries below, keep scrolling to load them"))
		default:
			out = append(out, th.faint.Render("  end of results"))
		}
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out
}

func (a *App) errorLines(e *logsource.Error) []string {
	th := a.th
	out := []string{th.errTitle.Render(e.Title)}
	if e.Kind == logsource.KindInvalidFilter && a.ranQuery != "" {
		out = append(out, "", th.dim.Render("Query: ")+highlight(oneLine(a.ranQuery), th))
		// Our parser only knows a subset of the language, so it is only
		// used to explain the failure, never to block a query.
		if _, err := filterlang.Compile(a.ranQuery); err != nil {
			out = append(out, th.warn.Render("Likely problem: "+err.Error()))
		}
	}
	if e.Detail != "" {
		out = append(out, "")
		wrapped := strings.Split(ansi.Wordwrap(sanitize(e.Detail), max(20, a.width-8), " "), "\n")
		if len(wrapped) > 6 {
			wrapped = append(wrapped[:6], "...")
		}
		for _, l := range wrapped {
			out = append(out, th.dim.Render(l))
		}
	}
	if e.Hint != "" {
		out = append(out, "")
		for _, l := range strings.Split(ansi.Wordwrap(e.Hint, max(20, a.width-8), " "), "\n") {
			out = append(out, th.bold.Render(l))
		}
	}
	return out
}

// messageBlock places lines in the body area with a left margin, a third
// of the way down.
func (a *App) messageBlock(height int, lines []string) []string {
	out := make([]string, 0, height)
	top := max(0, (height-len(lines))/3)
	for i := 0; i < top; i++ {
		out = append(out, "")
	}
	for _, l := range lines {
		out = append(out, "    "+l)
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out[:height]
}

func (a *App) detailRows() int { return max(1, a.height-3) }

func (a *App) currentDetailLines() []string {
	e, ok := a.selected()
	if !ok {
		return nil
	}
	return detailLines(e, a.width-2, a.local, a.detailRaw, a.th)
}

func (a *App) clampDetail() {
	n := len(a.currentDetailLines())
	a.detailScroll = max(0, min(a.detailScroll, n-a.detailRows()))
}

func (a *App) detailBody(height int) []string {
	lines := a.currentDetailLines()
	a.detailScroll = max(0, min(a.detailScroll, len(lines)-height))
	out := make([]string, 0, height)
	for i := a.detailScroll; i < len(lines) && len(out) < height; i++ {
		out = append(out, " "+lines[i])
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out
}

func (a *App) statusLine() string {
	th := a.th
	var left, right string
	switch {
	case a.loading:
		left = a.spin.View() + " Querying " + a.project + "..."
	case a.loadingMore:
		left = a.spin.View() + " Loading older entries..."
	case a.flash != "":
		left = a.flash
	case a.err != nil:
		left = th.errTitle.Render(a.err.Title)
	case a.ran:
		n := len(a.entries)
		left = fmt.Sprintf("%d entries", n)
		if n == 1 {
			left = "1 entry"
		}
		if a.nextToken != "" {
			left += " (more load as you scroll)"
		}
		left += fmt.Sprintf(" · %s", a.took.Round(10*time.Millisecond))
	}
	if a.screen == screenDetail {
		if a.detailRaw {
			right = "full JSON  "
		}
		right += fmt.Sprintf("entry %d of %d", a.cursor+1, len(a.entries))
	} else if len(a.entries) > 0 {
		right = fmt.Sprintf("%d/%d", a.cursor+1, len(a.entries))
	}
	left = " " + left
	right += " "
	gap := a.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return th.dim.Render(truncate(left, a.width))
	}
	return th.dim.Render(left) + strings.Repeat(" ", gap) + th.dim.Render(right)
}

// hint is one footer entry. Optional hints are dropped first when the
// terminal is narrow.
type hint struct {
	key, desc string
	optional  bool
}

func (a *App) hints() []hint {
	switch {
	case a.overlay == overlayHelp:
		return []hint{{"Esc", "close", false}, {"↑↓", "scroll", false}}
	case a.overlay == overlayRange || a.overlay == overlaySeverity:
		return []hint{{"↑↓", "choose", false}, {"Enter", "apply", false}, {"Esc", "cancel", false}}
	case a.overlay == overlayCustomRange:
		return []hint{{"Tab", "switch field", false}, {"Enter", "apply", false}, {"Esc", "back", false}}
	case a.overlay == overlayProject:
		return []hint{{"type", "filter or new id", false}, {"↑↓", "choose", false}, {"Enter", "switch", false}, {"Esc", "cancel", false}}
	case a.editing && a.ed.menuOpen:
		return []hint{{"↑↓", "choose", false}, {"Tab/Enter", "accept", false}, {"Esc", "close list", false}}
	case a.editing:
		return []hint{{"Enter", "run", false}, {"Tab", "complete", false}, {"↑↓", "history", true},
			{"Alt+Enter", "newline", true}, {"Esc", "back to results", false}, {"F1", "help", true}}
	case a.screen == screenDetail:
		return []hint{{"Esc", "back", false}, {"↑↓", "scroll", true}, {"←→", "prev/next", false},
			{"y", "copy payload", true}, {"Y", "copy JSON", true}, {"J", "full JSON", false}, {"L", "console link", true}, {"?", "help", false}}
	case a.loading:
		return []hint{{"Esc", "cancel", false}, {"/", "edit query", false}, {"q", "quit", false}}
	}
	return []hint{{"/", "query", false}, {"↑↓", "move", true}, {"Enter", "open", false}, {"t", "time", false},
		{"s", "severity", true}, {"p", "project", true}, {"r", "rerun", true}, {"f", "follow", true}, {"y", "copy", true},
		{"?", "help", false}, {"q", "quit", false}}
}

func (a *App) footer() string {
	hints := a.hints()
	render := func(hs []hint) string {
		var parts []string
		for _, h := range hs {
			parts = append(parts, a.th.key.Render(h.key)+" "+a.th.dim.Render(h.desc))
		}
		return " " + strings.Join(parts, "   ")
	}
	// Drop optional hints from the right until the line fits.
	for lipgloss.Width(render(hints)) > a.width {
		i := len(hints) - 1
		for i >= 0 && !hints[i].optional {
			i--
		}
		if i < 0 {
			break
		}
		hints = append(hints[:i:i], hints[i+1:]...)
	}
	return render(hints)
}

// overlayBox renders the active picker as a bordered block of lines.
func (a *App) overlayBox() []string {
	th := a.th
	var title string
	var body []string
	item := func(i int, selected bool, text string) string {
		if selected {
			return th.menuSel.Render("> " + text + " ")
		}
		return "  " + text
	}
	switch a.overlay {
	case overlayRange:
		title = "Time range"
		for i, p := range presets {
			body = append(body, item(i, i == a.pickCursor, fmt.Sprintf("%d  %s", i+1, p.label)))
		}
		body = append(body, item(len(presets), a.pickCursor == len(presets), fmt.Sprintf("%d  Custom range...", len(presets)+1)))
	case overlayCustomRange:
		zone := "UTC"
		if a.local {
			zone = "local time"
		}
		title = "Custom time range (" + zone + ")"
		field := func(i int, label, value string) string {
			v := value
			if i == a.customField {
				if th.plain {
					v += "_"
				} else {
					v += th.cursor.Render(" ")
				}
				return th.key.Render("> "+label) + "  " + fit(v, 28)
			}
			return th.dim.Render("  "+label) + "  " + fit(v, 28)
		}
		body = append(body, field(0, "From", a.customFrom), field(1, "To  ", a.customTo), "",
			th.dim.Render("Examples: 2h, 30m, 3d, 2026-12-01 09:30, 14:00, now"))
		if a.customErr != "" {
			body = append(body, th.errTitle.Render(a.customErr))
		}
	case overlaySeverity:
		title = "Show entries at or above"
		for i, s := range filterlang.Severities {
			label := th.severityStyle(s).Render(s)
			if i == 0 {
				label = "Any severity"
			}
			if i == a.pickCursor {
				label = s
				if i == 0 {
					label = "Any severity"
				}
			}
			body = append(body, item(i, i == a.pickCursor, label))
		}
	case overlayProject:
		title = "Project"
		cur := "_"
		if !th.plain {
			cur = th.cursor.Render(" ")
		}
		body = append(body, th.dim.Render("Filter: ")+string(a.pickInput)+cur, "")
		choices := a.projectChoices()
		first := max(0, a.pickCursor-9)
		for i := first; i < len(choices) && i < first+10; i++ {
			label := choices[i]
			if choices[i] == a.project {
				label += th.dim.Render(" (current)")
			}
			body = append(body, item(i, i == a.pickCursor, label))
		}
		if len(choices) == 0 {
			if len(a.pickInput) > 0 {
				body = append(body, th.dim.Render("  Enter to use "+string(a.pickInput)))
			} else {
				body = append(body, th.dim.Render("  Type a project id"))
			}
		}
		if a.listingProjects {
			body = append(body, "", a.spin.View()+th.dim.Render(" listing projects..."))
		}
	case overlayHelp:
		title = "Keys (Esc closes)"
		all := helpLines(th)
		rows := max(3, a.height-6)
		a.helpScroll = max(0, min(a.helpScroll, len(all)-rows))
		end := min(len(all), a.helpScroll+rows)
		body = all[a.helpScroll:end]
		if end < len(all) {
			body = append(body, th.faint.Render(fmt.Sprintf("  %d more lines, ↓ to scroll", len(all)-end)))
		}
	}
	width := lipgloss.Width(title)
	for _, l := range body {
		width = max(width, lipgloss.Width(l))
	}
	width = min(width+2, a.width-4)
	var content []string
	content = append(content, th.title.Render(title), "")
	for _, l := range body {
		content = append(content, fit(l, width))
	}
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("39")).
		Padding(0, 1).Render(strings.Join(content, "\n"))
	return strings.Split(box, "\n")
}

func helpLines(th theme) []string {
	type row struct{ k, d string }
	sections := []struct {
		name string
		rows []row
	}{
		{"Results", []row{
			{"/ or Tab", "edit the query"},
			{"↑↓ j k", "move   PgUp PgDn  page   g G  first/last"},
			{"Enter", "open the entry"},
			{"r", "run the query again"},
			{"t s p", "time range, minimum severity, project"},
			{"f", "follow: poll for new entries every 5s"},
			{"z", "switch between UTC and local time"},
			{"y Y", "copy payload / whole entry as JSON"},
			{"L", "copy a Cloud Console link for the query"},
			{"Esc", "cancel a running query"},
			{"q", "quit (Ctrl+C works everywhere)"},
		}},
		{"Query editor", []row{
			{"Enter", "run (focus moves to the results)"},
			{"Alt+Enter", "new line (Ctrl+J also works)"},
			{"Tab", "complete fields, operators and values"},
			{"↑ ↓", "previous / next query from history"},
			{"Ctrl+W U K", "delete word / to line start / to line end"},
			{"Esc", "back to the results"},
			{"", "Paste a Cloud Console link and press Enter to load it."},
		}},
		{"Entry view", []row{
			{"↑↓ PgUp PgDn", "scroll"},
			{"← →", "previous / next entry"},
			{"J", "show the whole entry as JSON"},
			{"y Y L", "copy payload, JSON, or a link to this entry"},
			{"Esc", "back to the results"},
		}},
		{"Filter syntax", []row{
			{"", `severity>=ERROR resource.type="k8s_container"`},
			{"", `jsonPayload.message:"timeout"   "free text"`},
			{"", `AND  OR  NOT  -field=value  field:*  field=~"regex"`},
			{"", `-- a comment until the end of the line`},
		}},
	}
	var out []string
	for i, s := range sections {
		if i > 0 {
			out = append(out, "")
		}
		out = append(out, th.bold.Render(s.name))
		for _, r := range s.rows {
			if r.k == "" {
				if strings.ContainsAny(r.d, "=:") {
					out = append(out, "  "+highlight(r.d, th))
				} else {
					out = append(out, "  "+th.dim.Render(r.d))
				}
				continue
			}
			out = append(out, "  "+th.key.Render(fmt.Sprintf("%-13s", r.k))+" "+r.d)
		}
	}
	return out
}
