# PageNest

[中文说明](README_zh-CN.md)

PageNest is a self-hosted file storage and sharing web application derived from the **Cloudreve 4.3.0** GPLv3 community edition (`IsPro=false`), combining both the Go backend and the React/Vite frontend (`assets/`) in a single repository.

## Key Extensions & Fixes

Built on top of upstream Cloudreve 4.3.0, this fork adds:

- **Custom Community Extensions (`IsPro=false`)**:
  - **Storage policy weights** (`storage_policy_weights`): weighted/eligible storage policy pool selection.
  - **Scoped local import & retained sources** (`scoped_import`, `retained_import_sources`): idempotent local file import that preserves original source files when indexes are deleted.
  - **Restricted read-only shares** (`restricted_shares`): share files and folders exclusively with designated active users.
  - **Saved share shortcuts** (`saved_share_shortcuts`): zero-entity shortcut entries for shared items without duplicating storage quota.
- **Protocol, Storage & Reliability Fixes**:
  - Atomic share download allowance accounting.
  - qBittorrent 5.1 / 5.2 Web API compatibility.
  - Navigator configuration reuse during multipart upload completion.
  - Concurrent copy stale-entity conflict handling and WebDAV read-only device property guards.
  - Browser-side confirmation recovery when OSS multipart completion responses are lost.
  - Narrow SQLite driver lifecycle fixes in `internal/sqlitecompat` (based on `modernc.org/sqlite` v1.30.0).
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
npm_package_name=cloudreve-frontend npm_package_version=4.3.0 yarn build
cd ..
zip -r - assets/build > application/statics/assets.zip
```

> Or use `.build/build-assets.sh 4.3.0`.

### 2. Build Backend Binary

```bash
CGO_ENABLED=0 go build \
  -trimpath \
  -tags=ext_upload_keep_size \
  -ldflags="-s -w -buildid= -X github.com/cloudreve/Cloudreve/v4/application/constants.BackendVersion=4.3.0 -X github.com/cloudreve/Cloudreve/v4/application/constants.LastCommit=1cdccf5" \
  -o pagenest-drive \
  .
```

### 3. Run

```bash
./pagenest-drive
```

For Docker usage, see [`Dockerfile`](Dockerfile) and [`docker-compose.yml`](docker-compose.yml).

## Tech Stack

- **Backend**: Go, Gin, Ent
- **Frontend**: React, TypeScript, Redux Toolkit, Material UI, Vite

## License & Attribution

- Derived from [Cloudreve](https://github.com/cloudreve/Cloudreve) v4.3.0, licensed under the **GNU General Public License v3.0** — see [`LICENSE`](LICENSE).
- `internal/sqlitecompat` is a narrow local fork of the `modernc.org/sqlite` v1.30.0 top-level `database/sql` driver, licensed under the **BSD 3-Clause License** — see [`internal/sqlitecompat/LICENSE`](internal/sqlitecompat/LICENSE).
