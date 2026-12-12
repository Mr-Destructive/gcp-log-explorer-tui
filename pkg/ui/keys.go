package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/user/log-explorer-tui/pkg/filterlang"
	"github.com/user/log-explorer-tui/pkg/logsource"
)

func (a *App) handleKey(msg tea.KeyMsg) tea.Cmd {
	// Several runes can arrive in one message (fast typing, key repeat).
	// Outside text inputs each one is a separate command.
	textInput := a.editing || a.overlay == overlayProject || a.overlay == overlayCustomRange
	if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Paste && !textInput {
		var cmds []tea.Cmd
		for _, r := range msg.Runes {
			cmds = append(cmds, a.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}))
		}
		return tea.Batch(cmds...)
	}
	if a.overlay != overlayNone {
		return a.handleOverlayKey(msg)
	}
	if a.editing {
		return a.handleEditorKey(msg)
	}
	if a.screen == screenDetail {
		return a.handleDetailKey(msg)
	}
	return a.handleResultsKey(msg)
}

func (a *App) handleEditorKey(msg tea.KeyMsg) tea.Cmd {
	if msg.String() == "f1" {
		a.openOverlay(overlayHelp)
		return nil
	}
	switch a.ed.Update(msg) {
	case editRun:
		a.editing = false
		a.screen = screenResults
		return a.run()
	case editBlur:
		a.editing = false
	}
	return nil
}

func (a *App) focusEditor() {
	a.editing = true
	a.screen = screenResults
	a.ed.pos = len(a.ed.buf)
	a.ed.closeMenu()
}

func (a *App) handleResultsKey(msg tea.KeyMsg) tea.Cmd {
	page := max(1, a.tableRows()-1)
	switch msg.String() {
	case "q", "ctrl+d":
		a.stop()
		return tea.Quit
	case "/", "tab", "i", "e":
		a.focusEditor()
	case "esc":
		if a.loading || a.loadingMore {
			a.stop()
			return a.setFlash("Query cancelled")
		}
		a.flash = ""
	case "down", "j":
		return a.move(1)
	case "up", "k":
		return a.move(-1)
	case "pgdown", "ctrl+f", " ":
		return a.move(page)
	case "pgup", "ctrl+b":
		return a.move(-page)
	case "ctrl+u":
		return a.move(-page / 2)
	case "home", "g":
		return a.move(-len(a.entries))
	case "end", "G":
		return a.move(len(a.entries))
	case "enter", "right", "l":
		if _, ok := a.selected(); ok {
			a.screen = screenDetail
			a.detailScroll = 0
		}
	case "r", "ctrl+r", "f5":
		return a.run()
	case "t":
		a.openOverlay(overlayRange)
	case "s":
		a.openOverlay(overlaySeverity)
	case "p":
		return a.openProjectPicker()
	case "z":
		a.local = !a.local
		if a.local {
			return a.setFlash("Times shown in local time (" + time.Now().Format("MST") + ")")
		}
		return a.setFlash("Times shown in UTC")
	case "f":
		return a.toggleFollow()
	case "y":
		return a.copySelected(false)
	case "Y":
		return a.copySelected(true)
	case "L":
		return a.copyLink(a.effectiveFilter(a.ranQuery), "Copied Cloud Console link for this query")
	case "?", "f1":
		a.openOverlay(overlayHelp)
	}
	return nil
}

func (a *App) toggleFollow() tea.Cmd {
	a.follow = !a.follow
	a.followGen++
	if !a.follow {
		return a.setFlash("Follow off")
	}
	if a.rng.Last == 0 && !a.rng.To.IsZero() {
		a.follow = false
		return a.setFlash("Follow needs a range that ends now; press t to pick one")
	}
	return tea.Batch(a.setFlash(fmt.Sprintf("Following: new entries appear at the top every %s", followEvery)), a.followTick())
}

// move changes the selected row and loads more when near the end.
func (a *App) move(delta int) tea.Cmd {
	if len(a.entries) == 0 {
		return nil
	}
	a.cursor = max(0, min(len(a.entries)-1, a.cursor+delta))
	a.clampScroll()
	if len(a.entries)-a.cursor <= max(20, a.tableRows()) {
		return a.loadMore()
	}
	return nil
}

