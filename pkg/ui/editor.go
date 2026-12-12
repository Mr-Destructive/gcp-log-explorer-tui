package ui

import (
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/user/log-explorer-tui/pkg/filterlang"
)

// editorAction tells the app what a key press in the editor asked for.
type editorAction int

const (
	editNone editorAction = iota
	editRun               // Enter with no completion selected
	editBlur              // Esc with the menu closed
)

const maxEditorLines = 6

// editor is a small multi-line text editor for filters with syntax
// highlighting, completion and history.
type editor struct {
	buf []rune
	pos int

	history []string // most recent first
	histIdx int      // -1 when not browsing history
	draft   string   // text typed before browsing history

	menuOpen bool
	comp     filterlang.Completion
	sel      int // highlighted item, -1 for none
	scroll   int // first visible visual line

	vocab *filterlang.Vocabulary
	now   func() time.Time
}

func newEditor(vocab *filterlang.Vocabulary, now func() time.Time) *editor {
	return &editor{histIdx: -1, sel: -1, vocab: vocab, now: now}
}

func (e *editor) Value() string { return string(e.buf) }

func (e *editor) SetValue(s string) {
	e.buf = []rune(s)
	e.pos = len(e.buf)
	e.closeMenu()
}

// pushHistory records a run query, most recent first, without duplicates.
func (e *editor) pushHistory(q string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	out := []string{q}
	for _, h := range e.history {
		if h != q {
			out = append(out, h)
		}
	}
	if len(out) > 200 {
		out = out[:200]
	}
	e.history = out
	e.histIdx = -1
}

func (e *editor) closeMenu() {
	e.menuOpen = false
	e.sel = -1
}

// refresh recomputes completions. force opens the menu even when the
// context would not normally show it (Tab).
func (e *editor) refresh(force bool) {
	e.comp = filterlang.Complete(e.Value(), e.pos, e.vocab, e.now())
	items := e.comp.Items
	trivial := len(items) == 1 && items[0].Label == e.comp.Prefix
	e.menuOpen = len(items) > 0 && !trivial && (force || e.comp.Auto)
	e.sel = -1
}

func (e *editor) accept(i int) {
	if i < 0 || i >= len(e.comp.Items) {
		return
	}
	it := e.comp.Items[i]
	start, end := e.comp.Start, e.comp.End
	if end > len(e.buf) {
		end = len(e.buf)
	}
	insert := []rune(it.Insert)
	// Avoid a double space when the value is followed by one already.
	if strings.HasSuffix(it.Insert, " ") && end < len(e.buf) && e.buf[end] == ' ' {
		insert = insert[:len(insert)-1]
	}
	e.buf = append(append(append([]rune{}, e.buf[:start]...), insert...), e.buf[end:]...)
	e.pos = start + len(insert)
	// Chain field -> operator -> value.
	if it.Kind == filterlang.ItemField || it.Kind == filterlang.ItemOperator {
		e.refresh(false)
	} else {
		e.closeMenu()
	}
}

// Update handles a key press while the editor has focus.
func (e *editor) Update(msg tea.KeyMsg) editorAction {
	if e.menuOpen {
		switch msg.String() {
		case "down", "ctrl+n":
			e.sel = (e.sel + 1) % len(e.comp.Items)
			return editNone
		case "up", "ctrl+p":
			if e.sel <= 0 {
				e.sel = len(e.comp.Items) - 1
			} else {
				e.sel--
			}
			return editNone
		case "tab":
			if e.sel < 0 {
				e.sel = 0
			}
			e.accept(e.sel)
			return editNone
		case "enter":
			if e.sel >= 0 {
				e.accept(e.sel)
				return editNone
			}
		case "esc":
			e.closeMenu()
			return editNone
		}
	}

	switch msg.String() {
	case "enter":
		e.closeMenu()
		return editRun
	case "esc":
		return editBlur
	case "alt+enter", "ctrl+j":
		e.insert("\n")
		e.closeMenu()
		return editNone
	case "tab", "ctrl+@", "ctrl+ ":
		e.refresh(true)
		if e.menuOpen && len(e.comp.Items) == 1 {
			e.accept(0)
		}
		return editNone
	case "up", "ctrl+p":
		if msg.String() == "ctrl+p" || !e.moveLine(-1) {
			e.browseHistory(1)
		}
		return editNone
	case "down", "ctrl+n":
		if msg.String() == "ctrl+n" || !e.moveLine(1) {
			e.browseHistory(-1)
		}
		return editNone
	case "left", "ctrl+b":
		if e.pos > 0 {
			e.pos--
		}
		e.closeMenu()
		return editNone
	case "right", "ctrl+f":
		if e.pos < len(e.buf) {
			e.pos++
		}
		e.closeMenu()
		return editNone
	case "alt+left", "ctrl+left", "alt+b":
		e.pos = e.wordStart(e.pos)
		e.closeMenu()
		return editNone
	case "alt+right", "ctrl+right", "alt+f":
		e.pos = e.wordEnd(e.pos)
		e.closeMenu()
		return editNone
	case "home", "ctrl+a":
		e.pos = e.lineStart(e.pos)
		e.closeMenu()
		return editNone
	case "end", "ctrl+e":
		e.pos = e.lineEnd(e.pos)
		e.closeMenu()
		return editNone
	case "backspace", "ctrl+h":
		if e.pos > 0 {
			e.buf = append(e.buf[:e.pos-1], e.buf[e.pos:]...)
			e.pos--
		}
	case "delete", "ctrl+d":
		if e.pos < len(e.buf) {
			e.buf = append(e.buf[:e.pos], e.buf[e.pos+1:]...)
		}
	case "ctrl+w", "alt+backspace":
		start := e.wordStart(e.pos)
		e.buf = append(e.buf[:start], e.buf[e.pos:]...)
		e.pos = start
	case "ctrl+u":
		start := e.lineStart(e.pos)
		if start == e.pos && e.pos > 0 {
			start = 0 // at line start: clear everything before
		}
		e.buf = append(e.buf[:start], e.buf[e.pos:]...)
		e.pos = start
	case "ctrl+k":
		end := e.lineEnd(e.pos)
		e.buf = append(e.buf[:e.pos], e.buf[end:]...)
	case "ctrl+l":
		e.buf, e.pos = nil, 0
	default:
		if msg.Type == tea.KeySpace {
			e.insert(" ")
		} else if msg.Type == tea.KeyRunes {
			e.insert(string(msg.Runes))
		} else {
			return editNone
		}
	}
	e.histIdx = -1
	e.refresh(false)
	return editNone
}

