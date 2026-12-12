package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// theme holds every style the UI uses. When colours are off (NO_COLOR or a
// dumb terminal) lipgloss renders plain text, so anything that relies on
// colour alone (selection, cursor) also gets a textual marker.
type theme struct {
	plain bool

	title, dim, faint, bold, key, accent lipgloss.Style
	border, borderFocus                  lipgloss.Style
	selected                             lipgloss.Style
	header                               lipgloss.Style
	errTitle, warn, ok                   lipgloss.Style
	cursor                               lipgloss.Style
	menu, menuSel, menuDetail            lipgloss.Style

	// filter syntax
	synField, synOp, synValue, synString, synKeyword, synText, synComment, synParen lipgloss.Style
	// JSON
	jsonKey, jsonString, jsonNumber, jsonBool, jsonNull lipgloss.Style
}

func newTheme() theme {
	c := func(s string) lipgloss.Color { return lipgloss.Color(s) }
	t := theme{plain: lipgloss.ColorProfile() == termenv.Ascii}
	t.title = lipgloss.NewStyle().Bold(true).Foreground(c("39"))
	t.dim = lipgloss.NewStyle().Foreground(c("245"))
	t.faint = lipgloss.NewStyle().Foreground(c("240"))
	t.bold = lipgloss.NewStyle().Bold(true)
	t.key = lipgloss.NewStyle().Bold(true).Foreground(c("117"))
	t.accent = lipgloss.NewStyle().Foreground(c("117"))
	t.border = lipgloss.NewStyle().Foreground(c("240"))
	t.borderFocus = lipgloss.NewStyle().Foreground(c("39"))
	t.selected = lipgloss.NewStyle().Background(c("237")).Bold(true)
	t.header = lipgloss.NewStyle().Foreground(c("245")).Bold(true)
	t.errTitle = lipgloss.NewStyle().Bold(true).Foreground(c("203"))
	t.warn = lipgloss.NewStyle().Foreground(c("214"))
	t.ok = lipgloss.NewStyle().Foreground(c("78"))
	t.cursor = lipgloss.NewStyle().Reverse(true)
	t.menu = lipgloss.NewStyle().Background(c("236")).Foreground(c("252"))
	t.menuSel = lipgloss.NewStyle().Background(c("25")).Foreground(c("231")).Bold(true)
	t.menuDetail = lipgloss.NewStyle().Background(c("236")).Foreground(c("244"))

	t.synField = lipgloss.NewStyle().Foreground(c("117"))
	t.synOp = lipgloss.NewStyle().Foreground(c("213"))
	t.synValue = lipgloss.NewStyle().Foreground(c("186"))
	t.synString = lipgloss.NewStyle().Foreground(c("150"))
	t.synKeyword = lipgloss.NewStyle().Foreground(c("204")).Bold(true)
	t.synText = lipgloss.NewStyle().Foreground(c("252"))
	t.synComment = lipgloss.NewStyle().Foreground(c("242")).Italic(true)
	t.synParen = lipgloss.NewStyle().Foreground(c("245"))

	t.jsonKey = lipgloss.NewStyle().Foreground(c("117"))
	t.jsonString = lipgloss.NewStyle().Foreground(c("150"))
	t.jsonNumber = lipgloss.NewStyle().Foreground(c("215"))
	t.jsonBool = lipgloss.NewStyle().Foreground(c("213"))
	t.jsonNull = lipgloss.NewStyle().Foreground(c("242"))
	return t
}

// severityStyle colours a severity name.
func (t theme) severityStyle(sev string) lipgloss.Style {
	c := func(s string) lipgloss.Color { return lipgloss.Color(s) }
	s := lipgloss.NewStyle()
	switch strings.ToUpper(sev) {
	case "DEBUG":
		return s.Foreground(c("243"))
	case "INFO":
		return s.Foreground(c("75"))
	case "NOTICE":
		return s.Foreground(c("80"))
	case "WARNING":
		return s.Foreground(c("214"))
	case "ERROR":
		return s.Foreground(c("203")).Bold(true)
	case "CRITICAL", "ALERT", "EMERGENCY":
		return s.Foreground(c("231")).Background(c("160")).Bold(true)
	}
	return s.Foreground(c("245"))
}

// shortSeverity fits a severity into five columns.
func shortSeverity(sev string) string {
	switch strings.ToUpper(sev) {
	case "", "DEFAULT":
		return "-"
	case "WARNING":
		return "WARN"
	case "CRITICAL":
		return "CRIT"
	case "EMERGENCY":
		return "EMERG"
	case "NOTICE":
		return "NOTE"
	}
	return strings.ToUpper(sev)
}
