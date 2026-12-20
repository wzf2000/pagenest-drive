# PageNest Roadmap & Milestone 1 Blueprint

PageNest is a self-hosted **modern file and knowledge workbench** derived from Cloudreve 4.3.0 (GPLv3), designed to clearly differentiate itself in visual craft, keyboard-first ergonomics, developer automation, and storage observability while remaining a lightweight Go single binary.

## Product Positioning

- **Primary Focus**: Personal & small-team file and document workbench (clean reading & organizing experience, fast search, flexible delivery/collection, zero commercial paywall stubs).
- **Secondary Pillars**:
  - Moderate media support (clean gallery/EXIF/video experience without heavy AI bloat).
  - Developer-friendly workflows (CLI, fine-grained PATs, Webhooks, Prometheus observability).

---

## Wave 1 Scope (Locked Across Four Dimensions)

### 1. User-Facing Features
- **File Requests (反向文件收集箱)**: Write-only upload links with expiry, max file size/count, allowed extensions, optional submitter note, and auto-归档 folder routing.
- **Full-Text Search & Smart Views**: Zero-dependency built-in full-text indexing (Markdown, plain text, PDF text layer; SQLite FTS5 + MariaDB ngram `FULLTEXT` behind a pluggable `SearchProvider` interface) + saved dynamic filter views pinned to the sidebar.
- **Content-Addressed Deduplication & Duplicate Cleaner**: Same-policy instant upload (秒传) via `entities.content_sha256` + personal duplicate inspection & cleanup view.
- **Upgraded Share Delivery Pages**: Gallery & reading-mode share views, dynamic watermark, burn-after-reading, access analytics, and download notifications.
- **Shared Spaces (共享空间)**: Project/team spaces decoupled from individual user ownership, with three clean roles (`viewer`, `editor`, `manager`).
- **Developer CLI & Fine-Grained PATs**: Directory- and scope-restricted Personal Access Tokens + open-source CLI for upload, sync, and link generation.

### 2. Admin & Operations Features
- **Complete Removal of Commercial Paywall Stubs**: Remove `ProDialog` / `ProChip` upsells across the admin console and promote native extensions (weighted storage pools, retained-source import, restricted shares, share shortcuts) to first-class UI.
- **Native OIDC / OAuth2 Login & Group Mapping**: Support GitHub, Authentik, Authelia, Keycloak, and standard OIDC providers.
- **Structured Audit Log**: Searchable, exportable audit trail for auth, permission/config mutations, shares, file requests, and deletions.
- **Storage Consistency & Orphan Scanner (Scrub)**: Detect missing physical files, unreferenced storage objects, and reference-count drift with Dry-Run preview and safe repair.
- **Event Hooks / Webhooks**: Signed outbound webhooks with retries on upload completion, file request submission, share download, and quota alerts.
- **Observability & Queue Console**: Native Prometheus `/metrics`, storage/traffic breakdown dashboard, and dead-letter/retry queue management.

### 3. Frontend UI & Interaction Paradigm
- **Incremental Overhaul on Existing React + Vite Stack**: Preserve battle-tested uploaders and viewers while replacing the visual design system and interaction chrome.
- **PageNest Editorial Design System**: Warm paper light surface (`#F7F6F2`), forest green primary accent (`#355848`), sage hover states (`#EAF0EC`), crisp `1px` hairlines instead of heavy Material elevation shadows, low-fatigue dark slate theme, and `tabular-nums` metadata alignment.
- **Global Command Palette (`⌘K` / `Ctrl+K`)**: Unified directory jump, filename/tag/full-text search, and action launcher.
- **Right-Hand Split Inspector & `Space` Quick Look**: Non-blocking detail/preview/EXIF/share/version panel with arrow-key continuous browsing.
- **Floating Action Dock & Clipboard Paste Upload**: Bottom floating selection capsule replacing top-bar layout shifts + global `Cmd/Ctrl+V` paste-to-upload for images and text/Markdown.
- **Bookshelf / Reading View**: Reading-friendly layout and progress/outline polish for Markdown, PDF, and EPUB collections.

