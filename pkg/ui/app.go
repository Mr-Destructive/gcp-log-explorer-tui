// Package ui is the terminal interface: a filter editor on top, a results
// table below, a detail view for one entry, and small pickers for the
// time range, severity and project.
package ui

import (
	"context"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/user/log-explorer-tui/pkg/filterlang"
	"github.com/user/log-explorer-tui/pkg/logsource"
	"github.com/user/log-explorer-tui/pkg/models"
)

// Options configures a new App.
type Options struct {
	Source   logsource.Source
	Project  string
	Projects []string // known project ids, offered in the project picker
	Query    string   // initial filter (without time range)
	Range    TimeRange
	// History holds previous queries, most recent first. SaveHistory, if
	// set, is called after each run with a non-empty query.
	History     []string
	SaveHistory func(query, project string) error
	Demo        bool
	PageSize    int
	Notice      string // shown in the status line at startup
	Now         func() time.Time
}

type screen int

const (
	screenResults screen = iota
	screenDetail
)

type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayHelp
	overlayRange
	overlayCustomRange
	overlaySeverity
	overlayProject
)

// App is the Bubble Tea model.
type App struct {
	src      logsource.Source
	project  string
	projects []string
	rng      TimeRange
	minSev   string
	local    bool
	follow   bool
	// followGen invalidates pending follow ticks when follow is toggled.
	followGen int
	demo      bool
	pageSize  int
	now       func() time.Time
	save      func(query, project string) error

	width, height int
	th            theme
	vocab         *filterlang.Vocabulary
	ed            *editor
	editing       bool // editor has focus
	screen        screen
	overlay       overlayKind

	// results
	entries     []models.LogEntry
	seen        map[string]bool
	cursor      int
	offset      int
	nextToken   string
	ran         bool
	loading     bool
	loadingMore bool
	err         *logsource.Error
	reqID       int
	cancel      context.CancelFunc
	ranQuery    string
	took        time.Duration
	started     time.Time
	spin        spinner.Model

	// detail view
	detailScroll int
	detailRaw    bool

	// pickers
	pickCursor      int
	pickInput       []rune
	helpScroll      int
	listingProjects bool
	customFrom      string
	customTo        string
	customField     int
	customErr       string

	flash    string
	flashSeq int
}

// New builds the app.
func New(o Options) *App {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.PageSize <= 0 {
		o.PageSize = 200
	}
	if o.Range == (TimeRange{}) {
		o.Range = DefaultRange
	}
	vocab := &filterlang.Vocabulary{}
	a := &App{
		src:      o.Source,
		project:  strings.TrimSpace(o.Project),
		projects: o.Projects,
		rng:      o.Range,
		demo:     o.Demo,
		pageSize: o.PageSize,
		now:      o.Now,
		save:     o.SaveHistory,
		width:    80,
		height:   24,
		th:       newTheme(),
		vocab:    vocab,
		ed:       newEditor(vocab, o.Now),
		seen:     map[string]bool{},
		spin:     spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		flash:    o.Notice,
	}
	a.ed.history = append([]string{}, o.History...)
	a.ed.SetValue(o.Query)
	return a
}

// Init runs the first query so logs appear without any typing.
func (a *App) Init() tea.Cmd {
	return a.run()
}

type resultMsg struct {
	id   int
	more bool
	page logsource.Page
	err  error
	took time.Duration
}

type followTickMsg struct{ id, gen int }

type followMsg struct {
	id, gen int
	page    logsource.Page
	err     error
}

type projectsMsg struct {
	projects []string
	err      error
}

type flashMsg struct{ text string }

type clearFlashMsg struct{ seq int }

const followEvery = 5 * time.Second

