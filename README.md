<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/public/static/img/pagenest-drive/v2/wordmark-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="assets/public/static/img/pagenest-drive/v2/wordmark.png" />
  <img alt="PageNest Drive" src="assets/public/static/img/pagenest-drive/v2/wordmark.png" width="320" />
</picture>

### Self-Hosted Modern File & Knowledge Workbench

A lightweight, single-binary self-hosted cloud drive and reading workspace built with **Go** and **React** — crafted with editorial typography, keyboard-first ergonomics, zero commercial paywall stubs, and production-grade ops tooling.

[![CI](https://github.com/wzf2000/pagenest-drive/actions/workflows/ci.yml/badge.svg)](https://github.com/wzf2000/pagenest-drive/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/wzf2000/pagenest-drive?color=355848)](https://github.com/wzf2000/pagenest-drive/releases)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-355848.svg)](LICENSE)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23+-00ADD8?logo=go&logoColor=white)](go.mod)
[![Docker GHCR](https://img.shields.io/badge/Docker-GHCR-2496ED?logo=docker&logoColor=white)](https://github.com/wzf2000/pagenest-drive/pkgs/container/pagenest-drive)

**English** · [简体中文](README_zh-CN.md) · [Feature Guide](docs/GUIDE.md) · [Developer CLI](docs/CLI.md) · [Roadmap](docs/ROADMAP.md) · [Changelog](CHANGELOG.md)

</div>

---

## Why PageNest Drive?

Derived from **Cloudreve 4.3.0** (GPLv3 community edition, strictly `IsPro=false`), **PageNest Drive** rethinks the self-hosted cloud drive from a cluttered file list into a calm, fast **file & knowledge workbench**:

- **Zero Paywall Stubs**: Every commercial upsell dialog and disabled Pro toggle is gone; every shipped feature is 100% open source under GPLv3.
- **Single Go Binary + Embedded SPA**: Zero external search daemons, zero CGO required — SQLite FTS5 / MariaDB InnoDB `FULLTEXT`, streaming ZIP, OIDC SSO, and Prometheus `/metrics` all live inside one binary.
- **Editorial Craft & Keyboard Speed**: Warm paper surfaces (`#F7F6F2`), forest green accent (`#355848`), `1px` hairlines, `tabular-nums` alignment, `⌘K` Command Palette, `Space` Quick Look, and Split Inspector.

<p align="center">
  <img src="docs/screenshots/01-workspace-inspector.png" alt="PageNest Drive Editorial Workspace & Split Inspector" width="100%" />
</p>

| Global `⌘K` Full-Text Search | Slate-Pine Dark Mode |
| :---: | :---: |
| <img src="docs/screenshots/02-command-palette.png" alt="Command Palette Full-Text Search" width="100%" /> | <img src="docs/screenshots/07-dark-theme-workspace.png" alt="Slate-Pine Dark Mode Workspace" width="100%" /> |

<p align="center">
  <img src="docs/screenshots/11-folder-presets-highlights.png" alt="PageNest Drive Folder Presets, Editorial Banner & Structured Metadata Inspector" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/12-offline-shortcuts-snapshot.png" alt="PageNest Drive Offline Reading Pack, Custom Shortcuts & Admin Config Snapshot" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/13-split-reader-histogram.png" alt="PageNest Drive Side-by-Side Split Reader, EXIF RGB Histogram & Advanced Search Syntax" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/14-v3-knowledge-export.png" alt="PageNest Drive v3.0.0 Portable Knowledge Vault Export & Pinned Quick Access" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/15-storage-insights-qr.png" alt="PageNest Drive v3.1.0 Storage Insights, Browser Batch Image Optimizer & QR Share Cards" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/08-knowledge-hub-graph.png" alt="PageNest Drive Knowledge Hub & Bi-Directional Link Graph" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/10-audio-player-lifecycle.png" alt="PageNest Drive Persistent Audio Player & Lifecycle Governance" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/09-share-review-comments.png" alt="PageNest Drive Share Delivery Review & Client Picks Mode" width="100%" />
</p>

---

## Feature Highlights

### 1. Editorial Workspace & Reading Experience
| Capability | Description |
| :--- | :--- |
| **Editorial Design System** | Warm paper light mode (`#F7F6F2` / `#355848` / `#EAF0EC`) & low-fatigue slate-pine dark mode (`#141816`), crisp `1px` hairlines, and `tabular-nums` metadata alignment. |
| **Global `⌘K` Command Palette** | Press `Cmd+K` / `Ctrl+K` (or `/`) anywhere to jump directories, run full-text searches with structured filter chips (`ext:`, `in:`, `starred:`, `size:`, `after:`, `before:`), open Smart Views/Shared Spaces, or trigger quick actions. |
| **Split Inspector, EXIF Histogram & `Space` Quick Look** | Resizable right-hand inspector showing preview, structured EXIF + pure-Canvas 256-bin RGB/luminance histogram, SHA-256, active shares, and versions — paired with Lightbox `I` toggle, auto-hidden Gallery EXIF filters, and `Space` Quick Look. |
| **Floating Action Dock & File Clipboard** | Stable top bar with a clean bottom selection dock + `⌘C`/`⌘X`/`⌘V` cross-directory File Clipboard (`FileClipboardPill`) prioritizing real external file/image paste-upload automatically. |
| **Miller Columns View** | Progressive multi-column directory explorer (`Layouts.columns`) with `1px` dividers, per-column quick filter, 4-way keyboard navigation (`↑/↓/←/→` & `j/k/h/l`), Split Inspector sync, cross-column drag-and-drop, and mobile breadcrumb degradation. |
| **Bookshelf, Split Reader & Markdown Workbench** | Reading-focused layout with outline extraction, reading progress sync, **desktop side-by-side Split Reader** (PDF + editable Markdown notes, `30%–70%` draggable divider), **PDF/MD inline four-color highlighter** & `.notes.md` export, pasted image auto-archiving, `[[wikilink]]` & backlinks, and visual version Diff. |
| **Folder Presets & Metadata Templates** | Zero-schema per-folder default view/sort presets with optional Morandi editorial top banners (reverting cleanly to global defaults on leave), paired with **Books / Papers / Projects / Photos** `ext:meta:*` inspector forms linked to Smart Views. |
| **Knowledge Hub (`/knowledge`) & Starred Files** | Zero-schema-change hub combining cross-device resume cards, starred favorites (`S` shortcut + badges across 4 explorer views), a Readwise-style highlights/notes stream with YAML Markdown export/save, and a pure-Canvas `[[wikilink]]` link graph. |
| **Batch Rename & Folder Auto-Filing** | Built-in batch rename dialog (regex, date `{YYYY}/{MM}/{DD}`, `{n}/{001}` counters, conflict detection) and opt-in folder auto-filing rules (`{ext}` / `{YYYY}/{MM}`) triggered on upload completion. |

### 2. Collaboration, Collection & Share Delivery
| Capability | Description |
| :--- | :--- |
| **File Requests (Dropboxes)** | Share write-only `/collect/:token` upload links with expiry, password protection, extension/size/count limits, submitter notes, and automatic subfolder routing. |
| **Shared Spaces** | Multi-member project spaces with `viewer`, `editor`, and `manager` roles, strict subtree boundary isolation, in-space file management, and a filterable **Activity Timeline** drawer (`space_activities`). |
| **File Discussions** | Split Inspector threaded comments (`file_comments`) with unresolved filter, resolve/reopen, optional image coordinates, and clickable video timestamp (`@ mm:ss`) playback seek — strictly excluding `/vault`. |
| **Share Delivery v2 & Review Mode** | Choose **Default**, **Gallery**, or **Reading** delivery modes with tiled SVG **dynamic watermarks**, **burn-after-reading**, **access analytics**, and opt-in (default-off) **review comments** (`share.commented` webhook) + **client picks** with TXT/CSV export. |
| **Restricted Shares & Shortcuts** | Restrict read-only shares to designated active users (`restricted_shares`) or save zero-quota share shortcuts (`saved_share_shortcuts`). |
| **Event Webhooks** | HMAC-SHA256 signed outbound webhooks with SSRF protection, test triggers, automatic retries, and a delivery diagnostics console. |

### 3. Full-Text Search, Deduplication & Performance
| Capability | Description |
| :--- | :--- |
| **Zero-Dependency Full-Text Search** | Built-in `SearchProvider` powered by **SQLite FTS5** and **MariaDB/MySQL InnoDB `FULLTEXT`** (with seamless CJK/substring fallback) plus pure-Go Markdown, code/text, and PDF text-layer extractors. |
| **Smart Views** | Save dynamic filter views (keywords, full-text mode, extensions, size bounds, modified window, tags/metadata) and pin them directly to your sidebar. |
| **SHA-256 Dedup & Duplicate Cleaner** | Same-policy instant deduplication via `entities.content_sha256` + dedicated `/duplicates` cleanup UI with keep-newest / keep-oldest smart selection. |
| **High-Throughput Core** | Additive composite DB indexes, SQLite WAL split read/write pools, on-the-fly streaming ZIP archive downloads, L1 LRU + L2 Redis Pub/Sub cache, and priority job queue lanes. |

### 4. Identity, Operations & Developer Automation
| Capability | Description |
| :--- | :--- |
| **Native OIDC / OAuth2 SSO** | Built-in GitHub, Authentik, Authelia, Keycloak, and generic OIDC discovery with PKCE, state/nonce protection, auto-provisioning, and claim-to-group mapping. |
| **Structured Audit Logs & Security Governance** | Searchable security and lifecycle audit trail with CSV/JSON export, live **Active Sessions & Instant Revocation** (`/settings` + `/admin/security`), and opt-in **Anti-Hotlink & Bulk Download Anomaly Control** (`security.download_anomaly` webhook + Dry-Run Rule Tester). |
| **Storage Consistency Scrub** | Dry-Run & Safe Repair scanner detecting missing physical files, unreferenced storage orphans, and reference-count drift across local storage policies. |
| **Observability & Dead-Letter Console** | Authenticated Prometheus `/metrics` endpoint (Admin session or rotatable Bearer token) + live L1 cache/queue metrics and failed task retry console. |
| **Fine-Grained PATs & `pagenest-cli`** | SHA-256 hashed `pn_pat_...` tokens with granular scopes, strict `path_prefix` directory jails, anti-escalation guards, and a pure-stdlib CLI (`login`, `ls`, `upload`, `download`, `sync`, `watch`, `share`, `search`, `rm`). |
| **Zero-Knowledge Privacy Vault** | Browser-side WebCrypto `AES-256-GCM` encrypted `/vault` workspace (encrypted filenames & chunked `PNV1` blobs, 600k-iteration `PBKDF2-SHA256`, downloadable 256-bit Recovery Key, memory-only keys with auto-lock, and strict zero-leakage isolation from search/thumbnails/shares/PAT/AI). |
| **Built-in Interactive Guide & Tour** | First-run 4-step welcome tour + searchable `/guide` Feature Playbook with keyboard cheat sheet, copyable templates, and direct in-app jump buttons. |

---

## Feature Showcase & Practical Recipes

> Full step-by-step tutorials and security architecture diagrams live in **[`docs/GUIDE.md`](docs/GUIDE.md)** (and interactively inside the app at **`/guide`**).

<details open>
<summary><b>1. Reading Notes Export &amp; Markdown Wikilinks</b> — turn PDFs &amp; notes into a connected knowledge base</summary>

<p align="center">
  <img src="docs/screenshots/03-markdown-reader-notes.png" alt="Editorial Markdown Reader & Synced Annotations Drawer" width="100%" />
</p>

```markdown
# Highlight passages in any PDF / EPUB / Markdown reader -> Export .notes.md:
---
title: "Distributed Systems — Reading Notes"
source_file: "Distributed Systems.pdf"
reading_progress: 75%
tags: [reading-notes, pagenest-drive]
---

## 1. [HIGHLIGHT] Page 7 · Consensus
> Safety holds even under asynchronous network partitions.

# Connect notes in Markdown (clicks resolve & open directly; Backlinks appear in Inspector):
Related design: [[Storage Architecture]] · [Checklist](./deploy-checklist.md#verification)
```
</details>

<details>
<summary><b>2. Batch Rename &amp; Folder Auto-Filing Rules</b> — keep incoming uploads clean automatically</summary>

```text
# Multi-select -> Floating Action Dock -> Batch Rename:
{YYYY}-{MM}-{DD}_report_{001}    ->  2026-12-10_report_001.pdf
Find: \s+ (Regex) -> Replace: -  ->  Q4 Report.docx => Q4-Report.docx

# Folder menu -> Auto-Filing Rules (opt-in per folder, zero overhead when unused):
*.pdf              ->  Papers/{YYYY}/{MM}
*.png,*.jpg,*.webp ->  Images/{YYYY}/{ext}
```
</details>

<details>
<summary><b>3. Zero-Knowledge Privacy Vault (<code>/vault</code>)</b> — true browser-side AES-256-GCM isolation</summary>

<p align="center">
  <img src="docs/screenshots/05-vault-zero-knowledge.png" alt="Zero-Knowledge Privacy Vault Setup & Security Architecture" width="100%" />
</p>

- **Client-side only**: Filenames and `1 MiB`-chunked `PNV1` file bytes are encrypted via WebCrypto `AES-256-GCM` before upload; master key stays in memory only with idle auto-lock.
- **Recovery Key**: Downloadable one-time 256-bit Recovery Key allows passphrase reset without re-encrypting files.
- **Zero-leakage**: Permanently excluded from full-text search, thumbnails/EXIF, public shares, WebDAV, AI/OCR, and PATs.
</details>

<details>
<summary><b>4. File Requests (<code>/file-requests</code>) &amp; Built-in Interactive Guide (<code>/guide</code>)</b></summary>

| Write-Only File Requests | Built-in Interactive Feature Guide (`/guide`) |
| :---: | :---: |
| <img src="docs/screenshots/04-file-requests.png" alt="File Requests Dropbox Console" width="100%" /> | <img src="docs/screenshots/06-feature-guide.png" alt="Built-in Interactive Feature Guide" width="100%" /> |
</details>

<details>
<summary><b>5. Developer CLI Continuous Sync (<code>pagenest-cli watch</code>)</b> — pure Go stdlib</summary>

```bash
pagenest-cli login --url https://pan.example.com --token pn_pat_xxxxxxxx_...
pagenest-cli watch ./notes /docs/notes --interval 2s --ignore ".git,.DS_Store,*.tmp"
```
</details>

---

## Architecture at a Glance

```mermaid
flowchart LR
    Browser["Web SPA (React + Vite + MUI)"] --> Server["PageNest Drive (Single Go Binary)"]
    CLI["pagenest-cli (PAT Auth)"] --> Server
    OIDC["OIDC / OAuth2 IdP"] -.-> Server
    Server --> DB[("SQLite WAL / MariaDB / PostgreSQL")]
    Server --> Cache[("L1 LRU + Redis Pub/Sub")]
    Server --> Storage[("Local / S3 / OSS / COS / OBS / OneDrive / WebDAV")]
    Server --> Hooks["Signed Webhooks & Prometheus /metrics"]
```

---

## Quick Start

### Option 1: Docker Compose (Recommended)

```bash
curl -O https://raw.githubusercontent.com/wzf2000/pagenest-drive/main/docker-compose.yml
# Edit passwords in docker-compose.yml before deploying publicly
docker compose up -d
```

Open `http://localhost:5212` in your browser. Multi-arch images (`linux/amd64`, `linux/arm64`) are published on [GitHub Container Registry](https://github.com/wzf2000/pagenest-drive/pkgs/container/pagenest-drive).

### Option 2: Prebuilt Single Binary

Download the archive for your OS/architecture from [GitHub Releases](https://github.com/wzf2000/pagenest-drive/releases), extract it, and run:

```bash
tar -xzf pagenest-drive_v2.1.0_linux_amd64.tar.gz
./pagenest-drive
```

> By default, PageNest Drive initializes a zero-config SQLite database (with WAL split pools & FTS5 full-text search) and listens on `:5212`.

### Option 3: Developer CLI (`pagenest-cli`)

Create a scoped token under **Settings → Access Tokens**, then authenticate:

```bash
pagenest-cli login --url https://pan.example.com --token pn_pat_xxxxxxxx_...
pagenest-cli whoami
pagenest-cli sync ./notes /docs/notes --dry-run
pagenest-cli share /docs/notes/guide.md --mode reading --expires 7d
```

See [`docs/CLI.md`](docs/CLI.md) for the complete command reference and CI/CD scripting examples.

---

## Build from Source

### Prerequisites
- **Go** `1.23+`
- **Node.js** `20+` & **Yarn** (`assets/yarn.lock`)
- `zip`

### Build Frontend + Backend Single Binary

```bash
# 1. Build and embed frontend assets (or run: .build/build-assets.sh 1.0.0)
cd assets
yarn install --frozen-lockfile
npm_package_name=pagenest-drive-frontend npm_package_version=1.0.0 yarn build
cd ..
zip -r - assets/build > application/statics/assets.zip

# 2. Build PageNest Drive server binary
CGO_ENABLED=0 go build \
  -mod=readonly -trimpath -tags=ext_upload_keep_size \
  -ldflags="-s -w -buildid= -X github.com/wzf2000/pagenest-drive/application/constants.BackendVersion=1.0.0 -X github.com/wzf2000/pagenest-drive/application/constants.LastCommit=$(git rev-parse --short=7 HEAD)" \
  -o pagenest-drive .

# 3. Build pagenest-cli (pure Go stdlib, optional)
CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o pagenest-cli ./cmd/pagenest-cli
```

---

## Roadmap

- **Wave 1 (`v1.0.0` — Released)**: Editorial UI, `⌘K` Command Palette, Split Inspector & Quick Look, DB indexes & SHA-256 Dedup, Streaming ZIP & L1/L2 Cache, File Requests, Webhooks, Full-Text Search & Smart Views, Duplicate Cleaner, Shared Spaces, Share Delivery v2, Native OIDC SSO, Audit Logs, Storage Scrub, Prometheus `/metrics`, Fine-Grained PATs, and `pagenest-cli`.
- **Wave 2 (`v1.1.0` — Released)**: Knowledge & Reading Workbench 2.0 — cross-device reading progress sync, structured bookmarks/highlights/margin notes with Frontmatter `.md` export, pure-Go DOCX/XLSX/PPTX/EPUB/ODT full-text indexing, mobile bottom-tab navigation, immersive mobile reader, and PWA offline reading cache.
- **Wave 2 (`v1.2.0` — Released)**: Markdown editor paste-image auto-upload, `[[wikilink]]` navigation & Inspector backlinks, text/Markdown visual version Diff, batch rename & folder auto-filing rules, and `pagenest-cli watch`.
- **Wave 2 (`v1.3.0` — Released)**: Video cross-device resume & auto sibling subtitles (`.srt`/`.vtt`/`.ass` -> WebVTT), photo timeline scrubber & native Leaflet map footprint clustering, plus strictly opt-in (off by default) OpenAI-compatible doc summary/tag/Q&A assistant and scanned-PDF OCR hooks.
- **Wave 3 (`v2.0.0` — Released)**: Client-side Zero-Knowledge Encrypted Vault (`/vault` — WebCrypto `AES-256-GCM` two-layer envelope encryption, chunked `PNV1` format with tamper/reorder/truncation protection, 256-bit downloadable Recovery Key, idle auto-lock, isolated `0600` `.pnv` blob storage, and strict zero-leakage exclusion from search/thumbnails/shares/PAT/AI). See [`docs/ROADMAP.md`](docs/ROADMAP.md).
- **Wave 3 (`v2.3.0`)**: Cross-directory File Clipboard (`⌘C`/`⌘X`/`⌘V` + `FileClipboardPill`), Miller Columns directory view (`Layouts.columns`, 4-way keyboard nav, mobile single-column trail), immediate JWT session tracking & revocation (`/settings` + `/admin/security`), and opt-in Direct-Link/Share Anti-Hotlink & sliding-window Bulk Download Risk Control. See [`docs/ROADMAP.md`](docs/ROADMAP.md).

---

## License & Attribution

- **PageNest Drive** is derived from [Cloudreve](https://github.com/cloudreve/Cloudreve) v4.3.0 and distributed under the **GNU General Public License v3.0 (`GPL-3.0-only`)** — see [`LICENSE`](LICENSE) and [`NOTICE`](NOTICE).
- `internal/sqlitecompat` is a narrow local fork of `modernc.org/sqlite` v1.30.0 under the **BSD 3-Clause License** — see [`internal/sqlitecompat/LICENSE`](internal/sqlitecompat/LICENSE).
- Provided **AS IS** with **no warranty** of any kind. See [`NOTICE`](NOTICE) for full modification logs, third-party licenses, and trademark notices.