### 4. Backend & Database Optimizations
- **Additive Schema Evolution**: Backward-compatible migrations with first-class MariaDB/MySQL and SQLite tuning.
- **Core Indexes & Deduplication**:
  - `files`: composite indexes on `(owner_id, type, updated_at)` and `(owner_id, primary_entity)`.
  - `entities`: `content_sha256` column + composite index `(storage_policy_entities, size, content_sha256)` for instant upload dedup, plus `(storage_policy_entities, reference_count)`, `(upload_session_id)`, `(created_by)`.
  - `metadata`: reverse lookup index `(name, value(128))`.
  - `shares`: indexes on `(user_id, created_at)` and `(expires)`.
  - SQLite: separate writer (`MaxOpenConns=1`) and concurrent reader pools with `WAL`, `synchronous=NORMAL`, `busy_timeout`, and `mmap_size`.
- **On-the-Fly Streaming Archive Downloads**: Stream multi-file ZIP downloads without full temp-disk buffering, plus buffer-pooled zero-copy local reads.
- **Two-Tier Cache**: In-process L1 LRU cache with Redis Pub/Sub invalidation for hot settings, policies, and group configs.
- **Priority Job Lanes**: Separate interactive tasks (thumbnails, metadata) from heavy background jobs (archives, indexing, remote downloads) with concurrency and memory isolation.

### Wave 2+ Roadmap (v1.1.0 – v2.3.0, User-Experience & Security Focused)

- **`v1.1.0` (Milestone 5) — Knowledge & Reading Workbench 2.0**:
  - Cross-device server-synced reading & playback progress (`reading_progress` table, LWW merge across Markdown, PDF, EPUB, and Video).
  - Structured bookmarks, highlights, and margin notes (`reading_annotations` table — preserving original file SHA-256 deduplication) + global annotation search + one-click export to Frontmatter `.md` reading notes inside the Drive.
  - Pure-Go zero-dependency full-text extractors extended to `.docx`, `.xlsx`, `.pptx`, `.epub`, and `.odt`.
  - Mobile-first reading & navigation polish: native-style mobile bottom-tab navigation, immersive scroll-to-hide mobile reader chrome, and PWA offline reading cache for pinned PDF/EPUB/Markdown documents.
- **`v1.2.0` (Milestone 6 — Released) — Markdown Writing, Ecosystem & Automation**:
  - Markdown editor clipboard image auto-upload (`attachments/`) & relative link insertion/preview, one-click Markdown / direct-link / `[[wikilink]]` copy, `[[wikilink]]` & relative `.md` link navigation with disambiguation + Split Inspector backlinks (`/api/ext/v1/docs/backlinks`, `/api/ext/v1/docs/resolve`), and visual Split/Unified version Diff for text/Markdown files.
  - Batch rename (numbering/date/regex templates + conflict detection), opt-in folder auto-filing rules (`milestone-6a`, `folder_filing_rules`, `/api/ext/v1/filing-rules`, upload completion hook), and `pagenest-cli watch` continuous local directory sync (`--interval`, `--debounce`, `--ignore`, `--dry-run`).
- **`v1.3.0` (Milestone 7 — Released) — Light Media Craft & Opt-In Intelligence**:
  - Video cross-device resume (`kind: "video"` reusing `reading_progress` & `/api/ext/v1/reading/progress`) + automatic sibling `.srt`/`.vtt`/`.ass` subtitle discovery and pure-TS WebVTT conversion, photo monthly timeline scrubber (`GET /api/ext/v1/media/timeline`), and native Leaflet map footprint clustering (`GET /api/ext/v1/media/map-points`).
  - Strictly opt-in (off by default, zero UI noise when unconfigured) OpenAI-compatible document summary/tagging/Q&A connector (`/api/ext/v1/ai/*`) and optional scanned-PDF OCR hook (`pkg/search/extract` + `pkg/ai`, `/api/ext/v1/admin/intelligence`).
- **`v2.0.0` (Milestone 8 — Released) — Client-Side Zero-Knowledge Vault**:
  - Browser-side WebCrypto `AES-256-GCM` encrypted Vault spaces (`/vault`, `milestone-8a` schema `zk_vaults` & `zk_vault_items`, isolated `<data>/vault/` `0600` `.pnv` storage): two-layer envelope key wrapping (`PBKDF2-SHA256` >= 600,000 iterations + downloadable 256-bit `PNVK-...` Recovery Key via `HKDF-SHA256`), chunked `PNV1` binary format with per-file DEK + deterministic per-chunk IV & AAD tamper/reorder/truncation protection, memory-only non-extractable runtime keys with configurable idle auto-lock, safe in-browser Blob URL previewing, session-only `/api/ext/v1/vault` API (`RejectPAT()`), and strict exclusion from server-side full-text indexing, thumbnails/EXIF, shares, WebDAV, and AI/OCR.
