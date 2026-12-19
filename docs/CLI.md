# PageNest Drive Developer CLI (`pagenest-cli`)

`pagenest-cli` is an open-source, pure Go standard-library command-line client for PageNest Drive (`github.com/wzf2000/pagenest-drive`, licensed under GPL-3.0-only). It authenticates with **Fine-Grained Personal Access Tokens (PATs)** scoped to specific permissions and virtual directory boundaries (`path_prefix`), and exposes scriptable file management, unidirectional/continuous directory sync (`sync`, `watch`), full-text search, and share link creation.

---

## 1. Build from Source

`pagenest-cli` has zero third-party Go dependencies outside the standard library and builds directly from this repository:

```bash
go build -mod=readonly -o pagenest-cli ./cmd/pagenest-cli
./pagenest-cli version
```

Optional cross-compilation examples:

```bash
# Linux amd64 static binary
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -trimpath -ldflags="-s -w" -o pagenest-cli ./cmd/pagenest-cli

# macOS arm64 binary
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -mod=readonly -trimpath -ldflags="-s -w" -o pagenest-cli ./cmd/pagenest-cli
```

Move `pagenest-cli` into your `PATH` (for example `/usr/local/bin/pagenest-cli` or `~/.local/bin/pagenest-cli`).

---

## 2. Creating a Fine-Grained PAT (Least-Privilege Setup)

1. Sign in to PageNest in your browser.
2. Open **Settings → Access Tokens** (or press `⌘K` / `Ctrl+K` and choose **Access Tokens**).
3. Click **Create Token** and configure:
   - **Name**: e.g. `ci-docs-publisher`
   - **Directory Boundary (`path_prefix`)**: restricts this token to a single subtree (for example `/projects/docs`). Tokens scoped to `/projects/docs` can access `/projects/docs` and `/projects/docs/...`, and cannot access `/projects/doc` or paths outside the boundary.
   - **Scopes**: select only the minimum permissions needed (see table below).
   - **Expiration**: `7d`, `30d`, `90d`, `1y`, or never expires.
4. Copy the one-time plain token (`pn_pat_<8-char-prefix>_<48-char-secret>`) or click **Copy CLI login command**. Plain tokens are never stored on the server and cannot be viewed again after closing the dialog.

### Supported Scopes

| Scope | Group | Permission |
| --- | --- | --- |
| `files:read` | `files` | List directories, inspect metadata, and download files |
| `files:write` | `files` | Create directories, upload files, and overwrite existing files |
| `files:delete` | `files` | Delete files and directories |
| `shares:read` | `shares` | Read share delivery settings and analytics |
| `shares:write` | `shares` | Create and update share links |
| `spaces:read` | `spaces` | Browse shared spaces and download shared space files |
| `spaces:write` | `spaces` | Create folders, upload, rename, and delete files in shared spaces |
| `search:read` | `search` | Run full-text and metadata file search (filtered by `path_prefix`) |
| `requests:write` | `requests` | Create and manage file collection requests |

### Security & Isolation Guarantees

- **Hashed at rest**: only the display prefix (`pn_pat_xxxxxxxx`) and SHA-256 hex digest are stored in the database.
- **No self-escalation**: PATs are explicitly blocked from `/api/v4/admin/*`, `/api/ext/v1/admin/*`, and `/api/ext/v1/tokens*` (tokens cannot create, list, or revoke PATs or invoke admin endpoints).
- **Strict segment boundary**: path normalization removes `..`, backslashes, and duplicate slashes before checking `path == prefix || strings.HasPrefix(path, prefix + "/")`.

---

## 3. Authentication & Configuration Precedence

`pagenest-cli` resolves credentials in the following precedence order (highest to lowest):

1. **Command-line flags**: `--url <url>` and `--token <token>`
2. **Environment variables**: `PAGENEST_URL` and `PAGENEST_TOKEN`
3. **Config file**: `~/.config/pagenest/config.json` (or `--config <path>` / `PAGENEST_CONFIG`), saved with `0600` file permissions

Log in once and verify identity:

```bash
pagenest-cli login --url https://pan.example.com --token pn_pat_xxxxxxxx_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
pagenest-cli whoami
```

Override per command in CI/CD without writing a config file:

```bash
export PAGENEST_URL="https://pan.example.com"
export PAGENEST_TOKEN="pn_pat_xxxxxxxx_..."
pagenest-cli whoami --json
```

---

## 4. Command Reference

Global flags work anywhere on the command line:

- `--url <url>` — Server base URL
- `--token <token>` — Fine-grained PAT (`pn_pat_...`)
- `--config <path>` — Alternate config file path
- `--json` — Emit structured JSON output for scripting

### `whoami`

Display authenticated user, auth mode, active token scopes, `path_prefix` boundary, and storage quota:

```bash
pagenest-cli whoami
pagenest-cli whoami --json
```

### `ls`

