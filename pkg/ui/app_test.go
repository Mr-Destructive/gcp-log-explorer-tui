package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/user/log-explorer-tui/pkg/logsource"
)

var testNow = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

type harness struct {
	t      *testing.T
	a      *App
	saved  []string
	copied []string
}

func newHarness(t *testing.T, o Options) *harness {
	t.Helper()
	h := &harness{t: t}
	if o.Source == nil {
		d := logsource.NewDemo(testNow)
		d.Latency = 0
		d.Now = func() time.Time { return testNow }
		o.Source = d
	}
	if o.Project == "" {
		o.Project = logsource.DemoProject
	}
	o.Now = func() time.Time { return testNow }
	o.SaveHistory = func(q, p string) error { h.saved = append(h.saved, q); return nil }
	old := clipboardWriter
	clipboardWriter = func(s string) (string, error) { h.copied = append(h.copied, s); return "test", nil }
	t.Cleanup(func() { clipboardWriter = old })
	h.a = New(o)
	h.a.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	h.run(h.a.Init())
	return h
}

// run executes cmd and feeds resulting messages back into the model,
// skipping timers (spinner, flash expiry, follow) so tests stay fast.
func (h *harness) run(cmd tea.Cmd) {
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		done := make(chan tea.Msg, 1)
		go func() { done <- c() }()
		var msg tea.Msg
		select {
		case msg = <-done:
		case <-time.After(200 * time.Millisecond):
			continue // a timer
		}
		switch m := msg.(type) {
		case tea.BatchMsg:
			queue = append(queue, m...)
		case spinner.TickMsg, clearFlashMsg, followTickMsg, nil:
		default:
			_, next := h.a.Update(m)
			queue = append(queue, next)
		}
	}
}

func (h *harness) keys(keys ...string) {
	for _, k := range keys {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		case "up":
			msg = tea.KeyMsg{Type: tea.KeyUp}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "right":
			msg = tea.KeyMsg{Type: tea.KeyRight}
		case "backspace":
			msg = tea.KeyMsg{Type: tea.KeyBackspace}
		case "alt+enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter, Alt: true}
		case "ctrl+w":
			msg = tea.KeyMsg{Type: tea.KeyCtrlW}
		case "ctrl+u":
			msg = tea.KeyMsg{Type: tea.KeyCtrlU}
		case "end":
			msg = tea.KeyMsg{Type: tea.KeyEnd}
		case " ":
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		_, cmd := h.a.Update(msg)
		h.run(cmd)
	}
}

// typeText sends each rune as its own key press.
func (h *harness) typeText(s string) {
	for _, r := range s {
		if r == ' ' {
			h.keys(" ")
		} else {
			h.keys(string(r))
		}
	}
}

func (h *harness) view() string { return ansi.Strip(h.a.View()) }

func TestStartupShowsLogsWithoutTyping(t *testing.T) {
	h := newHarness(t, Options{})
	if len(h.a.entries) == 0 {
		t.Fatal("expected entries after startup")
	}
	v := h.view()
	for _, want := range []string{"demo-shop-prod", "Last 1 hour", "TIME", "SEV", "RESOURCE", "SUMMARY", "entries", "? help"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}
	for _, e := range h.a.entries {
		if e.Timestamp.Before(testNow.Add(-time.Hour)) {
			t.Fatalf("entry %v outside default 1h range", e.Timestamp)
		}
	}
}

func TestEffectiveFilter(t *testing.T) {
	a := New(Options{Now: func() time.Time { return testNow }})
	if got := a.effectiveFilter(""); got != `timestamp>="2026-12-12T11:00:00Z"` {
		t.Errorf("empty query: %s", got)
	}
	a.minSev = "ERROR"
	if got := a.effectiveFilter("a OR b"); got != `timestamp>="2026-12-12T11:00:00Z" AND severity>=ERROR AND (a OR b)` {
		t.Errorf("combined: %s", got)
	}
	if got := a.effectiveFilter("x -- note"); !strings.HasSuffix(got, "(x -- note\n)") {
		t.Errorf("comment must not swallow the closing paren: %q", got)
	}
	a.minSev = ""
	q := `timestamp>="2026-12-01T00:00:00Z" severity=ERROR`
	if got := a.effectiveFilter(q); got != q {
		t.Errorf("query with its own timestamp should not get the picker range: %s", got)
	}
}