- **`v2.3.0` (Milestone 9A + 9B + 9C) — File-Level Clipboard, Miller Columns & Security Governance**:
  - **Milestone 9A (Cross-Directory File Clipboard)**: `fileClipboard` state with `⌘C` / `⌘X` / `⌘V` / `Esc` shortcuts, persistent bottom `FileClipboardPill`, cut-state visual feedback (`opacity: 0.52` + dashed borders) across Grid/List/Bookshelf/Gallery/Columns, ContextMenu / Floating Action Dock / `⌘K` entries, and deterministic arbitration with external clipboard paste-upload (`Uploader.tsx` prioritizes external images/files before internal drive paste).
  - **Milestone 9B (Miller Columns View)**: `Layouts.columns` multi-column explorer (`ColumnsView`, `ColumnPane`, `columnsLogic`), progressive folder expansion synced with URL history, `1px` dividers, inline per-column filter, Split Inspector & `Space` Quick Look linkage, 4-way keyboard navigation (`↑/↓/←/→` & `j/k/h/l`), cross-column drag-and-drop, and `< sm` ancestor trail single-column degradation.
  - **Milestone 9C (Active Sessions & Anti-Hotlink / Bulk Download Risk Control)**: `RootTokenID` written into both JWT `AccessToken` & `RefreshToken` with immediate `jwt_revoke_<rootTokenID>` invalidation in `VerifyAndRetrieveUser()`, additive `milestone-9a` `user_sessions` table (`uap-go` device parsing + 5-min throttled activity tracking), session-only (`/api/ext/v1/sessions*`, `/api/ext/v1/admin/sessions*`) APIs (`RejectPAT()`), `/settings` Active Sessions card, `/admin/security` dual-tab console, plus opt-in `pkg/security/riskcontrol` (direct-link & public-share Referer/UA anti-hotlink filters, sliding-window bulk download detection with `alert_only`/`throttle` HTTP 429 + `security.download_anomaly` webhook, and live Dry-Run Rule Tester).
- **`v2.4.0` (Milestone 10) — Knowledge Hub (`/knowledge`) & Workspace Starred Files**:
  - **Zero Schema Change**: Built entirely on existing `metadata` (`ext:starred = "1"`), `reading_progress`, `reading_annotations`, and `file_search_indexes` tables.
  - **Starred Files**: `POST /api/ext/v1/files/star`, `DELETE /api/ext/v1/files/star`, and `GET /api/ext/v1/files/starred` (strict owner isolation, trash exclusion, PAT `files:read`/`files:write` & `path_prefix` enforcement) wired into ContextMenu, Floating Action Dock, Split Inspector header, Grid/List/Bookshelf/Columns badges, and bare `S` shortcut.
  - **Cross-Document Reading & Annotation Hub**: Session-only (`RejectPAT()`) `GET /api/ext/v1/reading/hub`, `GET /api/ext/v1/reading/annotations/all` (keyword, type, color, kind filters + SQLite/MariaDB/Postgres pagination), and `POST /api/ext/v1/reading/annotations/export-all` (YAML-frontmatter Markdown grouped by document with Copy, Download `.md`, and Save to Drive).
  - **Zero-Dependency Bi-Link Knowledge Graph**: `GET /api/ext/v1/docs/graph` (PAT `files:read` + `path_prefix` aware, 300-node / 1500-edge safety cap, reuses `wikiLinkRE`/`markdownLinkRE`/`fenceLineRE`) paired with pure Canvas + TypeScript force layout (`knowledgeGraphLayout.ts`) featuring pan, cursor-anchored zoom, node drag, search highlight, orphan filter, Morandi folder-group legend, and responsive side/bottom node inspector.
