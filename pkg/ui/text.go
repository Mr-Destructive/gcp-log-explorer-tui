package ui

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func itoa(n int) string { return strconv.Itoa(n) }

// truncate shortens s (which may contain ANSI codes) to width cells.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

// padRight pads s with spaces to width cells.
func padRight(s string, width int) string {
	if w := lipgloss.Width(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

// fit truncates or pads s to exactly width cells.
func fit(s string, width int) string { return padRight(truncate(s, width), width) }

// oneLine flattens text for a table cell: control characters become
// spaces and runs of whitespace collapse.
func oneLine(s string) string {
	var sb strings.Builder
	space := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' {
			if !space {
				sb.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		sb.WriteRune(r)
	}
	return strings.TrimSpace(sb.String())
}

// sanitize removes terminal control sequences from untrusted text while
// keeping newlines, so log content cannot move the cursor or recolour the
// screen.
func sanitize(s string) string {
	s = ansi.Strip(s)
	var sb strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			sb.WriteRune(r)
		case r == '\t':
			sb.WriteString("    ")
		case r < 0x20 || r == 0x7f:
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// overlay draws block onto base starting at row y, column x.
func overlay(base []string, block []string, x, y int) []string {
	out := append([]string{}, base...)
	for i, line := range block {
		row := y + i
		if row < 0 || row >= len(out) {
			continue
		}
		bg := out[row]
		bw := ansi.StringWidth(bg)
		if bw < x {
			bg += strings.Repeat(" ", x-bw)
			bw = x
		}
		left := ansi.Truncate(bg, x, "")
		right := ""
		if end := x + ansi.StringWidth(line); end < bw {
			right = ansi.TruncateLeft(bg, end, "")
		}
		reset := ""
		if strings.Contains(bg, "\x1b") || strings.Contains(line, "\x1b") {
			reset = "\x1b[0m" // keep styles from bleeding across the seams
		}
		out[row] = left + reset + line + reset + right
	}
	return out
}