func TestEditorFocusRunAndHistory(t *testing.T) {
	h := newHarness(t, Options{})
	h.keys("/")
	if !h.a.editing {
		t.Fatal("/ should focus the editor")
	}
	h.typeText("severity>=ER")
	h.keys("esc") // closes the completion menu first
	if !h.a.editing || h.a.ed.menuOpen {
		t.Fatal("first Esc should only close the completion menu")
	}
	h.typeText("ROR")
	h.keys("enter")
	if h.a.editing {
		t.Fatal("Enter should run and return focus to results")
	}
	if h.a.ranQuery != "severity>=ERROR" || len(h.saved) != 1 {
		t.Fatalf("ranQuery=%q saved=%v", h.a.ranQuery, h.saved)
	}
	for _, e := range h.a.entries {
		if e.Severity != "ERROR" && e.Severity != "CRITICAL" {
			t.Fatalf("unexpected severity %s", e.Severity)
		}
	}
	// History: Up recalls the previous query after clearing the editor.
	h.keys("/", "ctrl+u")
	if h.a.ed.Value() != "" {
		t.Fatalf("ctrl+u should clear, got %q", h.a.ed.Value())
	}
	h.keys("up")
	if h.a.ed.Value() != "severity>=ERROR" {
		t.Fatalf("history up = %q", h.a.ed.Value())
	}
	h.keys("down")
	if h.a.ed.Value() != "" {
		t.Fatalf("history down should restore the draft, got %q", h.a.ed.Value())
	}
	h.keys("esc")
	if h.a.editing {
		t.Fatal("Esc should leave the editor")
	}
}

func TestCompletionChainFieldOperatorValue(t *testing.T) {
	h := newHarness(t, Options{})
	h.keys("/")
	h.typeText("sev")
	if !h.a.ed.menuOpen {
		t.Fatal("typing a word should open the completion menu")
	}
	h.keys("tab") // severity
	if h.a.ed.Value() != "severity" || !h.a.ed.menuOpen || h.a.ed.comp.Items[0].Label != "=" {
		t.Fatalf("after field: %q menu=%v", h.a.ed.Value(), h.a.ed.menuOpen)
	}
	h.keys("down", "down", "down", "down", "enter") // >=
	if h.a.ed.Value() != "severity>=" {
		t.Fatalf("after operator: %q", h.a.ed.Value())
	}
	h.typeText("WA")
	h.keys("tab")
	if h.a.ed.Value() != "severity>=WARNING " || h.a.ed.menuOpen {
		t.Fatalf("after value: %q menu=%v", h.a.ed.Value(), h.a.ed.menuOpen)
	}
	// Enter without a highlighted item runs the query.
	h.typeText("pay")
	h.keys("enter")
	if h.a.editing || h.a.ranQuery != "severity>=WARNING pay" {
		t.Fatalf("Enter should run: editing=%v ran=%q", h.a.editing, h.a.ranQuery)
	}
}

func TestCompletionOffersLabelsSeenInResults(t *testing.T) {
	h := newHarness(t, Options{})
	h.keys("/")
	h.typeText("labels.env=")
	labels := []string{}
	for _, it := range h.a.ed.comp.Items {
		labels = append(labels, it.Label)
	}
	if len(labels) == 0 || labels[0] != "prod" {
		t.Fatalf("expected seen label value prod, got %v", labels)
	}
}

func TestEditorMultilineAndWordDelete(t *testing.T) {
	h := newHarness(t, Options{})
	h.keys("/")
	h.typeText("severity=ERROR")
	h.keys("alt+enter")
	h.typeText("textPayload:panic")
	if h.a.ed.Value() != "severity=ERROR\ntextPayload:panic" {
		t.Fatalf("value %q", h.a.ed.Value())
	}
	if h.a.editorHeight() != 4 {
		t.Fatalf("editor should grow to two lines, height %d", h.a.editorHeight())
	}
	h.keys("ctrl+w")
	if h.a.ed.Value() != "severity=ERROR\ntextPayload:" {
		t.Fatalf("ctrl+w: %q", h.a.ed.Value())
	}
	if h.a.ed.menuOpen {
		h.keys("esc")
	}
	h.keys("up") // moves to the first line rather than history
	if h.a.ed.Value() != "severity=ERROR\ntextPayload:" || h.a.ed.pos > len("severity=ERROR") {
		t.Fatalf("up in multi-line text should move the cursor, pos %d", h.a.ed.pos)
	}
}

func TestDetailViewNavigation(t *testing.T) {
	h := newHarness(t, Options{})
	h.keys("enter")
	if h.a.screen != screenDetail {
		t.Fatal("Enter should open the detail view")
	}
	if v := h.view(); !strings.Contains(v, "Payload") || !strings.Contains(v, "entry 1 of") {
		t.Fatalf("detail view:\n%s", v)
	}
	h.keys("right")
	if h.a.cursor != 1 {
		t.Fatalf("right should go to the next entry, cursor %d", h.a.cursor)
	}
	h.keys("J")
	if !strings.Contains(h.view(), "Full entry (JSON)") {
		t.Fatal("J should show the full JSON")
	}
	h.keys("y", "Y")
	if len(h.copied) != 2 || !strings.Contains(h.copied[1], `"insertId"`) {
		t.Fatalf("copied %v", h.copied)
	}
	h.keys("esc")
	if h.a.screen != screenResults {
		t.Fatal("Esc should return to results")
	}
}