- **`v2.5.0` (Milestone 11) — File Discussions, Space Activity Feed & Share Review Mode**:
  - **Additive Schema `milestone-10a`** (SQLite / MariaDB / PostgreSQL compatible): `file_comments`, `space_activities`, and `share_picks` (strictly excluding zero-knowledge `/vault` items).
  - **File Comments API & Split Inspector Discussion**: `GET/POST /api/ext/v1/files/:id/comments`, `PATCH /api/ext/v1/files/:id/comments/:comment_id/resolve`, and `DELETE /api/ext/v1/files/:id/comments/:comment_id` with owner/space-member authorization, PAT `files:read`/`files:write` + `path_prefix` enforcement, threaded replies, resolve/reopen, optional image anchor coordinates, and live video timestamp capture/seek bridge.
  - **Shared Space Activity Timeline**: `GET /api/ext/v1/spaces/:id/activities` with action filtering and pagination, automatically populated (fail-safe) across space uploads, folder creates, renames, deletes, member updates, settings edits, and file comments, surfaced in the `/spaces/:id` **Activity** drawer.
  - **Opt-In Share Delivery Review & Client Picks**: `allow_review_comments` and `allow_picks` toggles (default `false`, zero UI noise when off); rate-limited public endpoints `GET /api/ext/v1/shares/:id/review`, `POST /api/ext/v1/shares/:id/comments` (emitting `share.commented` webhook), `POST/DELETE /api/ext/v1/shares/:id/picks`; owner summary & formula-safe export `GET /api/ext/v1/shares/:id/picks/summary` (`JSON` / `TXT` / `CSV`) integrated into **My Shares**.
- **`v2.6.0` (Milestone 12) — Persistent Audio/Podcast Player, Data Lifecycle Governance & `pagenest-cli pull/diff`**:
  - **Global Persistent Bottom Audio Player**: Reuses `reading_progress` (`kind: "audio"`, zero new tables) for cross-device LWW resume (>95% restarts from 0), adds audio resume cards in `/knowledge`, promotes `MusicPlayer` into `NavBarFrame` (survives route navigation; lifted above mobile `< sm` bottom nav), and adds pure-TS `.lrc` synced lyrics drawer, same-folder queue, `0.75×–2.0×` speed memory, ±15s skip (`Alt+←`/`Alt+→`), and sleep timer countdown.
  - **Admin Data Lifecycle Governance (`/admin/lifecycle`)**: Additive `milestone-11a` schema (`lifecycle_policies`, `lifecycle_runs`, SQLite/MariaDB/PostgreSQL compatible) with strict read-only Dry-Run preview, audit logging, and `/vault` + trash isolation across `trash_cleanup`, `expired_share_cleanup`, and `storage_tier_migrate` (atomic local→local copy + SHA-256 verification; safe skip stats on unsupported driver pairs). Session-only admin APIs (`RejectPAT()`).
  - **`pagenest-cli diff` & `pull`**: Pure Go stdlib recursive diff (`only_local`/`only_remote`/`modified`/`unchanged`) and incremental remote-to-local pull with `--dry-run`, `--delete`, `--ignore`, `--json`, SHA-256 skipping, and strict local containment/symlink traversal defense.
- **`v2.7.0` (Milestone 13) — Inline PDF/MD Highlights, Folder Presets & Structured Metadata Templates**:
  - **Zero Schema Change**: Reuses `reading_annotations.anchor_json` (`rects` normalized `[0,1]`, capped at 40; `prefix`/`suffix` capped at 120 runes) and public `metadata` keys (`ext:folder_*`, `ext:meta:*`), keeping schema on `milestone-11a`.
  - **PDF & Markdown Inline Highlighters**: Same-origin PDF.js overlay bridge + non-invasive Markdown absolute highlight overlay (preserving Lexical/MDXEditor nodes, code blocks, math, and wikilinks) with four-color (`sage`/`amber`/`sky`/`rose`) floating selection toolbar and bidirectional jump/pulse sync with `ReadingAnnotationsDrawer`.
  - **Folder Presets & Editorial Banners**: `DBFS.List` returns `parent.metadata` in a single round-trip; `PUT /api/ext/v1/folders/preferences` (strictly excluding trash and `/vault`, PAT `files:write` + `path_prefix` enforced) drives temporary per-folder default view/sort (restoring global defaults on leave) and optional Morandi 1px top banners.
  - **Asset Metadata Templates & Smart Views**: `PUT /api/ext/v1/files/metadata-template` (`^[a-z0-9_]{1,32}$`, value `<= 256`), Split Inspector **Structured Properties** card (`books` / `papers` / `projects` / `photos`), and Smart View `metadata_key` / `metadata_value` filtering with quick-pick chips and rule summary badges.