// effectiveFilter combines the time range, severity floor and query.
func (a *App) effectiveFilter(query string) string {
	var parts []string
	if !mentionsTimestamp(query) {
		parts = append(parts, a.rng.Filter(a.now()))
	}
	if a.minSev != "" {
		parts = append(parts, "severity>="+a.minSev)
	}
	if query != "" {
		if len(parts) > 0 {
			end := ")"
			if strings.Contains(query, "--") {
				end = "\n)" // a trailing comment would swallow the paren
			}
			query = "(" + query + end
		}
		parts = append(parts, query)
	}
	return strings.Join(parts, " AND ")
}

func mentionsTimestamp(q string) bool {
	for _, t := range filterlang.Lex(q) {
		if t.Kind == filterlang.Field && t.Text == "timestamp" {
			return true
		}
	}
	return false
}

// run starts a new query from the editor's text, cancelling any running one.
func (a *App) run() tea.Cmd {
	query := strings.TrimSpace(a.ed.Value())
	var cmds []tea.Cmd
	if strings.HasPrefix(query, "https://") || strings.HasPrefix(query, "http://") {
		q, _, err := NewShareLinkGenerator("").DecodeAnyLink(query)
		if err != nil {
			return a.setFlash("Could not read link: " + err.Error())
		}
		if p := strings.TrimSpace(q.Project); p != "" {
			a.project = p
		}
		query = strings.TrimSpace(q.Filter)
		a.ed.SetValue(query)
		cmds = append(cmds, a.setFlash("Loaded query from link"))
	}
	if query != "" {
		a.ed.pushHistory(query)
		if a.save != nil {
			_ = a.save(query, a.project)
		}
	}
	a.ranQuery = query
	a.stop()
	a.reqID++
	a.err = nil
	a.loadingMore = false
	if a.project == "" {
		a.err = logsource.NoProjectError()
		a.loading = false
		a.ran = true
		a.entries, a.nextToken = nil, ""
		return tea.Batch(cmds...)
	}
	a.loading = true
	a.started = a.now()
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	req := logsource.Request{Project: a.project, Filter: a.effectiveFilter(query), PageSize: a.pageSize}
	cmds = append(cmds, a.spin.Tick, fetch(ctx, a.src, req, a.reqID, false))
	return tea.Batch(cmds...)
}

func fetch(ctx context.Context, src logsource.Source, req logsource.Request, id int, more bool) tea.Cmd {
	return func() tea.Msg {
		start := time.Now()
		page, err := src.Query(ctx, req)
		return resultMsg{id: id, more: more, page: page, err: err, took: time.Since(start)}
	}
}

// stop cancels the running query, if any.
func (a *App) stop() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.loading, a.loadingMore = false, false
}

// loadMore fetches the next (older) page when one exists.
func (a *App) loadMore() tea.Cmd {
	if a.nextToken == "" || a.loading || a.loadingMore || a.err != nil {
		return nil
	}
	a.loadingMore = true
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	req := logsource.Request{Project: a.project, Filter: a.effectiveFilter(a.ranQuery), PageSize: a.pageSize, PageToken: a.nextToken}
	return tea.Batch(a.spin.Tick, fetch(ctx, a.src, req, a.reqID, true))
}

func (a *App) addEntries(entries []models.LogEntry, prepend bool) int {
	var fresh []models.LogEntry
	for _, e := range entries {
		key := e.ID + "|" + e.Timestamp.String()
		if e.ID != "" && a.seen[key] {
			continue
		}
		a.seen[key] = true
		if m, ok := e.Raw.(map[string]any); ok {
			a.vocab.Observe(m)
		}
		fresh = append(fresh, e)
	}
	if prepend {
		a.entries = append(fresh, a.entries...)
	} else {
		a.entries = append(a.entries, fresh...)
	}
	return len(fresh)
}

func (a *App) setFlash(s string) tea.Cmd {
	a.flash = s
	a.flashSeq++
	seq := a.flashSeq
	return tea.Tick(4*time.Second, func(time.Time) tea.Msg { return clearFlashMsg{seq} })
}

