package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/user/log-explorer-tui/pkg/config"
	"github.com/user/log-explorer-tui/pkg/logsource"
	"github.com/user/log-explorer-tui/pkg/ui"
)

func main() {
	projectFlag := flag.String("project", "", "GCP project id (default: last used, $GOOGLE_CLOUD_PROJECT, or gcloud config)")
	queryFlag := flag.String("query", "", "initial Logging filter, e.g. 'severity>=ERROR'")
	rangeFlag := flag.String("range", "1h", "initial time range ending now, e.g. 15m, 6h, 7d")
	linkFlag := flag.String("link", "", "load a Cloud Console link or project:filter string at startup")
	demoFlag := flag.Bool("demo", false, "use generated demo logs instead of gcloud (no GCP access needed)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: log-explorer [flags]\n\nBrowse Cloud Logging entries in the terminal. Press ? inside for keys.\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	rng, err := parseRange(*rangeFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not read config: %v\n", err)
	}
	state, err := config.LoadState()
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not read saved state: %v\n", err)
	}

	opts := ui.Options{
		Query: strings.TrimSpace(*queryFlag),
		Range: rng,
	}

	linkProject := ""
	if link := strings.TrimSpace(*linkFlag); link != "" {
		q, fs, err := ui.NewShareLinkGenerator("").DecodeAnyLink(link)
		if err != nil {
			opts.Notice = "Could not read --link: " + err.Error()
		} else {
			fs = ui.NormalizeLoadedFilterState(fs)
			linkProject = q.Project
			opts.Query = strings.TrimSpace(q.Filter)
			if !fs.TimeRange.Start.IsZero() {
				opts.Range = ui.TimeRange{From: fs.TimeRange.Start, To: fs.TimeRange.End}
			}
		}
	}

	history, _ := config.LoadQueryHistory()
	maxHistory := cfg.MaxHistoryEntries
	if maxHistory <= 0 {
		maxHistory = 200
	}
	opts.History = historyFilters(history)
	opts.SaveHistory = func(query, project string) error {
		history = config.AddQueryToHistory(history, query, project, maxHistory)
		return config.SaveQueryHistory(history)
	}

	if *demoFlag {
		opts.Source = logsource.NewDemo(time.Now())
		opts.Project = logsource.DemoProject
		opts.Demo = true
		opts.SaveHistory = nil // keep demo queries out of the real history
	} else {
		opts.Source = logsource.Gcloud{}
		opts.Project = strings.TrimSpace(*projectFlag)
		if opts.Project == "" {
			opts.Project = resolveStartupProject(state.CurrentProject, os.Getenv("GOOGLE_CLOUD_PROJECT"), getGcloudProject(), linkProject)
		}
		opts.Projects = knownProjects(state.CurrentProject, history)
	}

	app := ui.New(opts)
	final, err := tea.NewProgram(app, tea.WithAltScreen()).Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	if a, ok := final.(*ui.App); ok && !*demoFlag && a.Project() != "" {
		state.CurrentProject = a.Project()
		if err := config.SaveState(state); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not save state: %v\n", err)
		}
	}
}

// parseRange accepts Go durations plus a day suffix (7d).
func parseRange(s string) (ui.TimeRange, error) {
	d, err := time.ParseDuration(s)
	var days int
	if n, scanErr := fmt.Sscanf(s, "%dd", &days); scanErr == nil && n == 1 && fmt.Sprintf("%dd", days) == s {
		d, err = time.Duration(days)*24*time.Hour, nil
	}
	if err != nil || d <= 0 {
		return ui.TimeRange{}, fmt.Errorf("invalid --range %q: use a duration like 15m, 1h or 7d", s)
	}
	return ui.TimeRange{Last: d}, nil
}

func historyFilters(h config.QueryHistory) []string {
	seen := map[string]bool{}
	var out []string
	for _, q := range h.Queries {
		f := strings.TrimSpace(q.Filter)
		if f != "" && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// knownProjects lists projects from the gcloud config, the environment and
// query history, for the project picker.
func knownProjects(saved string, h config.QueryHistory) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p = strings.TrimSpace(p); p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	add(saved)
	add(os.Getenv("GOOGLE_CLOUD_PROJECT"))
	add(os.Getenv("CLOUDSDK_CORE_PROJECT"))
	for _, p := range gcloudConfigProjects() {
		add(p)
	}
	for _, q := range h.Queries {
		add(q.Project)
	}
	return out
}

func resolveStartupProject(stateProject, envProject, gcloudProject, linkProject string) string {
	for _, p := range []string{linkProject, stateProject, envProject, gcloudProject} {
		if p = strings.TrimSpace(p); p != "" {
			return p
		}
	}
	return ""
}

func gcloudConfigDir() string {
	if dir := os.Getenv("CLOUDSDK_CONFIG"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "gcloud")
}

// getGcloudProject reads the active gcloud configuration's project without
// running gcloud.
func getGcloudProject() string {
	dir := gcloudConfigDir()
	if dir == "" {
		return ""
	}
	active := "default"
	if b, err := os.ReadFile(filepath.Join(dir, "active_config")); err == nil && strings.TrimSpace(string(b)) != "" {
		active = strings.TrimSpace(string(b))
	}
	for _, path := range []string{
		filepath.Join(dir, "configurations", "config_"+active),
		filepath.Join(dir, "properties"),
	} {
		if b, err := os.ReadFile(path); err == nil {
			if p := parseProjectFromGcloudConfig(string(b)); p != "" {
				return p
			}
		}
	}
	return ""
}

// gcloudConfigProjects returns the project of every gcloud configuration.
func gcloudConfigProjects() []string {
	dir := gcloudConfigDir()
	if dir == "" {
		return nil
	}
	var out []string
	paths, _ := filepath.Glob(filepath.Join(dir, "configurations", "config_*"))
	for _, path := range append(paths, filepath.Join(dir, "properties")) {
		if b, err := os.ReadFile(path); err == nil {
			if p := parseProjectFromGcloudConfig(string(b)); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func parseProjectFromGcloudConfig(contents string) string {
	for _, line := range strings.Split(contents, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(key) == "project" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
