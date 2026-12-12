package ui

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"
)

// copyToClipboard tries the platform clipboard tools and falls back to the
// OSC 52 escape sequence, which most terminals (and tmux with
// set-clipboard on) turn into a clipboard write, also over SSH.
// It reports how the text was copied.
func copyToClipboard(text string) (string, error) {
	var tools [][]string
	switch runtime.GOOS {
	case "darwin":
		tools = [][]string{{"pbcopy"}}
	case "windows":
		tools = [][]string{{"clip"}}
	default:
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			tools = append(tools, []string{"wl-copy"})
		}
		if os.Getenv("DISPLAY") != "" {
			tools = append(tools, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
		}
	}
	for _, t := range tools {
		if _, err := exec.LookPath(t[0]); err != nil {
			continue
		}
		cmd := exec.Command(t[0], t[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err == nil {
			return t[0], nil
		}
	}
	termenv.NewOutput(os.Stdout).Copy(text)
	return "terminal (OSC 52)", nil
}

// clipboardWriter is replaced in tests.
var clipboardWriter = copyToClipboard

// copyCmd copies text in the background and reports the result.
func copyCmd(text, done string) tea.Cmd {
	return func() tea.Msg {
		via, err := clipboardWriter(text)
		if err != nil {
			return flashMsg{"Copy failed: " + err.Error()}
		}
		if strings.HasPrefix(via, "terminal") {
			return flashMsg{done + " (via terminal escape; needs OSC 52 support)"}
		}
		return flashMsg{done}
	}
}