func (e *editor) insert(s string) {
	// Pasted text may contain tabs or CRLF; keep it printable.
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", " ").Replace(s)
	rs := []rune(s)
	e.buf = append(e.buf[:e.pos], append(rs, e.buf[e.pos:]...)...)
	e.pos += len(rs)
}

func (e *editor) browseHistory(dir int) {
	if len(e.history) == 0 {
		return
	}
	if e.histIdx == -1 {
		if dir < 0 {
			return
		}
		e.draft = e.Value()
	}
	idx := e.histIdx + dir
	switch {
	case idx < -1:
		return
	case idx == -1:
		e.histIdx = -1
		e.SetValue(e.draft)
		return
	case idx >= len(e.history):
		return
	}
	e.histIdx = idx
	e.buf = []rune(e.history[idx])
	e.pos = len(e.buf)
	e.closeMenu()
}

func (e *editor) lineStart(p int) int {
	for p > 0 && e.buf[p-1] != '\n' {
		p--
	}
	return p
}

func (e *editor) lineEnd(p int) int {
	for p < len(e.buf) && e.buf[p] != '\n' {
		p++
	}
	return p
}

// moveLine moves the cursor to the previous/next logical line keeping the
// column. It reports false when there is no such line.
func (e *editor) moveLine(dir int) bool {
	start := e.lineStart(e.pos)
	col := e.pos - start
	if dir < 0 {
		if start == 0 {
			return false
		}
		prevStart := e.lineStart(start - 1)
		e.pos = min(prevStart+col, start-1)
	} else {
		end := e.lineEnd(e.pos)
		if end == len(e.buf) {
			return false
		}
		nextStart := end + 1
		e.pos = min(nextStart+col, e.lineEnd(nextStart))
	}
	e.closeMenu()
	return true
}

func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.'
}

func (e *editor) wordStart(p int) int {
	for p > 0 && !isWordChar(e.buf[p-1]) {
		p--
	}
	for p > 0 && isWordChar(e.buf[p-1]) {
		p--
	}
	return p
}

func (e *editor) wordEnd(p int) int {
	for p < len(e.buf) && !isWordChar(e.buf[p]) {
		p++
	}
	for p < len(e.buf) && isWordChar(e.buf[p]) {
		p++
	}
	return p
}

// visualLine is one rendered row of the editor.
type visualLine struct {
	start, end int // rune range in buf (end excludes the newline)
}

// layout wraps logical lines at width runes.
func (e *editor) layout(width int) []visualLine {
	if width < 1 {
		width = 1
	}
	var out []visualLine
	start := 0
	for i := 0; i <= len(e.buf); i++ {
		if i == len(e.buf) || e.buf[i] == '\n' {
			for s := start; ; s += width {
				end := min(s+width, i)
				out = append(out, visualLine{s, end})
				if end >= i {
					break
				}
			}
			start = i + 1
		}
	}
	return out
}