func (a *App) handleDetailKey(msg tea.KeyMsg) tea.Cmd {
	page := max(1, a.detailRows()-1)
	switch msg.String() {
	case "esc", "q", "backspace", "enter":
		a.screen = screenResults
	case "down", "j":
		a.detailScroll++
	case "up", "k":
		a.detailScroll--
	case "pgdown", " ", "ctrl+f":
		a.detailScroll += page
	case "pgup", "ctrl+b":
		a.detailScroll -= page
	case "home", "g":
		a.detailScroll = 0
	case "end", "G":
		a.detailScroll = 1 << 30
	case "right", "l", "n":
		cmd := a.move(1)
		a.detailScroll = 0
		return cmd
	case "left", "h", "N":
		a.detailScroll = 0
		return a.move(-1)
	case "J":
		a.detailRaw = !a.detailRaw
		a.detailScroll = 0
	case "y":
		return a.copySelected(false)
	case "Y":
		return a.copySelected(true)
	case "L":
		if e, ok := a.selected(); ok {
			ts := e.Timestamp.UTC()
			filter := fmt.Sprintf(`insertId=%q AND timestamp>="%s" AND timestamp<="%s"`, e.ID,
				ts.Add(-time.Minute).Format(time.RFC3339), ts.Add(time.Minute).Format(time.RFC3339))
			return a.copyLink(filter, "Copied Cloud Console link for this entry")
		}
	case "z":
		a.local = !a.local
	case "?", "f1":
		a.openOverlay(overlayHelp)
	}
	a.clampDetail()
	return nil
}

func (a *App) copySelected(full bool) tea.Cmd {
	e, ok := a.selected()
	if !ok {
		return a.setFlash("Nothing selected")
	}
	if full {
		return copyCmd(entryJSON(e), "Copied entry as JSON")
	}
	return copyCmd(payloadText(e), "Copied payload")
}

func (a *App) copyLink(filter, done string) tea.Cmd {
	if a.project == "" {
		return a.setFlash("No project selected")
	}
	return copyCmd(NewShareLinkGenerator("").GetQueryURL(a.project, filter), done)
}

func (a *App) openOverlay(o overlayKind) {
	a.overlay = o
	a.pickCursor = 0
	a.helpScroll = 0
	switch o {
	case overlayRange:
		a.pickCursor = len(presets) // "Custom" unless a preset matches
		for i, p := range presets {
			if a.rng.Last == p.d {
				a.pickCursor = i
			}
		}
	case overlaySeverity:
		// Row 0 is "any severity" in place of DEFAULT, row i is Severities[i].
		a.pickCursor = max(0, filterlang.SeverityRank(a.minSev))
	case overlayCustomRange:
		loc := a.loc()
		from, to := a.rng.Bounds(a.now())
		a.customFrom = from.In(loc).Format("2006-01-02 15:04")
		a.customTo = "now"
		if !to.IsZero() {
			a.customTo = to.In(loc).Format("2006-01-02 15:04")
		}
		a.customField, a.customErr = 0, ""
	}
}

func (a *App) loc() *time.Location {
	if a.local {
		return time.Local
	}
	return time.UTC
}

func (a *App) openProjectPicker() tea.Cmd {
	a.openOverlay(overlayProject)
	a.pickInput = nil
	lister, ok := a.src.(logsource.ProjectLister)
	if !ok || a.listingProjects {
		return nil
	}
	a.listingProjects = true
	return tea.Batch(a.spin.Tick, func() tea.Msg {
		ps, err := lister.ListProjects(context.Background())
		return projectsMsg{ps, err}
	})
}

// projectChoices are the projects matching the typed text.
func (a *App) projectChoices() []string {
	all := mergeStrings([]string{a.project}, a.projects)
	q := strings.ToLower(strings.TrimSpace(string(a.pickInput)))
	var out []string
	for _, p := range all {
		if q == "" || strings.Contains(strings.ToLower(p), q) {
			out = append(out, p)
		}
	}
	return out
}