// Update implements tea.Model.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		a.clampScroll()
		return a, nil

	case spinner.TickMsg:
		if !a.loading && !a.loadingMore && !a.listingProjects {
			return a, nil
		}
		var cmd tea.Cmd
		a.spin, cmd = a.spin.Update(msg)
		return a, cmd

	case resultMsg:
		return a, a.handleResult(msg)

	case followTickMsg:
		if !a.follow || msg.id != a.reqID || msg.gen != a.followGen {
			return a, nil
		}
		return a, a.pollNewer()

	case followMsg:
		if msg.id != a.reqID || msg.gen != a.followGen || !a.follow {
			return a, nil
		}
		next := a.followTick()
		if msg.err != nil {
			return a, tea.Batch(next, a.setFlash("Follow: "+logsource.AsError(msg.err).Title))
		}
		added := a.addEntries(msg.page.Entries, true)
		if added > 0 && a.cursor > 0 {
			a.cursor += added
			a.offset += added
		}
		return a, next

	case projectsMsg:
		a.listingProjects = false
		if msg.err != nil {
			return a, a.setFlash("Could not list projects: " + logsource.AsError(msg.err).Title)
		}
		a.projects = mergeStrings(a.projects, msg.projects)
		return a, nil

	case flashMsg:
		return a, a.setFlash(msg.text)

	case clearFlashMsg:
		if msg.seq == a.flashSeq {
			a.flash = ""
		}
		return a, nil

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			a.stop()
			return a, tea.Quit
		}
		return a, a.handleKey(msg)
	}
	return a, nil
}

func (a *App) handleResult(msg resultMsg) tea.Cmd {
	if msg.id != a.reqID {
		return nil // stale
	}
	a.cancel = nil
	if msg.more {
		a.loadingMore = false
		if msg.err != nil {
			return a.setFlash("Loading more failed: " + logsource.AsError(msg.err).Error())
		}
		a.addEntries(msg.page.Entries, false)
		a.nextToken = msg.page.NextPageToken
		return nil
	}
	a.loading = false
	a.ran = true
	a.took = msg.took
	a.entries, a.seen = nil, map[string]bool{}
	a.cursor, a.offset, a.detailScroll = 0, 0, 0
	if msg.err != nil {
		a.err = logsource.AsError(msg.err)
		a.nextToken = ""
		if a.screen == screenDetail {
			a.screen = screenResults
		}
		return nil
	}
	a.addEntries(msg.page.Entries, false)
	a.nextToken = msg.page.NextPageToken
	if len(a.entries) == 0 && a.screen == screenDetail {
		a.screen = screenResults
	}
	if a.follow {
		a.followGen++ // a new query restarts the follow loop
		return a.followTick()
	}
	return nil
}

func (a *App) followTick() tea.Cmd {
	id, gen := a.reqID, a.followGen
	return tea.Tick(followEvery, func(time.Time) tea.Msg { return followTickMsg{id, gen} })
}

// pollNewer asks for entries newer than the newest one shown.
func (a *App) pollNewer() tea.Cmd {
	if a.loading || a.project == "" {
		return a.followTick()
	}
	filter := a.effectiveFilter(a.ranQuery)
	if len(a.entries) > 0 {
		newest := a.entries[0].Timestamp.UTC().Format(time.RFC3339Nano)
		filter = "(" + filter + `) AND timestamp>"` + newest + `"`
	}
	id, gen, src := a.reqID, a.followGen, a.src
	req := logsource.Request{Project: a.project, Filter: filter, PageSize: a.pageSize}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		page, err := src.Query(ctx, req)
		return followMsg{id: id, gen: gen, page: page, err: err}
	}
}

func mergeStrings(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range append(append([]string{}, a...), b...) {
		if s = strings.TrimSpace(s); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (a *App) selected() (models.LogEntry, bool) {
	if a.cursor < 0 || a.cursor >= len(a.entries) {
		return models.LogEntry{}, false
	}
	return a.entries[a.cursor], true
}

// Project is the currently selected project.
func (a *App) Project() string { return a.project }
