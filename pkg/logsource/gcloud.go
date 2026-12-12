package logsource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// Gcloud reads logs by shelling out to `gcloud logging read`, which reuses
// the user's gcloud login and avoids separate application credentials.
type Gcloud struct {
	Binary  string        // defaults to "gcloud"
	Timeout time.Duration // per request; defaults to 60s
}

func (g Gcloud) bin() string {
	if g.Binary != "" {
		return g.Binary
	}
	return "gcloud"
}

// Query runs one page. gcloud has no page tokens, so the token is the
// timestamp of the oldest entry returned; the next page asks for entries
// strictly older than that.
func (g Gcloud) Query(ctx context.Context, req Request) (Page, error) {
	if strings.TrimSpace(req.Project) == "" {
		return Page{}, NoProjectError()
	}
	timeout := g.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	size := req.PageSize
	if size <= 0 {
		size = 100
	}
	filter := pagedFilter(req.Filter, req.PageToken)
	args := []string{"logging", "read", filter,
		"--project=" + req.Project,
		fmt.Sprintf("--limit=%d", size),
		"--order=desc",
		"--format=json",
	}
	cmd := exec.CommandContext(ctx, g.bin(), args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return Page{}, AsError(ctx.Err())
		}
		if errors.Is(err, exec.ErrNotFound) {
			return Page{}, Classify(err.Error())
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return Page{}, Classify(msg)
	}
	return parseGcloudPage(stdout.Bytes(), size)
}

func pagedFilter(filter, token string) string {
	if token == "" {
		return filter
	}
	bound := fmt.Sprintf(`timestamp<%q`, token)
	if strings.TrimSpace(filter) == "" {
		return bound
	}
	return "(" + filter + ") AND " + bound
}

func parseGcloudPage(out []byte, size int) (Page, error) {
	var raw []map[string]any
	if len(bytes.TrimSpace(out)) > 0 {
		if err := json.Unmarshal(out, &raw); err != nil {
			return Page{}, &Error{Kind: KindUnknown, Title: "Could not read gcloud output", Detail: err.Error()}
		}
	}
	page := Page{}
	for _, m := range raw {
		page.Entries = append(page.Entries, EntryFromMap(m))
	}
	sort.SliceStable(page.Entries, func(i, j int) bool {
		return page.Entries[i].Timestamp.After(page.Entries[j].Timestamp)
	})
	if len(page.Entries) >= size {
		page.NextPageToken = page.Entries[len(page.Entries)-1].Timestamp.UTC().Format(time.RFC3339Nano)
	}
	return page, nil
}

// ListProjects returns the project ids visible to the gcloud account.
func (g Gcloud) ListProjects(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, g.bin(), "projects", "list", "--format=value(projectId)").Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return nil, Classify(string(ee.Stderr))
		}
		return nil, AsError(err)
	}
	var projects []string
	for _, line := range strings.Split(string(out), "\n") {
		if p := strings.TrimSpace(line); p != "" {
			projects = append(projects, p)
		}
	}
	sort.Strings(projects)
	return projects, nil
}
