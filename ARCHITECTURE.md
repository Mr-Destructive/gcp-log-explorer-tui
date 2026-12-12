# Architecture

## Data flow

```
cmd/main ──> ui.New(Options) ──> tea.Program
                 │
                 ├── logsource.Source.Query(ctx, Request) ──> Page{Entries, NextPageToken}
                 │       Gcloud: runs `gcloud logging read FILTER --order=desc --format=json`
                 │       Demo:   generated entries, filtered with filterlang.Compile
                 │
                 └── filterlang: Lex (highlighting), Complete (editor), Vocabulary
                     (fields and values seen in results, fed back into completion)
```

The UI never builds gcloud commands itself. It turns the editor text, the
time range and the severity floor into one filter (`App.effectiveFilter`) and
asks the source for a page. Paging continues from `NextPageToken`; for gcloud
that is the timestamp of the oldest entry returned.

Errors from a source are `*logsource.Error` values with a kind (auth,
permission, quota, invalid filter, ...) and a hint. The UI shows them in place
of the results.

## UI model

`pkg/ui.App` is a single Bubble Tea model with:

- focus: results or the query editor (`editing`)
- screen: results table or entry view
- overlay: none, help, time range, custom range, severity, project

Key handling goes overlay first, then editor, then the current screen
(`keys.go`). Rendering (`view.go`) builds the screen line by line and then
draws the completion menu and any overlay on top, so every line is exactly
the terminal width.

Queries run in commands with a cancellable context. Each run increments a
request id; results for an older id are dropped, so a slow query never
overwrites a newer one.

## Files

- `app.go`: model, messages, running queries, follow mode
- `keys.go`: key handling for each state
- `view.go`: layout, header, footer hints, overlays, help
- `editor.go`: multi-line editor, history, completion menu
- `table.go`: column layout and one-line summaries
- `detail.go`: entry view and JSON highlighting
- `timerange.go`: ranges and parsing of typed times
- `clipboard.go`: clipboard tools with an OSC 52 fallback
- `share_link.go`: Cloud Console links and `--link` parsing

## Testing

`go test ./...` needs no GCP access. UI tests drive the model with key
messages against the demo source (`pkg/ui/app_test.go`). Completion and the
evaluator have table tests in `pkg/filterlang`.
