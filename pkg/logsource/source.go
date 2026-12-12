// Package logsource defines where log entries come from. The UI talks to a
// Source; production uses gcloud, --demo uses a generated in-memory set.
package logsource

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/user/log-explorer-tui/pkg/models"
)

// Request asks for one page of entries, newest first.
type Request struct {
	Project   string
	Filter    string // complete filter, including any time bounds
	PageSize  int
	PageToken string // empty for the first page
}

// Page is one batch of results. NextPageToken is empty when there are no
// older entries left.
type Page struct {
	Entries       []models.LogEntry
	NextPageToken string
}

// Source fetches log entries.
type Source interface {
	Query(ctx context.Context, req Request) (Page, error)
}

// ProjectLister is implemented by sources that can enumerate projects.
type ProjectLister interface {
	ListProjects(ctx context.Context) ([]string, error)
}

// ErrorKind groups failures that need different advice for the user.
type ErrorKind int

const (
	KindUnknown ErrorKind = iota
	KindNoProject
	KindAuth
	KindPermission
	KindQuota
	KindInvalidFilter
	KindNotInstalled
	KindTimeout
)

// Error is a classified query failure with a short hint for the user.
type Error struct {
	Kind   ErrorKind
	Title  string
	Detail string
	Hint   string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Title
	}
	return e.Title + ": " + e.Detail
}

// AsError converts any error into an *Error, classifying it by message.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: KindTimeout, Title: "Query timed out", Detail: err.Error(),
			Hint: "Narrow the time range or add filters, then press r to retry."}
	}
	return Classify(err.Error())
}

// Classify maps gcloud / API error text to an Error.
func Classify(msg string) *Error {
	detail := strings.TrimSpace(msg)
	lower := strings.ToLower(detail)
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(lower, strings.ToLower(s)) {
				return true
			}
		}
		return false
	}
	switch {
	case has("executable file not found", "gcloud: not found", "no such file or directory: gcloud"):
		return &Error{Kind: KindNotInstalled, Title: "gcloud not found", Detail: detail,
			Hint: "Install the Google Cloud SDK and make sure gcloud is on PATH. Try --demo to explore offline."}
	case has("gcloud auth login", "reauthentication", "unauthenticated", "could not find default credentials",
		"invalid_grant", "you do not currently have an active account", "refresh token"):
		return &Error{Kind: KindAuth, Title: "Not authenticated", Detail: detail,
			Hint: "Run: gcloud auth login   then press r to retry."}
	case has("resource_exhausted", "quota exceeded", "rate limit", "429"):
		return &Error{Kind: KindQuota, Title: "Quota exceeded", Detail: detail,
			Hint: "Cloud Logging read quota hit. Wait a minute, narrow the time range, then press r."}
	case has("permission_denied", "permission denied", "does not have permission", "403"):
		return &Error{Kind: KindPermission, Title: "Permission denied", Detail: detail,
			Hint: "Your account needs roles/logging.viewer on this project. Press p to pick another project."}
	case has("invalid_argument", "invalid filter", "unparseable", "syntax error"):
		return &Error{Kind: KindInvalidFilter, Title: "Invalid filter", Detail: detail,
			Hint: "Fix the query and press Enter to run it again."}
	case has("not_found", "project not found", "unknown project"):
		return &Error{Kind: KindPermission, Title: "Project not found", Detail: detail,
			Hint: "Check the project id. Press p to pick another project."}
	}
	return &Error{Kind: KindUnknown, Title: "Query failed", Detail: detail, Hint: "Press r to retry."}
}

// NoProjectError is returned when no project is configured.
func NoProjectError() *Error {
	return &Error{Kind: KindNoProject, Title: "No project configured",
		Hint: "Run: gcloud config set project PROJECT_ID   or press p to enter a project id."}
}

// invalidFilter builds an invalid filter error.
func invalidFilter(format string, args ...any) *Error {
	return &Error{Kind: KindInvalidFilter, Title: "Invalid filter", Detail: fmt.Sprintf(format, args...),
		Hint: "Fix the query and press Enter to run it again."}
}