func TestRapidKeysAreSplit(t *testing.T) {
	h := newHarness(t, Options{})
	h.keys("jjj")
	if h.a.cursor != 3 {
		t.Fatalf("cursor %d, want 3", h.a.cursor)
	}
}

func TestScrollingLoadsMore(t *testing.T) {
	h := newHarness(t, Options{PageSize: 50})
	if len(h.a.entries) != 50 || h.a.nextToken == "" {
		t.Fatalf("first page %d token %q", len(h.a.entries), h.a.nextToken)
	}
	h.keys("G")
	if len(h.a.entries) <= 50 {
		t.Fatalf("jumping to the end should load more, have %d", len(h.a.entries))
	}
	seen := map[string]bool{}
	for i, e := range h.a.entries {
		if seen[e.ID] {
			t.Fatalf("duplicate entry %s", e.ID)
		}
		seen[e.ID] = true
		if i > 0 && e.Timestamp.After(h.a.entries[i-1].Timestamp) {
			t.Fatal("entries should stay newest first")
		}
	}
}

func TestTimeRangePicker(t *testing.T) {
	h := newHarness(t, Options{})
	h.keys("t")
	if h.a.overlay != overlayRange || h.a.pickCursor != 2 {
		t.Fatalf("overlay %v cursor %d", h.a.overlay, h.a.pickCursor)
	}
	h.keys("2")
	if h.a.overlay != overlayNone || h.a.rng.Last != 15*time.Minute {
		t.Fatalf("range %v", h.a.rng)
	}
	if !strings.Contains(h.view(), "Last 15 minutes") {
		t.Fatal("header should show the new range")
	}
	h.keys("t", "8")
	if h.a.overlay != overlayCustomRange {
		t.Fatal("8 should open the custom range form")
	}
	h.keys("ctrl+u")
	h.typeText("yesterday-ish")
	h.keys("enter")
	if h.a.customErr == "" || h.a.overlay != overlayCustomRange {
		t.Fatal("bad input should show an error and keep the form open")
	}
	h.keys("ctrl+u")
	h.typeText("3h")
	h.keys("tab", "ctrl+u")
	h.typeText("1h")
	h.keys("enter")
	if h.a.overlay != overlayNone || !h.a.rng.From.Equal(testNow.Add(-3*time.Hour)) || !h.a.rng.To.Equal(testNow.Add(-time.Hour)) {
		t.Fatalf("custom range %+v", h.a.rng)
	}
	h.keys("t", "esc")
	if h.a.overlay != overlayNone {
		t.Fatal("Esc should close the picker")
	}
}

func TestSeverityPicker(t *testing.T) {
	h := newHarness(t, Options{})
	h.keys("s", "down", "down", "down", "down", "down", "enter")
	if h.a.minSev != "ERROR" {
		t.Fatalf("minSev %q", h.a.minSev)
	}
	if !strings.Contains(h.view(), "ERROR and up") {
		t.Fatal("header should show the severity floor")
	}
	h.keys("s", "enter")
	if h.a.minSev != "ERROR" {
		t.Fatal("picker should open on the current value")
	}
}

func TestProjectPickerAndErrorStates(t *testing.T) {
	h := newHarness(t, Options{})
	h.keys("p")
	h.typeText("no-acc")
	h.keys("enter")
	if h.a.project != logsource.DemoNoAccess {
		t.Fatalf("project %q", h.a.project)
	}
	v := h.view()
	if !strings.Contains(v, "Permission denied") || !strings.Contains(v, "roles/logging.viewer") {
		t.Fatalf("permission error not shown:\n%s", v)
	}
	h.keys("p")
	h.typeText("quota")
	h.keys("enter")
	if v := h.view(); !strings.Contains(v, "Quota exceeded") {
		t.Fatalf("quota error not shown:\n%s", v)
	}
	h.keys("p")
	h.typeText("brand-new-project")
	h.keys("enter")
	if h.a.project != "brand-new-project" {
		t.Fatalf("typed project not used: %q", h.a.project)
	}
}

func TestNoProjectShowsHowToFixIt(t *testing.T) {
	h := newHarness(t, Options{Project: " "})
	v := h.view()
	if !strings.Contains(v, "No project configured") || !strings.Contains(v, "gcloud config set project") {
		t.Fatalf("view:\n%s", v)
	}
}

