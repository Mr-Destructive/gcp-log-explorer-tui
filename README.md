# GCP Log Explorer TUI

A terminal UI for reading Google Cloud Logging entries. Write a filter with
completion, scroll through the results, open an entry to see its full payload.
It uses your existing `gcloud` login.

## Installation

### Prerequisites
- Go 1.24+ (to build from source; see `go.mod`)
- `gcloud` CLI configured with valid credentials
- GCP project with Cloud Logging enabled

### Quick Install (Prebuilt Binary)

Download the latest release for your platform:

```bash
# macOS (Intel)
curl -L https://github.com/Mr-Destructive/gcp-log-explorer-tui/releases/latest/download/log-explorer-darwin-amd64 -o log-explorer
chmod +x log-explorer
./log-explorer

# macOS (Apple Silicon)
curl -L https://github.com/Mr-Destructive/gcp-log-explorer-tui/releases/latest/download/log-explorer-darwin-arm64 -o log-explorer
chmod +x log-explorer
./log-explorer

# Linux (x86_64)
curl -L https://github.com/Mr-Destructive/gcp-log-explorer-tui/releases/latest/download/log-explorer-linux-amd64 -o log-explorer
chmod +x log-explorer
./log-explorer

# Linux (ARM64)
curl -L https://github.com/Mr-Destructive/gcp-log-explorer-tui/releases/latest/download/log-explorer-linux-arm64 -o log-explorer
chmod +x log-explorer
./log-explorer
```

### Install to PATH

```bash
# Download to /usr/local/bin
curl -L https://github.com/Mr-Destructive/gcp-log-explorer-tui/releases/latest/download/log-explorer-linux-amd64 -o /usr/local/bin/log-explorer
chmod +x /usr/local/bin/log-explorer

# Now run from anywhere
log-explorer
```

### Build from Source

```bash
git clone https://github.com/Mr-Destructive/gcp-log-explorer-tui.git
cd gcp-log-explorer-tui
go build -o log-explorer ./cmd/main
./log-explorer
```

## Usage

```bash
log-explorer                       # last hour of logs from your default project
log-explorer --project my-proj --range 24h --query 'severity>=ERROR'
log-explorer --link 'https://console.cloud.google.com/logs/query?project=p&query=...'
log-explorer --demo                # generated logs, no GCP access needed
```

Flags:

| Flag | Meaning |
|------|---------|
| `--project` | Project id. Default: the last one used, then `$GOOGLE_CLOUD_PROJECT`, then the active gcloud config. |
| `--range` | Time range ending now, e.g. `15m`, `6h`, `7d`. Default `1h`. |
| `--query` | Initial filter in the Logging query language. |
| `--link` | Load a Cloud Console link or a `project:filter` string. |
| `--demo` | Use generated demo logs. Projects `demo-no-access` and `demo-over-quota` show the error screens. |

### Screen

```
 GCP Logs   p my-project   t Last 1 hour   s all levels   z UTC        ? help
╭─ Query ────────────────────────────────────────────────────── / to edit ╮
│ severity>=WARNING resource.type="k8s_container"                         │
╰─────────────────────────────────────────────────────────────────────────╯
  TIME          SEV    RESOURCE        SUMMARY
> 12:30:13.130  WARN   k8s/payments    stripe webhook signature mismatch
  12:26:16.326  CRIT   k8s/payments    panic: runtime error: inval… (+10 lines)
  12:25:34.139  ERROR  k8s/api-gateway POST /api/v1/cart 502
 33 entries · 300ms                                                   1/33
 / query   ↑↓ move   Enter open   t time   s severity   ? help   q quit
```

The top line shows the project, time range, severity floor and time zone, each
with the key that changes it. The bottom line always lists the keys that work
right now. Press `?` for all keys.

### Keys

Results:

| Key | Action |
|-----|--------|
| `/` or `Tab` | Edit the query |
| `↑` `↓` / `j` `k` | Move. `PgUp` `PgDn`, `g` `G` for page and first/last. Older entries load as you scroll. |
| `Enter` | Open the entry |
| `r` | Run the query again |
| `t` | Time range: presets or a custom from/to |
| `s` | Minimum severity |
| `p` | Project (type to filter, or type a new id) |
| `f` | Follow: check for new entries every 5 seconds |
| `z` | Switch between UTC and local time |
| `y` / `Y` | Copy the payload / the whole entry as JSON |
| `L` | Copy a Cloud Console link for the query |
| `Esc` | Cancel a running query |
| `q` | Quit (`Ctrl+C` works everywhere) |

