# PageNest Drive Feature Guide & Practical Recipes

> **Built-in Interactive Guide**: After signing in to PageNest Drive, first-time users receive a 4-step welcome tour. You can reopen the interactive **Feature Guide (`/guide`)** anytime from the left sidebar or by pressing `⌘K` / `Ctrl+K` and searching `"guide"` to copy templates or replay the tour.

![Built-in Interactive Feature Guide](screenshots/06-feature-guide.png)

---

## Table of Contents

1. [Keyboard-First Workbench (`⌘K` · `Space` · `⌘V` · Split Inspector)](#1-keyboard-first-workbench)
2. [Cross-Device Reading, Annotations & PWA Offline Cache](#2-cross-device-reading-annotations--pwa-offline-cache)
3. [Markdown Paste-Image, `[[Wikilinks]]`, Backlinks & Version Diff](#3-markdown-paste-image-wikilinks-backlinks--version-diff)
4. [Multi-Format Full-Text Search, Smart Views, Batch Rename & Auto-Filing](#4-multi-format-full-text-search-smart-views-batch-rename--auto-filing)
5. [File Requests, Shared Spaces & Share Delivery v2](#5-file-requests-shared-spaces--share-delivery-v2)
6. [Video Resume, Auto Subtitles & Photo Map Footprints](#6-video-resume-auto-subtitles--photo-map-footprints)
7. [Client-Side Zero-Knowledge Privacy Vault (`/vault`)](#7-client-side-zero-knowledge-privacy-vault-vault)
8. [Scoped PATs, `pagenest-cli watch` & Opt-In AI / OCR](#8-scoped-pats-pagenest-cli-watch--opt-in-ai--ocr)

---

## 1. Keyboard-First Workbench

| Shortcut | Action | Typical Workflow |
| :--- | :--- | :--- |
| `⌘K` / `Ctrl+K` | Global Command Palette | Search filenames, full-text indexed documents, Smart Views, or jump to any route |
| `/` | Quick Search | Open the Command Palette outside text inputs with a single key |
| `Space` | Quick Look | Preview the selected image, PDF, Markdown, or video without leaving the folder |
| `j` / `k` or `↑` / `↓` | Continuous Browse | Move selection while the Right-Hand Split Inspector updates live |
| `h` / `l` or `←` / `→` | Miller Columns Nav | Navigate across parent/child columns when **Columns** layout is active |
| `⌘C` / `⌘X` / `⌘V` | File Clipboard / Upload | Copy or cut files across directories (`⌘V` pastes external screenshots/files first if present) |
| `Esc` | Clear / Dismiss | Clear the active file clipboard cleanly, or dismiss Quick Look / drawers / dialogs |

- Switch layouts in **View Options** (`Grid` / `List` / `Gallery` / `Bookshelf` / **Columns**) — **Miller Columns** expands nested parent/child directories side by side with `1px` dividers, inline per-column filter, cross-column drag-and-drop, and single-column breadcrumb degradation on mobile screens.
- Selecting a single file updates the resizable **Split Inspector** (thumbnail, EXIF, SHA-256, active shares, incoming Markdown backlinks, and version summary).
- Selecting multiple files reveals the bottom **Floating Action Dock** without shifting the top search bar.

![Editorial Workspace & Right-Hand Split Inspector](screenshots/01-workspace-inspector.png)

| Global `⌘K` Full-Text Search | Slate-Pine Dark Mode |
| :---: | :---: |
| ![Command Palette](screenshots/02-command-palette.png) | ![Dark Mode Workspace](screenshots/07-dark-theme-workspace.png) |

---

## 2. Cross-Device Reading, Annotations & PWA Offline Cache

### 2.1 Automatic Last-Write-Wins (LWW) Progress Sync
Opening any **Markdown**, **PDF**, or **EPUB** file automatically reconciles local progress with `/api/ext/v1/reading/progress` by `updatedAt` timestamp:
- Start reading a PDF on desktop at page 42, switch to your phone/tablet, and resume immediately at page 42.
- Progress updates made offline queue automatically and flush silently once connectivity returns.

### 2.2 Bookmarks, Highlights & Frontmatter `.notes.md` Export

![Editorial Markdown Reader & Synced Annotations Drawer](screenshots/03-markdown-reader-notes.png)
1. Click **Notes** in the reader toolbar to open the annotations drawer.
2. Click **+ Bookmark Here** or select text in the document to capture highlights with four editorial colors (`sage`, `amber`, `sky`, `rose`) and margin notes.
3. Click any anchor chip (e.g. `P.7 · Consensus`) to jump straight back to that page, heading, or EPUB CFI.
4. Click **Export .md** or **Copy MD** to generate a **PageNest / MarkBridge / Obsidian**-ready Markdown note:

```markdown
---
title: "Distributed Systems — Reading Notes"
source_file: "Distributed Systems.pdf"
source_type: "pdf"
reading_progress: 75%
annotation_count: 2
exported_at: "2026-12-10T01:20:00Z"
tags:
  - reading-notes
  - pagenest-drive
---

# Distributed Systems — Reading Notes

> Source: `Distributed Systems.pdf` · Progress: **75%**

## 1. [HIGHLIGHT] Page 7 · Consensus

> Safety holds even under asynchronous network partitions.

Compare with Raft leader lease assumptions.
```

> Annotations live in a dedicated `reading_annotations` table — original PDF/EPUB bytes are **never mutated**, preserving same-policy `SHA-256` deduplication.

### 2.4 Inline Highlights, Folder Presets & Structured Metadata Templates (`v2.7.0`)

![Folder editorial banner, bookshelf preset, and structured metadata inspector](screenshots/11-folder-presets-highlights.png)

- **PDF & Markdown Inline Highlighter**: Select text in read mode inside any PDF or Markdown document to trigger the four-color (`sage`, `amber`, `sky`, `rose`) floating toolbar (one-click highlight, highlight with note, or copy quote). Saved highlights render via non-invasive overlay layers (immune to MDXEditor/Lexical mutations and aligned across zoom, paging, and light/dark themes) with bidirectional click-to-focus and pulse sync with the annotations drawer.
- **Per-Folder Default Views & Editorial Banners**: Open **More Actions** or right-click a folder -> **Folder Appearance & Defaults** to bind a temporary default layout (`grid`/`list`/`gallery`/`bookshelf`/`columns`), sort order, and optional Morandi 1px banner/description without overwriting your global preferences.
- **Asset Metadata Templates & Smart Views**: Use the Split Inspector **Structured Properties** card (`Books`, `Papers`, `Projects`, `Photos`, persisted as public `ext:meta:*` keys with zero schema change) and filter across your entire drive in `/smart-views` using quick-pick metadata chips and visible rule summary chips.

### 2.3 PWA Offline Cache & Mobile Focus Mode
- Click **Offline** in the reader toolbar to cache the document in the browser Cache API for zero-network commutes; opening it offline transparently falls back to the cached copy.
- On mobile viewports, use the 5-tab **Bottom Navigation** (**Files / Library / Search / Spaces / More**); scrolling down in a reader hides the top chrome automatically for edge-to-edge focus.

---

## 3. Markdown Paste-Image, `[[Wikilinks]]`, Backlinks & Version Diff

- **Paste-Image Auto-Archive**: In Markdown Edit mode, press `⌘V` / `Ctrl+V` with a screenshot in your clipboard. PageNest Drive uploads it into an `attachments/` subfolder and inserts `![alt](./attachments/...)` at the cursor.
- **One-Click Copy Reference**: Use the Split Inspector or Context Menu to copy a Markdown link or direct link for any file.
- **Wikilinks & Backlinks**:
  ```markdown
  See [[Storage Architecture]] or [Deployment Checklist](./deploy-checklist.md#verification).
  ```
  Clicking links in Read mode resolves and opens the target file (with disambiguation modal if multiple files match); the Split Inspector displays all incoming **Backlinks** for the selected note.
- **Visual Version Diff**: Open **Version Control** on any Markdown, text, or code file and click **Diff** to inspect Split or Unified line-level changes before restoring.

---

## 4. Multi-Format Full-Text Search, Smart Views, Batch Rename & Auto-Filing

- **Zero-Dependency Full-Text Search**: Pure-Go extractors index Markdown, code/text, **PDF text layers**, **DOCX**, **XLSX**, **PPTX**, **EPUB** (OPF spine order), and **ODT** inside SQLite FTS5 or MariaDB/MySQL InnoDB `FULLTEXT`.
- **Batch Rename Recipes** (Multi-select → Floating Action Dock → *Batch Rename*):
  - Date + padded counter: `{YYYY}-{MM}-{DD}_report_{001}` → `2026-12-10_report_001.pdf`
  - Regex whitespace cleanup: Find `\s+` (Regex ON) → Replace `-`
  - Built-in conflict & rename-cycle detection with live before/after preview.
- **Folder Auto-Filing Rules** (Folder menu → *Auto-Filing Rules*, off by default with zero overhead on unconfigured folders):
  ```text
  *.pdf              -> Papers/{YYYY}/{MM}
  *.png,*.jpg,*.webp -> Images/{YYYY}/{ext}
  ```

---

## 5. File Requests, Shared Spaces & Share Delivery v2

![File Requests Dropbox Console](screenshots/04-file-requests.png)

- **File Requests (`/file-requests`)**: Issue write-only `/collect/:token` upload links with password, expiry, extension/size/count limits, and automatic submitter subfolder routing — guests can submit files without seeing other submissions.
- **Shared Spaces (`/spaces`)**: Collaborate with `viewer`, `editor`, and `manager` roles isolated strictly to the space subtree.
- **Share Delivery v2**: Switch shares to **Gallery** or **Reading** view, enable tiled SVG dynamic watermarks (`{{viewer}} · {{ip}} · {{date}} · {{share_id}}`), enable atomic **burn-after-reading**, and inspect access analytics.

---

## 6. Video Resume, Auto Subtitles & Photo Map Footprints

- **Video Resume & Sibling Subtitles**: Playback position syncs across devices via the shared progress store. Place `.srt`, `.vtt`, or `.ass` subtitles alongside the video (`lecture.mp4` + `lecture.en.srt` + `lecture.zh.ass`) and the player converts and mounts them in-browser automatically.
- **Photo Timeline Scrubber & Leaflet Photo Map (`/media-map`)**: Jump across years/months via the right-edge Timeline Scrubber, or browse GPS-tagged photos clustered on native Leaflet maps.

---

## 7. Client-Side Zero-Knowledge Privacy Vault (`/vault`)

![Zero-Knowledge Privacy Vault Setup & Security Architecture](screenshots/05-vault-zero-knowledge.png)

```mermaid
flowchart LR
    Pass["User Passphrase"] -->|"PBKDF2-SHA256 (>=600k)"| KEK1["Passphrase KEK"]
    Rec["One-Time 256-bit Recovery Key"] -->|"PBKDF2-SHA256"| KEK2["Recovery KEK"]
    KEK1 -->|"AES-256-GCM Wrap"| MK["Vault Master Key (Memory-Only)"]
    KEK2 -->|"AES-256-GCM Wrap"| MK
    MK -->|"Wraps Per-File DEK"| File["PNV1 1 MiB Chunked AEAD + Encrypted Metadata"]
    File -->|"Opaque Ciphertext Only"| Server["PageNest Server (Zero Plaintext Visibility)"]
```

- **True End-to-End Isolation**: Both filenames and file bytes are encrypted in the browser with WebCrypto `AES-256-GCM`. Keys stay strictly in page memory (with configurable idle auto-lock and instant lock).
- **Recovery Key**: Download and store your one-time 256-bit Recovery Key safely during setup — neither server nor admins can recover a forgotten Vault passphrase.
- **Zero-Leakage Guarantee**: Vault items are permanently excluded from search indexes, thumbnails/EXIF pipelines, public shares, WebDAV, AI/OCR hooks, and PAT access.

---

## 8. Scoped PATs, `pagenest-cli watch` & Opt-In AI / OCR

```bash
# Authenticate with a directory-jailed PAT from Settings -> Access Tokens
pagenest-cli login --url https://your-drive.example.com --token pn_pat_xxxxxxxx_...

# Continuous local folder watch sync (portable pure Go stdlib)
pagenest-cli watch ./notes /docs/notes \
  --interval 2s \
  --debounce 800ms \
  --ignore ".git,.DS_Store,*.tmp"
```

See [`docs/CLI.md`](CLI.md) for all CLI commands.

- **Opt-In AI & OCR (Off by Default)**: When unconfigured, PageNest Drive renders zero AI UI clutter and makes zero external calls. Administrators can optionally configure an OpenAI-compatible endpoint (including local Ollama/vLLM) and/or a scanned PDF OCR hook under **Admin → Intelligence (AI & OCR)** to unlock per-document summaries, tag suggestions, and contextual Q&A.
- **Active Sessions & Anti-Hotlink Risk Control**:
  - Users can inspect signed-in devices, login methods, and last-seen times under **Settings → Password & Security → Active Sessions**, and revoke individual devices or all other sessions immediately.
  - Administrators can search and revoke sessions globally under **Admin → Security & Sessions (`/admin/security`)**, and configure opt-in **Referer allowlist/denylist**, **User-Agent denylist**, and sliding-window **Bulk Download Anomaly Detection** (`alert_only` + `security.download_anomaly` webhook or HTTP `429` throttle) backed by a live **Dry-Run Rule Tester**.

---

## 9. Knowledge Hub (`/knowledge`) & Starred Files (`v2.4.0`)

- **Workspace Starred Files (Zero Schema Change)**: Select any file or folder in the Drive and press **`S`** (or use the context menu, floating selection dock, or Split Inspector header) to toggle `ext:starred = "1"` metadata. Subtle star badges appear across Grid, List, Bookshelf, and Miller Columns views, while trashed items are excluded automatically.
- **Continue Reading & Starred Overview (`/knowledge`)**: Editorial KPI summary plus cross-format resume cards (`Markdown`, `PDF`, `EPUB`, `Video`) and a quick-access Starred Files list with one-click Open, Locate Folder, and Unstar actions.
- **Cross-Document Highlights & Notes (`/knowledge?tab=annotations`)**: A Readwise-style stream aggregating every bookmark, highlight, and margin note. Filter by keyword, type, four editorial color accents (`sage`, `amber`, `sky`, `rose`), and document format; then **Copy Markdown**, **Download `.md`**, or **Save to Drive** as a YAML-frontmatter digest grouped by file.
- **Bi-Directional Link Graph (`/knowledge?tab=graph`)**: A zero-dependency Canvas + TypeScript force graph powered by `GET /api/ext/v1/docs/graph` (capped at 300 notes / 1500 edges, respecting PAT `files:read` and `path_prefix`). Supports cursor-anchored wheel zoom, pan, node dragging, search highlighting, orphan filtering, folder-group legends, and a responsive node detail panel with clickable backlinks and outgoing links.

<p align="center">
  <img src="screenshots/08-knowledge-hub-graph.png" alt="PageNest Drive Knowledge Hub & Bi-Directional Link Graph" width="100%" />
</p>

---

## 10. File Discussions, Space Activity & Share Review Mode (`v2.5.0`)

- **Split Inspector Discussion Threads (`file_comments`)**: Open the right-hand Split Inspector on any personal or shared-space file to post threaded replies, filter unresolved items, mark threads resolved/reopened, and attach video timestamps (`@ mm:ss`) that jump playback directly inside the Video Viewer (or optional normalized image anchors via API). Strictly excludes zero-knowledge `/vault` items.
- **Shared Space Activity Timeline (`space_activities`)**: Inside `/spaces/:id`, toggle the **Activity** drawer to review uploads, new folders, renames, deletions, member role changes, space updates, and discussion comments with action-type filter chips.
- **Opt-In Share Delivery Review & Client Picks (`share_picks`)**: Share Delivery v2 adds two optional toggles — **Allow review comments** and **Allow client picks** — both **off by default** for zero visual noise. When enabled, gallery and reading delivery pages show a refined **Pick** toggle with short notes, a **Picked only** filter, and a side **Review Comments** panel backed by IP/share rate limiting and `share.commented` webhooks. Owners inspect totals and export picked filenames as **Copy / TXT / CSV** from **My Shares**.

<p align="center">
  <img src="screenshots/09-share-review-comments.png" alt="PageNest Drive Share Delivery Review & Client Picks Mode" width="100%" />
</p>

---

## 11. Persistent Audio Player, Lifecycle Governance & `pagenest-cli pull/diff` (`v2.6.0`)

- **Global Persistent Bottom Audio / Podcast Player**: Reuses `reading_progress` (`kind: "audio"`, zero new tables) for cross-device LWW resume (auto-restarts from 0 when past 95% complete) and surfaces audio cards inside `/knowledge`. Mounted at the global layout level so playback continues uninterrupted across directory switches, `/knowledge`, `/spaces`, and mobile viewports (automatically lifted above the `< sm` bottom navigation bar). Includes same-directory auto-queue, automatic `.lrc` synced lyrics drawer with click-to-seek, `0.75×–2.0×` speed memory, ±15s skip buttons & `Alt+←`/`Alt+→` shortcuts, and sleep timer countdown (`15m / 30m / 60m / end of track`).
- **Admin Data Lifecycle Governance (`/admin/lifecycle`)**: Additive schema `milestone-11a` (`lifecycle_policies`, `lifecycle_runs`, SQLite/MariaDB/PostgreSQL compatible) with session-only admin APIs (`RejectPAT()`). Define **Trash Cleanup**, **Expired/Exhausted Share Cleanup**, and **Storage Tier Migration** rules (local → local atomic copy + SHA-256 verification; `/vault` and trash strictly excluded; unsupported driver pairs safely skipped with stats). Every rule supports read-only **Dry-Run preview** and records full audit logs; no automatic task runs unless explicitly enabled.
- **`pagenest-cli diff` & `pull`**: Compare local and remote folders recursively (`only_local`, `only_remote`, `modified`, `unchanged`) and pull incremental changes with SHA-256 skipping, `--dry-run`, `--delete`, `--ignore`, `--json`, and strict local directory containment.

<p align="center">
  <img src="screenshots/10-audio-player-lifecycle.png" alt="PageNest Drive Persistent Audio Player and Lifecycle Governance" width="100%" />
</p>

---

## 12. Offline Reading Pack, Custom Shortcuts & Admin Config Snapshot (`v2.8.0`)

- **PWA Offline Reading Pack (`/knowledge?tab=offline`)**: Upgraded `CacheStorage` + `IndexedDB` manifest lets you save any Markdown, PDF, or EPUB document offline from the file context menu, reader toolbar, or one-click **Cache All Starred Docs** with live progress and browser quota usage. Zero-knowledge `/vault` content is strictly excluded. While offline, a subtle top-bar pill appears, cached documents open instantly without network round-trips, and reading progress (LWW) plus highlights/notes are queued locally and synced automatically on reconnect.
- **Custom Keybindings & `?` Reference**: Press `?` anywhere outside inputs (and CodeMirror/Monaco editors) to open the two-column editorial cheatsheet. Visit `/settings?tab=preference#keybindings` to record custom chords across Navigation, Files & Editing, and Workspace with automatic macOS/Windows `Mod` mapping and real-time conflict blocking.
- **Admin Config Snapshot & Health (`/admin/backup`)**: Session-only admin console (`RejectPAT()`). Inspect database dialect, schema revision (`milestone-11a`), SQLite `PRAGMA integrity_check` (or MySQL/PostgreSQL version probe), core table counts, and storage policy summaries; download secret-redacted configuration snapshot JSON files (passwords, active sessions, PATs, and zero-knowledge vaults strictly excluded); and upload historical snapshots (`<= 5 MiB`) for read-only structural diffs.

<p align="center">
  <img src="screenshots/12-offline-shortcuts-snapshot.png" alt="PageNest Drive Offline Reading Pack, Custom Shortcuts and Admin Config Snapshot" width="100%" />
</p>

---

## 13. Photography EXIF Histogram, Split Reader & Advanced Search Syntax (`v2.9.0`)

- **Photography Pro EXIF Card & Pure-Canvas RGB Histogram**: Press `I` in Lightbox or open the Split Inspector on any raster image to inspect structured camera body, lens, focal length, aperture, shutter speed, ISO, taken date, resolution, and a live 256-bin R/G/B + Rec.709 luminance overlay histogram (toggle `L/R/G/B`, hover to isolate channels, track shadow/highlight clipping). Vector SVGs and cross-origin tainted images degrade gracefully with zero console errors. `GalleryView` auto-reveals Camera, Year, and Focal range quick-filter pills only when EXIF metadata is present.
- **Side-by-Side Split Reader (`MarkdownViewer` & `PdfViewer`)**: On desktop (`>= md`), toggle **Split View** in the reader toolbar to drag the `30%–70%` divider (persisted automatically) and open a companion document from Current Folder, Starred, Recent, Backlinks, or full-text search. Markdown companions switch smoothly between read mode and a fast source editor (`⌘/Ctrl+S`), and one click creates `Notes - <name>.md` in the same folder.
- **Advanced `⌘K` & Full-Text Structured Search Syntax**: Mix free-text terms or run filter-only queries like `starred:true ext:pdf,md in:/Research size:>10mb after:2026-01-01 before:2026-12`. `CommandPalette` renders removable colored filter chips, shows starter hint chips when empty, and receives transparent `parsed_filters` from `GET /api/ext/v1/search/fulltext` while preserving strict owner isolation, `/vault` exclusion, and PAT `path_prefix` boundaries.

<p align="center">
  <img src="screenshots/13-split-reader-histogram.png" alt="PageNest Drive Split Reader, EXIF Histogram and Advanced Search Syntax" width="100%" />
</p>

---

## 14. Portable Knowledge Export, Pinned Quick Access & E2E Smoke Suite (`v3.0.0`)

- **First-Screen Bundle Slimming**: Main entry `assets/index-*.js` trimmed from `2,539.03 kB (773.96 kB gzip)` to `1,338.05 kB (413.36 kB gzip)` (**-47.3% raw / -46.6% gzip**) via stable vendor chunk splitting and per-route / per-viewer `React.lazy` boundaries while keeping a single `/assets/index-<hash>.js` entry and zero Rollup circular dependency warnings.
- **Portable Knowledge Vault Export (`.zip`)**: Open `/knowledge` and click **Export Vault (.zip)** to stream an Obsidian/Markdown-compatible archive (`POST /api/ext/v1/knowledge/export-vault`). Choose **All Markdown notes**, **Starred only**, or a **Folder prefix**, and optionally bundle `Reading-Highlights/` (YAML Frontmatter), `README-MOC.md`, and `knowledge-graph.json`. Zero-knowledge `/vault` entries and trash items are strictly excluded; exports are capped at `1,000` files / `200 MiB` uncompressed with strict ZIP path sanitization and audit logging.
- **Sidebar Pinned Quick Access**: Right-click any owned folder (or open the folder top-bar **More Actions** menu) and choose **Pin to Quick Access** (`ext:pinned = "1"`, zero new tables). A quiet **Pinned** group appears in the sidebar only when at least 1 folder is pinned, with hover-to-unpin controls.
- **Built-In CDP Smoke Regression Suite**: Run `node scripts/e2e-smoke.mjs --bin ./pagenest-drive --shots /tmp/e2e-shots` against any compiled binary to spin up an isolated SQLite instance and verify `/api/ext/v1/build`, pinned folders, Knowledge Hub tabs, real `.zip` streaming export (and `/vault` exclusion), lazy routes, dark mode, `390×844` mobile overflow, and zero uncaught exceptions.

<p align="center">
  <img src="screenshots/14-v3-knowledge-export.png" alt="PageNest Drive Knowledge Hub Export Dialog and Pinned Quick Access" width="100%" />
</p>

---

## 15. Storage Insights, Batch Image Optimizer & Share QR Cards (`v3.1.0`)

- **Personal Storage Insights (`/storage-insights`)**: Click **Storage Insights** in the sidebar, click the sidebar storage capacity card, or press `⌘K` to view live quota usage, 6-category breakdown via a **zero-dependency native SVG donut chart**, Top 10 largest directories (click any row to browse), Top 20 largest active files, stale large files (>180 days, ≥5 MiB), and Recycle Bin estimates with one-click navigation to `/duplicates` or Trash. Zero-knowledge `/vault` is always excluded (`GET /api/ext/v1/storage/insights`).
- **Browser Batch Image Optimizer**: Select one or more `.png`, `.jpg`, `.jpeg`, `.webp`, or `.bmp` images in the workbench and choose **Batch Optimize Images** from the context menu or floating selection dock. Uses `createImageBitmap` + Canvas 100% locally in your browser (zero server CPU load) with target format (WebP recommended / JPEG / PNG), quality slider (`0.50`–`0.98`), max edge presets (`Orig` / `2560` / `1920` / `1280`), safe `optimized/` subfolder output (or same-format overwrite with explicit warning confirmation), live savings preview, and one-click upload back to Drive.
- **Zero-Dependency Share QR Code Cards**: From any created share link dialog or **My Shares** card menu, click **QR Code Card** to render a crisp vector QR code (pure-TS ISO/IEC 18004 Byte-mode EC-M V1–V10 encoder, zero third-party libraries) in **Warm Paper** or **Slate Pine** style, toggle extraction code & expiry labels, download SVG, or export a high-res PNG share card.

<p align="center">
  <img src="screenshots/15-storage-insights-qr.png" alt="PageNest Drive Storage Insights SVG Donut Chart and Directory Ranking" width="100%" />
</p>
