# Changelog

All notable changes to **PageNest Drive** are documented in this file.

## [v1.0.0] - 2026-12-09

First public open-source release of **PageNest Drive** (Wave 1 complete), derived from Cloudreve 4.3.0 (GPL-3.0-only, `IsPro=false`).

### Highlights

- **Editorial UI & Workspace**
  - Warm-paper light theme (`#F7F6F2` / `#355848` forest green / `#EAF0EC` sage hover) and low-fatigue slate-pine dark theme with `1px` hairlines and `tabular-nums`.
  - Complete removal of commercial paywall stubs (`ProDialog`, `ProChip`).
  - Global `⌘K` / `Ctrl+K` Command Palette, bottom Floating Action Dock, global `Cmd/Ctrl+V` clipboard paste upload, resizable Right-Hand Split Inspector, `Space` Quick Look, `j`/`k`/Arrow navigation, and Bookshelf / editorial Markdown, PDF & EPUB readers.
- **Backend & Database Performance**
  - Additive composite indexes across `files`, `entities`, `metadata`, and `shares`, plus `entities.content_sha256` same-policy instant deduplication.
  - SQLite WAL split read/write pools and idempotent additive schema revisions (`app_schema_revision`) for SQLite and MariaDB 11.4+.
  - On-the-fly streaming ZIP archive downloads, L1 LRU + L2 Redis Pub/Sub invalidation cache, and priority job queue lanes.
- **Collaboration, Collection & Delivery**
  - **File Requests (Dropboxes)**: write-only `/collect/:token` upload links with expiry, password, extension/size/count limits, and submitter subfolder routing.
  - **Shared Spaces**: multi-member project spaces with `viewer` / `editor` / `manager` roles and strict subtree isolation.
  - **Share Delivery v2**: `default` / `gallery` / `reading` delivery modes, dynamic SVG tiled watermark, atomic burn-after-reading, access analytics, and download notifications.
  - **Event Webhooks**: HMAC-SHA256 signed outbound webhooks with SSRF protection, retries, and delivery diagnostics.
- **Search, Smart Views & Storage Hygiene**
  - Zero-dependency full-text search (SQLite FTS5 + MariaDB InnoDB `FULLTEXT` with CJK/substring fallback) with pure-Go Markdown, text, and PDF text-layer extractors and highlighted `⌘K` snippets.
  - Saved **Smart Views** pinned to the sidebar and **Duplicate Files Cleaner** (`/duplicates`) with smart keep-newest/oldest selection.
- **Identity, Security & Developer Automation**
  - **Native OIDC / OAuth2 SSO**: GitHub, Authentik, Authelia, Keycloak, and generic OIDC discovery with PKCE, state/nonce protection, and claim-to-group mapping.
  - **Structured Audit Logs**: searchable, CSV/JSON exportable security and lifecycle trail.
  - **Storage Scrub**: local storage dry-run & safe repair scanner for missing files, unreferenced orphans, and reference-count drift.
  - **Observability**: authenticated Prometheus `/metrics` endpoint and Admin Queue Dead-Letter & Retry console.
  - **Fine-Grained PATs & `pagenest-cli`**: SHA-256 hashed `pn_pat_...` tokens with permission scopes, strict `path_prefix` directory boundaries, anti-escalation controls, and a pure-stdlib CLI (`login`, `whoami`, `ls`, `mkdir`, `upload`, `download`, `sync`, `share`, `search`, `rm`).
- **Open-Source License Compliance**
  - Replaced upstream `react-leaflet` (Hippocratic-2.1) with native Leaflet (BSD-2-Clause), Apple `livephotoskit` (proprietary) with a native HTML5 `<video>` LivePhoto player, and test-only GPLv2 `redigomock` with an internal mock.
  - Added full `NOTICE` attribution and trademark disclosures.