- **`v2.8.0` (Milestone 14) — PWA Offline Reading Pack, Custom Keybindings & Admin Config Snapshot**:
  - **Zero Schema Change**: Keeps database schema on `milestone-11a`.
  - **PWA Offline Reading Pack**: Upgrades `offlineReadingCache` (`CacheStorage` + `IndexedDB` manifest mirror) with context-menu toggles for MD/PDF/EPUB, reader toolbar badges, `/knowledge?tab=offline` management & batch-cache-all-starred progress bar, strict `/vault` exclusion, `.mjs` workbox precaching, restrained `OfflineStatusPill`, offline-first instant open, and pending LWW progress + annotation sync queues flushed automatically on reconnect.
  - **Custom Keybindings & `?` Cheatsheet**: Pure-TS `assets/src/util/keybindings.ts` managing 11 core workspace shortcuts (`Mod` cross-platform mapping, input/CodeMirror/Monaco guard, live recording, conflict detection blocking silent overwrite, localStorage persistence), wired into `CommandPalette`, `FileManager`, `SearchBar`, and `NavBarFrame`, plus `/settings?tab=preference#keybindings` and two-column `?` modal.
  - **Admin Config Snapshot & Health (`/admin/backup`)**: Session-only admin APIs (`RejectPAT()`): `GET /api/ext/v1/admin/snapshot/export` (format v1, automatic credential redaction, strict exclusion of passwords/sessions/PATs/vault, audited), `POST /api/ext/v1/admin/snapshot/diff` (`<= 5 MiB`, strictly read-only), and `GET /api/ext/v1/admin/snapshot/health` (dialect, schema revision, SQLite `PRAGMA integrity_check` / MySQL & PG probe, core table counts, storage policy summary).
- **`v2.9.0` (Milestone 15) — Photography EXIF Histogram, Split Side-by-Side Reader & Advanced Search Syntax**:
  - **Zero Schema Change**: Keeps database schema on `milestone-11a`.
  - **Photography EXIF Card & Pure-Canvas RGB Histogram**: Zero-dependency offscreen Canvas engine (`<= 320px` sampling) rendering 256-bin R/G/B and Rec.709 luminance overlay curves with channel toggles (`L/R/G/B`), shadow/highlight clipping ratios, and graceful CORS/SVG degradation; Lightbox (`I` shortcut) & Split Inspector structured camera/lens/exposure card; auto-hidden `GalleryView` Camera / Year / Focal quick-filter pills.
  - **Side-by-Side Split Reader**: Desktop-only (`>= md`) split mode inside `MarkdownViewer` and `PdfViewer` with draggable `30%–70%` persisted divider, companion picker (Folder / Starred / Recent / Backlinks / search), Markdown read/source-edit toggle (`⌘/Ctrl+S` save), and one-click `Notes - <name>.md` creation.
  - **Advanced `⌘K` & Full-Text Structured Search Syntax**: Symmetric Go & TS parsers supporting `ext:`, `in:`, `starred:` / `is:starred`, `size:`, `after:`, and `before:` (filter-only & mixed queries, transparent `parsed_filters`, strict anti-injection/vault/PAT `path_prefix` isolation), paired with removable colored chips and starter syntax suggestions inside `CommandPalette`.
- **`v3.0.0` (Milestone 16) — First-Screen Bundle Slimming, Portable Knowledge Export, Pinned Quick Access & E2E Smoke Suite**:
  - **Zero Schema Change**: Keeps database schema on `milestone-11a`.
  - **Chunk Splitting & Lazy Loading**: Stable vendor chunks (`vendor-react`, `vendor-mui`, `vendor-i18n`, exact package-name matching with `commonjsHelpers` pinned to `vendor-react`, zero circular warnings, single `/assets/index-<hash>.js` entry); per-route `React.lazy` pages + lazy viewers/dialogs (`Dialogs.tsx`, `GlobalDialogs.tsx`, `NavBarFrame.tsx`, `SplitReaderCompanion`, `PhotoHistogramCanvas`). Main entry reduced from `2,539.03 kB (773.96 kB gzip)` to `1,338.05 kB (413.36 kB gzip)` (**-47.3% raw / -46.6% gzip**).
  - **Portable Knowledge Vault Export (`.zip`)**: Streaming `POST /api/ext/v1/knowledge/export-vault` (session or PAT `files:read` + `path_prefix`; strictly excludes `/vault` & trash; capped at `1,000` files / `200 MiB` raw; `SanitizeZipEntryPath` traversal defense; audited) outputting Markdown tree + optional `Reading-Highlights/` YAML notes + `README-MOC.md` + `knowledge-graph.json`.
  - **Sidebar Pinned Quick Access**: Reuses `ext:pinned = "1"` public folder metadata (`GET /api/ext/v1/folders/pinned`, `POST/DELETE /api/ext/v1/folders/pin`), context menu & top-bar toggle, and quiet sidebar **Pinned** group hidden completely when empty.
  - **Permanent Zero-Dependency CDP Smoke Suite**: `scripts/e2e-smoke.mjs` using native Node `fetch`/`WebSocket` + local Chrome against isolated SQLite instances to verify build capabilities, routes, ZIP export integrity, dark mode, `390×844` mobile overflow, and zero uncaught errors.
