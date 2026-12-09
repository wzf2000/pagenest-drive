# PageNest Drive

[中文说明](README_zh-CN.md)

PageNest Drive is a self-hosted modern file and knowledge workbench derived from the **Cloudreve 4.3.0** GPLv3 community edition (`IsPro=false`), combining both the Go backend and the React/Vite frontend (`assets/`) in a single repository (`github.com/wzf2000/pagenest-drive`).

## Key Extensions & Features

Built on top of upstream Cloudreve 4.3.0, PageNest adds the following Wave 1 capabilities and community extensions (`IsPro=false`):

- **Editorial UI & Workspace**:
  - Editorial minimalist visual system (`#F7F6F2` warm paper, `#355848` forest green, `#EAF0EC` sage hover, `1px` hairlines, `tabular-nums`, and dark slate-pine theme).
  - Global **`⌘K` Command Palette** (`Cmd+K` / `Ctrl+K`) for rapid navigation, file search, Smart Views, shared spaces, and token management.
  - **Split Inspector** drawer/side-by-side detail panel for file metadata, SHA-256 digests, versions, and share delivery controls.
- **Collaboration, Delivery & Collection**:
  - **File Requests (Dropboxes)**: invite external contributors to upload directly into scoped target folders with size/type limits and expiry.
  - **Shared Spaces & Share Delivery v2**: multi-member collaborative spaces plus customizable share delivery templates (`default`, `gallery`, `reading`) and burn-after-reading links.
  - **Event Webhooks**: signed outbound HTTP webhook deliveries with test trigger, delivery history, and retry diagnostics.
  - **Restricted Read-Only Shares & Saved Share Shortcuts** (`restricted_shares`, `saved_share_shortcuts`): share exclusively with designated active users or save zero-entity share shortcuts.
- **Search, Deduplication & Storage Hygiene**:
  - **Full-Text Search & Smart Views**: unified search across file names and indexed document content with extension, size, time filters, and saved Smart Views.
  - **Duplicate Cleaner**: SHA-256 duplicate group detection and safe cleanup workflows.
  - **Storage Scrub**: scheduled or on-demand consistency checks between database records and backing storage entities.
- **Identity, Security & Operations**:
  - **Native OIDC SSO**: generic OpenID Connect discovery, PKCE sign-in, and claim/group mapping.
  - **Audit Logs**: structured security and file lifecycle audit trail with filtering and export.
  - **Prometheus Observability**: `/metrics` telemetry endpoint covering storage, search, uploads, and service health.
  - **Fine-Grained PATs & Developer CLI (`pagenest-cli`)**: SHA-256 hashed `pn_pat_...` tokens with explicit permission scopes, strict `path_prefix` directory isolation, anti-escalation controls, and a pure-stdlib CLI (`login`, `whoami`, `ls`, `mkdir`, `upload`, `download`, `sync`, `share`, `search`, `rm`). See [`docs/CLI.md`](docs/CLI.md).
- **Custom Community Extensions (`IsPro=false`)**:
  - **Storage policy weights** (`storage_policy_weights`): weighted/eligible storage policy pool selection.
  - **Scoped local import & retained sources** (`scoped_import`, `retained_import_sources`): idempotent local file import that preserves original source files when indexes are deleted.
- **Protocol, Storage & Reliability Fixes**:
  - Atomic share download allowance accounting.
  - qBittorrent 5.1 / 5.2 Web API compatibility.
  - Navigator configuration reuse during multipart upload completion.
  - Concurrent copy stale-entity conflict handling and WebDAV read-only device property guards.
  - Browser-side confirmation recovery when OSS multipart completion responses are lost.
  - Narrow SQLite driver lifecycle fixes in `internal/sqlitecompat` (based on `modernc.org/sqlite` v1.30.0) plus idempotent additive schema migrations for SQLite and MariaDB 11.4+.
- **PageNest Branding**:
  - Default display name, light/dark wordmarks, favicons, PWA manifest icons, and Service Worker tab-refresh updates (while preserving user-customized site settings).

## Build from Source

### Prerequisites

- **Go** `1.23+`
- **Node.js** & **Yarn** (classic `yarn.lock`)
- `zip`

### 1. Build and Package Frontend Assets

```bash
cd assets
yarn install --frozen-lockfile
npm_package_name=pagenest-drive-frontend npm_package_version=4.3.0 yarn build
cd ..
zip -r - assets/build > application/statics/assets.zip
```

> Or use `.build/build-assets.sh 4.3.0`.

### 2. Build Backend Binary

```bash
CGO_ENABLED=0 go build \
  -trimpath \
  -tags=ext_upload_keep_size \
  -ldflags="-s -w -buildid= -X github.com/wzf2000/pagenest-drive/application/constants.BackendVersion=4.3.0 -X github.com/wzf2000/pagenest-drive/application/constants.LastCommit=1cdccf5" \
  -o pagenest-drive \
  .
```

### 3. Run

```bash
./pagenest-drive
```

For Docker usage, see [`Dockerfile`](Dockerfile) and [`docker-compose.yml`](docker-compose.yml).

### 4. Build Developer CLI (`pagenest-cli`, Optional)

```bash
go build -mod=readonly -o pagenest-cli ./cmd/pagenest-cli
```

See [`docs/CLI.md`](docs/CLI.md) for PAT creation, scoped permissions, directory sync, and scripting examples.

## Tech Stack

- **Backend**: Go, Gin, Ent
- **Frontend**: React, TypeScript, Redux Toolkit, Material UI, Vite

## License & Attribution

- Derived from [Cloudreve](https://github.com/cloudreve/Cloudreve) v4.3.0, licensed under the **GNU General Public License v3.0** — see [`LICENSE`](LICENSE) and [`NOTICE`](NOTICE).
- `internal/sqlitecompat` is a narrow local fork of the `modernc.org/sqlite` v1.30.0 top-level `database/sql` driver, licensed under the **BSD 3-Clause License** — see [`internal/sqlitecompat/LICENSE`](internal/sqlitecompat/LICENSE).
- Provided **AS IS** without warranty of any kind. See [`NOTICE`](NOTICE) for third-party license details and trademark notices.