Query editor:

| Key | Action |
|-----|--------|
| `Enter` | Run the query and move to the results |
| `Alt+Enter` or `Ctrl+J` | New line |
| `Tab` | Complete fields, operators and values. Values include severities, resource types, recent timestamps, and labels and log names seen in the results. |
| `↑` `↓` | Previous / next query from history (`Ctrl+P` / `Ctrl+N`) |
| `Ctrl+W` `Ctrl+U` `Ctrl+K` | Delete word / to line start / to line end |
| `Esc` | Close the completion list, or go back to the results |

Pasting a Cloud Console link into the editor and pressing `Enter` loads its
project and query.

Entry view:

| Key | Action |
|-----|--------|
| `↑` `↓` `PgUp` `PgDn` | Scroll |
| `←` `→` | Previous / next entry |
| `J` | Show the whole entry as JSON |
| `y` `Y` `L` | Copy payload, JSON, or a Console link to this entry |
| `Esc` | Back to the results |

Copying uses `pbcopy`, `wl-copy`, `xclip` or `xsel` when available, and
otherwise the terminal's OSC 52 escape (works over SSH in most terminals; in
tmux set `set-clipboard on`).

### Example session

1. `log-explorer`. The last hour of logs appears, newest first.
2. Press `s`, pick `ERROR`. Only errors are shown.
3. Press `/`, type `res`, press `Tab` to complete `resource.type`, pick `=`,
   then pick `k8s_container`. Type `timeout` and press `Enter`.
4. Press `Enter` on a row to read the full entry, `y` to copy its payload.
5. Press `Esc`, then `t` and `5` to widen the range to 24 hours.
6. Press `q` to quit. Next time, `↑` in the editor brings the query back.

### Filter syntax

The query is sent to Cloud Logging as is, combined with the time range and
severity floor. If your query has its own `timestamp` condition, the time
range picker is ignored.

```
severity>=ERROR
resource.type="cloud_run_revision" resource.labels.service_name="frontend"
jsonPayload.message:"timeout"
"connection refused"
labels."k8s-pod/app"=checkout OR -httpRequest.status<500
```

`:` means "contains", a quoted string on its own searches every field, and
terms next to each other are joined with `AND`.

### Authentication and errors

The tool runs `gcloud logging read`, so it uses whatever account `gcloud` is
logged in with:

```bash
gcloud auth login
gcloud config set project YOUR_PROJECT_ID
```

Missing project, login, permission and quota problems are shown inside the UI
with the command or key that fixes them.

### Files

Stored in `~/.config/log-explorer-tui/` (or `$XDG_CONFIG_HOME/log-explorer-tui/`):

- `history.json`: queries you ran, used by `↑` in the editor
- `state.json`: the last project used

Set `NO_COLOR=1` to turn colours off.

## Development

### Building

```bash
go build -o log-explorer ./cmd/main
```

### Running tests

```bash
go test ./...
```

### Building releases

```bash
# macOS
GOOS=darwin GOARCH=amd64 go build -o log-explorer-darwin-amd64 ./cmd/main
GOOS=darwin GOARCH=arm64 go build -o log-explorer-darwin-arm64 ./cmd/main

# Linux
GOOS=linux GOARCH=amd64 go build -o log-explorer-linux-amd64 ./cmd/main
GOOS=linux GOARCH=arm64 go build -o log-explorer-linux-arm64 ./cmd/main

# Windows
GOOS=windows GOARCH=amd64 go build -o log-explorer-windows-amd64.exe ./cmd/main
```

## Project structure

```
cmd/main/        flags, project discovery, wiring
pkg/ui/          the Bubble Tea app: editor, table, entry view, pickers
pkg/filterlang/  lexer, completion and a small evaluator for the filter language
pkg/logsource/   Source interface, gcloud source, demo source, error classification
pkg/config/      config, state and history files
pkg/models/      shared data types
pkg/auth, pkg/gcp, pkg/query   client library code, not used by the UI
```

See [ARCHITECTURE.md](ARCHITECTURE.md) for how the pieces fit.

## Troubleshooting

- "gcloud not found": install the Google Cloud SDK and make sure `gcloud` is on `PATH`.
- "Not authenticated": run `gcloud auth login`, then press `r`.
- Queries are slow: narrow the time range with `t` or add filters. Cloud Logging scans the whole range.

## License

MIT