// cursorRow returns the visual row and column of the cursor.
func (e *editor) cursorRow(lines []visualLine) (int, int) {
	for i, l := range lines {
		next := -1
		if i+1 < len(lines) {
			next = lines[i+1].start
		}
		if e.pos >= l.start && e.pos <= l.end && (e.pos < l.end || next != l.end) {
			return i, e.pos - l.start
		}
	}
	last := len(lines) - 1
	return last, e.pos - lines[last].start
}

// View renders the visible editor lines (without border). It returns the
// lines and the cursor position within them.
func (e *editor) View(width int, focused bool, th theme, placeholder string) (rows []string, curRow, curCol int) {
	if len(e.buf) == 0 && !focused {
		return []string{th.faint.Render(truncate(placeholder, width))}, 0, 0
	}
	styles := e.runeStyles(th)
	lines := e.layout(width - 1) // keep a cell for the cursor at line end
	cr, cc := e.cursorRow(lines)

	visible := min(len(lines), maxEditorLines)
	if cr < e.scroll {
		e.scroll = cr
	}
	if cr >= e.scroll+visible {
		e.scroll = cr - visible + 1
	}
	e.scroll = max(0, min(e.scroll, len(lines)-visible))

	for i := e.scroll; i < e.scroll+visible; i++ {
		l := lines[i]
		var sb strings.Builder
		for p := l.start; p < l.end; p++ {
			ch := string(e.buf[p])
			if focused && p == e.pos {
				sb.WriteString(e.cursorCell(ch, th))
				continue
			}
			sb.WriteString(styles[p].Render(ch))
		}
		if focused && i == cr && e.pos == l.end {
			sb.WriteString(e.cursorCell(" ", th))
		}
		rows = append(rows, sb.String())
	}
	if len(e.buf) == 0 && focused {
		rows[0] += th.faint.Render(truncate(" "+placeholder, width-2))
	}
	return rows, cr - e.scroll, cc
}

func (e *editor) cursorCell(ch string, th theme) string {
	if th.plain {
		if ch == " " {
			return "_"
		}
		return "|" + ch
	}
	return th.cursor.Render(ch)
}

func (e *editor) runeStyles(th theme) []lipgloss.Style {
	styles := make([]lipgloss.Style, len(e.buf))
	for _, t := range filterlang.Lex(e.Value()) {
		st := syntaxStyle(t.Kind, t.Text, th)
		for p := t.Start; p < t.End && p < len(styles); p++ {
			styles[p] = st
		}
	}
	return styles
}

func syntaxStyle(k filterlang.Kind, text string, th theme) lipgloss.Style {
	switch k {
	case filterlang.Field:
		return th.synField
	case filterlang.Operator, filterlang.Minus:
		return th.synOp
	case filterlang.Value:
		if filterlang.SeverityRank(text) >= 0 {
			return th.severityStyle(text)
		}
		return th.synValue
	case filterlang.String:
		return th.synString
	case filterlang.Keyword:
		return th.synKeyword
	case filterlang.Comment:
		return th.synComment
	case filterlang.LParen, filterlang.RParen:
		return th.synParen
	}
	return th.synText
}

// Highlight renders a filter with syntax colours on one line (used for
// history and status display).
func highlight(s string, th theme) string {
	var sb strings.Builder
	for _, t := range filterlang.Lex(s) {
		sb.WriteString(syntaxStyle(t.Kind, t.Text, th).Render(t.Text))
	}
	return sb.String()
}

// menuView renders the completion menu, or nil when closed.
func (e *editor) menuView(th theme, maxRows, maxWidth int) []string {
	if !e.menuOpen || len(e.comp.Items) == 0 {
		return nil
	}
	items := e.comp.Items
	rows := min(len(items), maxRows)
	first := 0
	if e.sel >= rows {
		first = e.sel - rows + 1
	}
	labelW, detailW := 0, 0
	for _, it := range items {
		labelW = max(labelW, lipgloss.Width(it.Label))
		detailW = max(detailW, lipgloss.Width(it.Detail))
	}
	labelW = min(labelW, maxWidth-4)
	detailW = min(detailW, max(0, maxWidth-labelW-5))
	var out []string
	for i := first; i < first+rows; i++ {
		it := items[i]
		marker := " "
		if i == e.sel {
			marker = ">"
		}
		label := padRight(truncate(it.Label, labelW), labelW)
		detail := padRight(truncate(it.Detail, detailW), detailW)
		if i == e.sel {
			out = append(out, th.menuSel.Render(marker+label+"  "+detail+" "))
		} else {
			out = append(out, th.menu.Render(marker+label+"  ")+th.menuDetail.Render(detail+" "))
		}
	}
	if len(items) > rows {
		more := padRight(" +"+itoa(len(items)-rows)+" more", labelW+detailW+4)
		out = append(out, th.menuDetail.Render(truncate(more, labelW+detailW+4)))
	}
	if th.plain {
		// Without colours the menu needs a frame to stand apart.
		return strings.Split(lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Render(strings.Join(out, "\n")), "\n")
	}
	return out
}