- **`v3.1.0` (Milestone 17) — Storage Insights, Browser Batch Image Optimizer & Zero-Dependency Share QR Cards**:
  - **Zero Schema Change**: Keeps database schema on `milestone-11a`.
  - **Personal Storage Insights (`/storage-insights`)**: `GET /api/ext/v1/storage/insights` (owner-isolated, PAT `files:read` + `path_prefix` enforced, strictly excludes `/vault` and hides trash counts for restricted PATs) aggregating 6 categories, Top 20 largest files, Top 10 recursive folders, cold large files (>180 days, ≥5 MiB), and Recycle Bin estimates; rendered with zero-dependency native SVG donut chart & horizontal proportion bars, clickable sidebar capacity bar, and `⌘K` launcher.
  - **Browser-Side Batch Image Optimizer**: Pure Canvas / `createImageBitmap` queue dialog (`BatchImageOptimizeDialog.tsx`, lazy chunk) for `.png`/`.jpg`/`.jpeg`/`.webp`/`.bmp` supporting WebP/JPEG/PNG output, `0.50`–`0.98` quality slider, max dimension presets, safe `optimized/` subfolder default (or same-format confirmed overwrite), live compression previews, and one-click upload back to Drive with zero server CPU load.
  - **Zero-Dependency Share QR Code Cards**: Pure-TS ISO/IEC 18004 QR Code Model 2 encoder (`assets/src/util/qrCode.ts`, Byte mode, EC Level M, V1–V10, GF(256) RS, 8-mask penalty scoring) and lazy `ShareQrCardDialog.tsx` supporting Warm Paper / Slate Pine styles, extraction code / expiry toggles, vector SVG download, and Canvas PNG share card export.

---

## Milestone 1: Visual & High-Frequency UX Breakthrough

Milestone 1 focuses exclusively on the frontend (`assets/src/`) so PageNest immediately breaks away from Cloudreve's look and feel with zero backend schema risk.

### Workstream 1.1 — PageNest Editorial Design System
- **Entry points**: `assets/src/App.tsx` (`applyThemeWithOverrides`, `useGeneratedTheme`, `GlobalStyles`), `assets/src/main.tsx`, `assets/index.html`, `assets/src/brand.ts`.
- **Changes**:
  - Introduce a dedicated `assets/src/theme/pagenestTheme.ts` defining PageNest light (warm ivory `#F7F6F2` canvas, `#FFFFFF` cards, `#355848` forest green primary, `#EAF0EC` sage hover, `1px` warm borders) and dark (`#141816` / `#1C221F` slate-pine) tokens, typography scale (`tabular-nums` for sizes/dates/speeds), reduced border-radius discipline, and flat hairline surfaces.
  - Ensure default theme falls back cleanly to PageNest tokens when no custom site theme overrides are set, while still respecting user-saved custom palettes.
  - Refresh `NavBarFrame.tsx`, `TopAppBar.tsx`, `AppDrawer.tsx`, and `RadiusFrame.tsx` to eliminate generic MUI grey/elevation chrome.