List entries in a directory (defaults to `/` or your token's root) or inspect a file's metadata and SHA-256 hash:

```bash
pagenest-cli ls /projects/docs
pagenest-cli ls /projects/docs/guide.md --json
```

### `mkdir`

Create a directory (`--parents=true` by default to create intermediate folders):

```bash
pagenest-cli mkdir /projects/docs/releases/v1.0
pagenest-cli mkdir --parents=false /projects/docs/notes
```

### `upload`

Upload a single file or recursively upload a local directory to `<remote-dir>`. Computes SHA-256 locally and reuses deduplicated server content when eligible; pass `--overwrite` to replace existing remote files:

```bash
# Single file
pagenest-cli upload ./dist/report.pdf /projects/docs

# Recursive directory upload with overwrite
pagenest-cli upload ./site-build /projects/docs/site --overwrite --json
```

### `download`

Download a remote file to a local path, directory, current working directory basename, or stdout (`-`):

```bash
pagenest-cli download /projects/docs/report.pdf ./report.pdf
pagenest-cli download /projects/docs/config.json - > config.json
```

### `sync`

Unidirectional incremental sync from `<local-dir>` to `<remote-dir>` comparing relative paths, byte sizes, and SHA-256 digests:

```bash
# Preview sync plan without making remote changes
pagenest-cli sync ./docs /projects/docs --dry-run

# Sync and remove remote files that no longer exist locally
pagenest-cli sync ./docs /projects/docs --delete --json
```

Sync flags:
- `--dry-run` — Preview planned `mkdir`, `upload`, `skip`, and `delete` operations without modifying remote state
- `--delete` — Remove remote files under `<remote-dir>` that are absent locally (requires `files:delete` scope)

### `diff`

Recursively compare `<local-dir>` and `<remote-path>` using relative paths, byte sizes, and SHA-256 digests (falling back to size + mtime with a 2-second tolerance when no remote checksum is available), classifying every entry into `only_local`, `only_remote`, `modified`, or `unchanged`:

```bash
pagenest-cli diff ./docs /projects/docs
pagenest-cli diff ./docs /projects/docs --ignore "*.log" --json
```

### `pull`

Incremental remote-to-local download from `<remote-path>` into `<local-dir>` with strict local path containment and symlink traversal protection:

```bash
# Preview remote-to-local updates without touching local files
pagenest-cli pull /projects/docs ./docs --dry-run

# Pull updates, skip unchanged files, and delete local extras
pagenest-cli pull /projects/docs ./docs --delete --ignore "*.tmp" --json
```

Pull flags:
- `--dry-run` — Preview planned `mkdir`, `download`, `skip`, and `delete` operations without writing or deleting local files
- `--delete` — Remove local files absent remotely (and empty extra directories), strictly constrained inside `<local-dir>`
- `--ignore <pattern>` — Ignore filename/path globs or directories (repeatable or comma-separated; defaults include `.git`, `.DS_Store`, `*.tmp`)
- `--no-default-ignore` — Disable default ignore rules (`.git`, `.DS_Store`, `*.tmp`)

### `watch`

Continuously watch `<local-dir>` using cross-platform stdlib polling + change debouncing and automatically upload new or modified files to `<remote-dir>` (requires `files:read` and `files:write` scopes):

```bash
# Watch local notes folder and sync changes every 2s
pagenest-cli watch ./notes /projects/notes

# Custom interval/debounce, extra ignore patterns, dry-run preview, and NDJSON event stream
pagenest-cli watch ./notes /projects/notes --interval 500ms --debounce 400ms --ignore "*.log" --dry-run --json
```

Supported flags:
- `--interval <duration>` — Polling interval (default `2s`, e.g. `500ms`, `5s`)
- `--debounce <duration>` — Debounce window before uploading changed files (default `400ms`)
- `--ignore <pattern>` — Ignore filename/path globs or directories (repeatable or comma-separated; defaults include `.git`, `.DS_Store`, `*.tmp`)
- `--no-default-ignore` — Disable default ignore rules (`.git`, `.DS_Store`, `*.tmp`)
- `--dry-run` — Preview upload actions without modifying remote files

### `share`

Create a share link directly from the CLI (requires `shares:write` scope):

```bash
# Create a 7-day reading-mode share link
pagenest-cli share /projects/docs/release-notes.md --expires 7d --mode reading

# Password-protected burn-after-reading share link
pagenest-cli share /projects/docs/secret.txt --password secret123 --burn --expires 24h --json
```

Supported flags:
- `--password <str>` — Optional alphanumeric share password
- `--expires <duration>` — Duration such as `30m`, `24h`, `7d`, `1d12h`, or integer seconds (`0`/`never` for no expiry)
- `--mode <mode>` — Delivery presentation mode: `default`, `gallery`, or `reading`
- `--burn` — Burn-after-reading (auto-expires after first consumption)
- `--downloads <n>` — Optional maximum download allowance

### `search`

Run full-text and metadata search (requires `search:read` scope; PAT results are automatically filtered by `path_prefix`):

```bash
pagenest-cli search "deployment checklist" --ext md,pdf --days 30
pagenest-cli search architecture --min-size 1024 --json
```

Supported flags:
- `--ext <list>` — Comma-separated extensions (e.g. `md,pdf`)
- `--min-size <bytes>` / `--max-size <bytes>` — Byte size range
- `--days <n>` — Modified within the last `N` days
- `--page <n>` / `--page-size <n>` — Pagination controls

### `rm`

Remove a remote file or folder (requires `files:delete` scope):

```bash
pagenest-cli rm /projects/docs/obsolete.md
pagenest-cli rm /projects/docs/tmp-build --permanent --json
```

---

## 5. CI/CD Example

Create a token scoped to `files:write,files:delete` (omit `files:delete` if `--delete` is unused) with `path_prefix` set to `/releases/docs`, store `PAGENEST_URL` and `PAGENEST_TOKEN` in your CI secret store, and run:

```bash
pagenest-cli --url https://pan.example.com sync ./public /releases/docs --dry-run
pagenest-cli --url https://pan.example.com sync ./public /releases/docs --delete --json
```