func TestInvalidFilterIsExplained(t *testing.T) {
	h := newHarness(t, Options{Query: "severity=ERROR AND ("})
	v := h.view()
	if !strings.Contains(v, "Invalid filter") || !strings.Contains(v, "Likely problem") {
		t.Fatalf("view:\n%s", v)
	}
}

func TestEmptyResultsSuggestNextSteps(t *testing.T) {
	h := newHarness(t, Options{Query: "no-such-text-anywhere"})
	if v := h.view(); !strings.Contains(v, "No entries in last 1 hour") || !strings.Contains(v, "Press t") {
		t.Fatalf("view:\n%s", v)
	}
}

func TestPastedConsoleLinkLoadsQuery(t *testing.T) {
	h := newHarness(t, Options{})
	link := NewShareLinkGenerator("").GetQueryURL(logsource.DemoStagingProject, "severity>=WARNING")
	h.keys("/")
	_, cmd := h.a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(link), Paste: true})
	h.run(cmd)
	h.keys("enter")
	if h.a.project != logsource.DemoStagingProject || h.a.ed.Value() != "severity>=WARNING" {
		t.Fatalf("project %q query %q", h.a.project, h.a.ed.Value())
	}
}

func TestQuitKeys(t *testing.T) {
	h := newHarness(t, Options{})
	_, cmd := h.a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Fatal("q should quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q should return tea.Quit")
	}
	h.keys("/")
	_, cmd = h.a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if h.a.ed.Value() != "q" {
		t.Fatal("q in the editor should type, not quit")
	}
	_ = cmd
}

// Every screen must fill the terminal exactly, without overlong lines.
func TestViewFitsTerminal(t *testing.T) {
	h := newHarness(t, Options{})
	states := map[string]func(){
		"results": func() {},
		"editor":  func() { h.keys("/"); h.typeText("sev") },
		"detail":  func() { h.keys("enter") },
		"raw":     func() { h.keys("enter", "J") },
		"help":    func() { h.keys("?") },
		"range":   func() { h.keys("t") },
		"custom":  func() { h.keys("t", "8") },
		"sev":     func() { h.keys("s") },
		"project": func() { h.keys("p") },
	}
	sizes := [][2]int{{80, 24}, {50, 12}, {140, 40}, {220, 60}, {30, 8}}
	for name, enter := range states {
		for _, sz := range sizes {
			h.a.overlay, h.a.editing, h.a.screen = overlayNone, false, screenResults
			h.a.ed.SetValue("")
			enter()
			h.a.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			lines := strings.Split(h.a.View(), "\n")
			if sz[0] >= minWidth && len(lines) != sz[1] {
				t.Errorf("%s at %v: %d lines", name, sz, len(lines))
			}
			for i, l := range lines {
				if w := ansi.StringWidth(l); w > sz[0] {
					t.Errorf("%s at %v: line %d is %d wide: %q", name, sz, i, w, ansi.Strip(l))
				}
			}
		}
	}
}

func TestNoColorHasNoEscapesAndMarksSelection(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.Ascii)
	defer lipgloss.SetColorProfile(old)
	h := newHarness(t, Options{})
	v := h.a.View()
	if strings.Contains(v, "\x1b") {
		t.Fatal("NO_COLOR output contains escape sequences")
	}
	if !strings.Contains(v, "\n> ") {
		t.Fatal("selected row needs a visible marker without colour")
	}
	h.keys("/")
	if !strings.Contains(h.a.View(), "_") {
		t.Fatal("editor cursor needs a visible marker without colour")
	}
}

func TestColorOutputHighlightsQuery(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI256)
	defer lipgloss.SetColorProfile(old)
	th := newTheme()
	out := highlight(`severity>=ERROR AND "x"`, th)
	if ansi.Strip(out) != `severity>=ERROR AND "x"` {
		t.Fatalf("highlight changed the text: %q", ansi.Strip(out))
	}
	if strings.Count(out, "\x1b[") < 4 {
		t.Fatalf("expected several coloured tokens: %q", out)
	}
}

func TestFollowPrependsNewEntries(t *testing.T) {
	now := testNow
	d := logsource.NewDemo(testNow)
	d.Latency = 0
	d.Now = func() time.Time { return now }
	h := newHarness(t, Options{Source: d})
	before := len(h.a.entries)
	h.keys("f")
	if !h.a.follow {
		t.Fatal("f should turn follow on")
	}
	now = now.Add(30 * time.Second)
	h.run(h.a.pollNewer())
	if len(h.a.entries) <= before {
		t.Fatalf("follow should add entries: %d -> %d", before, len(h.a.entries))
	}
	if !h.a.entries[0].Timestamp.After(testNow.Add(-time.Second)) {
		t.Fatal("new entries should be at the top")
	}
}