### Workstream 1.2 — Purge Commercial Paywall Stubs (`ProDialog` / `ProChip`)
- **Targets**:
  - Delete `assets/src/component/Admin/Common/ProDialog.tsx`.
  - Remove `ProChip` and `pro?: boolean` interception from `assets/src/component/Pages/Setting/SettingForm.tsx`.
  - Clean all Admin upsell entries in `PageNavigation.tsx`, `Admin/Home/Home.tsx` (also remove upstream Cloudreve community/Pro promo links), `Admin/Settings/Settings.tsx`, `Admin/Settings/VAS/VAS.tsx`, `Admin/Settings/Event/Events.tsx`, `Admin/Settings/UserSession/{SSOSettings,UserSession}.tsx`, `Admin/Settings/SiteInformation/SiteInformation.tsx`, `Admin/Settings/Email/EmailTemplates.tsx`, `Admin/StoragePolicy/{StoragePolicySetting,SelectProvider}.tsx`, `Admin/FileSystem/CustomProps/{CustomPropsSetting,DraggableCustomPropsRow}.tsx`, `Admin/Group/EditGroup/{BasicInfoSection,FileManagementSection,ShareSection}.tsx`, `Admin/User/UserDialog/UserForm.tsx`, and `Admin/File/FileDialog/FileForm.tsx`.
  - **Preserve** all legitimate `/api/ext/v1/build` capability checks (`WeightedStoragePolicies.tsx`, `ImportFileDialog.tsx`, `api/extShare.ts`, `RestrictedShareAccess.tsx`, `MoreActionMenu.tsx`, `redux/thunks/file.ts`) and per-file/per-node `Boolset` checks.

### Workstream 1.3 — Global Command Palette (`⌘K` / `Ctrl+K`)
- **Entry points**: `assets/src/component/Frame/NavBarFrame.tsx`, `assets/src/component/Frame/NavBar/SearchBar.tsx`, `assets/src/component/FileManager/Search/SearchPopup.tsx`.
- **Changes**:
  - Mount a unified `CommandPalette` at `NavBarFrame` level bound globally to `Cmd/Ctrl+K` (plus `/` when not focused in inputs, remaining active even when files are selected).
  - Combine existing Fuse.js directory tree search, server quick/advanced search triggers, and keyboard-accessible quick actions (toggle theme, toggle inspector, new folder/file, navigate to Shares/Tasks/Settings/Admin).

### Workstream 1.4 — Split Inspector & `Space` Quick Look
- **Entry points**: `assets/src/component/FileManager/FileManager.tsx`, `assets/src/component/FileManager/Sidebar/Sidebar.tsx`, `assets/src/redux/fileManagerSlice.ts`, `assets/src/redux/thunks/file.ts`, `assets/src/redux/thunks/viewer.ts`.
- **Changes**:
  - Upgrade the right-hand `Sidebar` into a refined, resizable/collapsible **Split Inspector** displaying inline thumbnail/preview, file metadata/EXIF, tags, active share status, and version summary without opening blocking modals.
  - Add keyboard navigation (`ArrowUp`/`ArrowDown` or `j`/`k`) that updates the selected item & inspector target seamlessly, plus `Space` to open/dismiss Quick Look preview for the selected file.

### Workstream 1.5 — Floating Action Dock & Global Clipboard Paste Upload
- **Entry points**: `assets/src/component/Frame/NavBar/NavBarMainActions.tsx`, `assets/src/component/Frame/NavBar/FileSelectedActions.tsx`, `assets/src/component/Uploader/Uploader.tsx`, `assets/src/component/Uploader/PasteUploadDialog.tsx`.
- **Changes**:
  - Keep `SearchBar` stable in `TopAppBar` (stop swapping the top bar on selection); move multi-file selection actions into a clean bottom **Floating Action Dock** inside `FileManager`.
  - Add a guarded global `paste` listener in `Uploader.tsx` (respecting `uploadEnabled.current`, active editable inputs/textareas/contentEditable, open viewers/dialogs, and `!uploadFromClipboardDialogOpen`) that feeds pasted images or synthesized `.md`/`.txt` files directly into existing `addRawFiles(files)`.

### Workstream 1.6 — Bookshelf / Reading View Polish
- **Entry points**: `assets/src/component/FileManager/Explorer/Explorer.tsx`, `assets/src/component/Viewers/MarkdownEditor/MarkdownViewer.tsx`, `assets/src/component/Viewers/PdfViewer.tsx`, `assets/src/component/Viewers/EpubViewer/EpubViewer.tsx`.
- **Changes**:
  - Add a clean reading-oriented layout option and editorial reader typography/outline polish for Markdown, PDF, and EPUB files.