func (a *App) handleOverlayKey(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	switch a.overlay {
	case overlayHelp:
		switch key {
		case "down", "j":
			a.helpScroll++
		case "up", "k":
			a.helpScroll = max(0, a.helpScroll-1)
		case "pgdown", " ":
			a.helpScroll += 10
		case "pgup":
			a.helpScroll = max(0, a.helpScroll-10)
		default:
			a.overlay = overlayNone
		}
		return nil

	case overlayRange:
		n := len(presets) + 1
		switch key {
		case "esc", "q", "t":
			a.overlay = overlayNone
		case "down", "j", "tab":
			a.pickCursor = (a.pickCursor + 1) % n
		case "up", "k", "shift+tab":
			a.pickCursor = (a.pickCursor + n - 1) % n
		case "enter":
			return a.chooseRange(a.pickCursor)
		default:
			if len(key) == 1 && key[0] >= '1' && int(key[0]-'1') < n {
				return a.chooseRange(int(key[0] - '1'))
			}
		}
		return nil

	case overlayCustomRange:
		return a.handleCustomRangeKey(msg)

	case overlaySeverity:
		n := len(filterlang.Severities)
		switch key {
		case "esc", "q", "s":
			a.overlay = overlayNone
		case "down", "j", "tab":
			a.pickCursor = (a.pickCursor + 1) % n
		case "up", "k", "shift+tab":
			a.pickCursor = (a.pickCursor + n - 1) % n
		case "enter":
			a.overlay = overlayNone
			a.minSev = ""
			if a.pickCursor > 0 {
				a.minSev = filterlang.Severities[a.pickCursor]
			}
			return a.run()
		}
		return nil

	case overlayProject:
		choices := a.projectChoices()
		switch key {
		case "esc":
			a.overlay = overlayNone
		case "down", "tab", "ctrl+n":
			if len(choices) > 0 {
				a.pickCursor = (a.pickCursor + 1) % len(choices)
			}
		case "up", "shift+tab", "ctrl+p":
			if len(choices) > 0 {
				a.pickCursor = (a.pickCursor + len(choices) - 1) % len(choices)
			}
		case "enter":
			choice := strings.TrimSpace(string(a.pickInput))
			if a.pickCursor < len(choices) {
				choice = choices[a.pickCursor]
			}
			if choice == "" {
				return nil
			}
			a.overlay = overlayNone
			a.project = choice
			a.projects = mergeStrings(a.projects, []string{choice})
			return a.run()
		case "backspace":
			if len(a.pickInput) > 0 {
				a.pickInput = a.pickInput[:len(a.pickInput)-1]
			}
			a.pickCursor = 0
		case "ctrl+u":
			a.pickInput = nil
			a.pickCursor = 0
		default:
			if msg.Type == tea.KeyRunes {
				a.pickInput = append(a.pickInput, msg.Runes...)
				a.pickCursor = 0
			}
		}
		return nil
	}
	return nil
}

func (a *App) chooseRange(i int) tea.Cmd {
	if i >= len(presets) {
		a.openOverlay(overlayCustomRange)
		return nil
	}
	a.overlay = overlayNone
	a.rng = TimeRange{Last: presets[i].d}
	return a.run()
}

func (a *App) handleCustomRangeKey(msg tea.KeyMsg) tea.Cmd {
	field := &a.customFrom
	if a.customField == 1 {
		field = &a.customTo
	}
	switch msg.String() {
	case "esc":
		a.openOverlay(overlayRange)
	case "tab", "down", "shift+tab", "up":
		a.customField = 1 - a.customField
	case "backspace":
		if r := []rune(*field); len(r) > 0 {
			*field = string(r[:len(r)-1])
		}
	case "ctrl+u":
		*field = ""
	case "enter":
		now := a.now()
		from, err := parseTimeInput(a.customFrom, now, a.loc())
		if err != nil {
			a.customErr = "From: " + err.Error()
			return nil
		}
		to, err := parseTimeInput(a.customTo, now, a.loc())
		if err != nil {
			a.customErr = "To: " + err.Error()
			return nil
		}
		if !from.Before(to) {
			a.customErr = "From must be before To"
			return nil
		}
		a.rng = TimeRange{From: from}
		if s := strings.TrimSpace(strings.ToLower(a.customTo)); s != "now" && s != "" {
			a.rng.To = to
		}
		a.overlay = overlayNone
		return a.run()
	default:
		if msg.Type == tea.KeySpace {
			*field += " "
		} else if msg.Type == tea.KeyRunes {
			*field += string(msg.Runes)
		}
	}
	a.customErr = ""
	return nil
}
