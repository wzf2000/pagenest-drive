<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/public/static/img/pagenest-drive/v2/wordmark-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="assets/public/static/img/pagenest-drive/v2/wordmark.png" />
  <img alt="PageNest Drive" src="assets/public/static/img/pagenest-drive/v2/wordmark.png" width="320" />
</picture>

### 自托管现代文件与知识工作台

基于 **Go** 与 **React** 打造的轻量级单二进制自托管云盘与阅读工作台 —— 融合极简编辑风视觉、键盘优先交互、零商业付费墙存根与企业级可观测/运维能力。

[![CI](https://github.com/wzf2000/pagenest-drive/actions/workflows/ci.yml/badge.svg)](https://github.com/wzf2000/pagenest-drive/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/wzf2000/pagenest-drive?color=355848)](https://github.com/wzf2000/pagenest-drive/releases)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-355848.svg)](LICENSE)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23+-00ADD8?logo=go&logoColor=white)](go.mod)
[![Docker GHCR](https://img.shields.io/badge/Docker-GHCR-2496ED?logo=docker&logoColor=white)](https://github.com/wzf2000/pagenest-drive/pkgs/container/pagenest-drive)

[English](README.md) · **简体中文** · [特色功能指南](docs/GUIDE_zh-CN.md) · [开发者 CLI 文档](docs/CLI.md) · [路线图](docs/ROADMAP.md) · [更新日志](CHANGELOG.md)

</div>

---

## 为什么选择 PageNest Drive？

**PageNest Drive** 基于 **Cloudreve 4.3.0** GPLv3 社区版（严格保持 `IsPro=false`）深度演进，将传统的文件列表网盘重构为克制、高效的**个人与小团队文件及知识工作台**：

- **零商业付费墙存根**：彻底清除 `ProDialog` / `ProChip` 等商业弹窗与置灰占位，所有已交付功能 100% 遵循 GPLv3 开源可用。
- **单 Go 二进制 + 内嵌前端**：无需额外搜索服务、无需 CGO —— SQLite FTS5 / MariaDB InnoDB `FULLTEXT`、流式 ZIP、原生 OIDC 与 Prometheus `/metrics` 全部内置于单一可执行文件。
- **编辑风美学与键盘流体验**：暖纸底（`#F7F6F2`）与森林绿（`#355848`）、1px 细线、`tabular-nums` 数字对齐、`⌘K` 全局命令面板、`Space` 空格快速预览与右侧 Split Inspector。

<p align="center">
  <img src="docs/screenshots/01-workspace-inspector.png" alt="PageNest Drive 编辑风工作台与分栏检视器" width="100%" />
</p>

| 全局 `⌘K` 全文检索与高亮摘要 | 低疲劳松岩暗色主题 |
| :---: | :---: |
| <img src="docs/screenshots/02-command-palette.png" alt="全局命令面板与全文检索" width="100%" /> | <img src="docs/screenshots/07-dark-theme-workspace.png" alt="暗色主题工作台" width="100%" /> |

<p align="center">
  <img src="docs/screenshots/11-folder-presets-highlights.png" alt="PageNest Drive 目录封面横幅、默认书架视图与结构化属性检视器" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/12-offline-shortcuts-snapshot.png" alt="PageNest Drive 离线阅读包、快捷键自定义与管理员配置快照" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/13-split-reader-histogram.png" alt="PageNest Drive 双文档分屏对照阅读、EXIF RGB 直方图与高级搜索语法" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/14-v3-knowledge-export.png" alt="PageNest Drive v3.0.0 便携知识库导出与侧栏已固定快捷入口" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/15-storage-insights-qr.png" alt="PageNest Drive v3.1.0 个人存储空间洞察、批量图片优化与分享二维码卡片" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/08-knowledge-hub-graph.png" alt="PageNest Drive 知识中枢与双链知识图谱" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/10-audio-player-lifecycle.png" alt="PageNest Drive 全局吸底播客播放器与数据生命周期治理" width="100%" />
</p>

<p align="center">
  <img src="docs/screenshots/09-share-review-comments.png" alt="PageNest Drive 分享交付审阅留言与客户选片模式" width="100%" />
</p>

---

## 核心特性一览

### 1. 编辑风工作台与阅读体验
| 能力 | 说明 |
| :--- | :--- |
| **PageNest 编辑风视觉体系** | 暖纸浅色（`#F7F6F2` / `#355848` / `#EAF0EC`）与低疲劳暗色松岩主题（`#141816`），克制的圆角与 1px 细线边框，体积/日期等元数据统一采用 `tabular-nums`。 |
| **全局 `⌘K` 命令面板** | 任意页面按下 `Cmd+K` / `Ctrl+K`（或 `/`）即可快速跳转目录、使用结构化语法胶囊（`ext:` / `in:` / `starred:` / `size:` / `after:` / `before:`）执行全文检索、直达 Smart Views / 共享空间或执行常用操作。 |
| **Split Inspector、EXIF 直方图与 `Space` 预览** | 可拖拽调节宽度的右侧检视面板，无弹窗查看预览图、专业摄影参数卡与纯 Canvas 256 级 RGB/亮度直方图（灯箱按 `I` 切换、画廊含 EXIF 自动浮现筛选胶囊）、SHA-256、活跃分享与历史版本。 |
| **底部悬浮操作栏与跨目录文件剪贴板** | 顶部搜索栏常驻不跳动，底部弹出紧凑多选胶囊；支持 `⌘C`/`⌘X`/`⌘V` 跨目录复制剪切（`FileClipboardPill`），并与全局真实图片/文件粘贴上传智能仲裁共存。 |
| **多列分栏视图（Miller Columns）** | 并排展开父子目录的列式浏览模式（`Layouts.columns`），支持 `1px` 分割线、列内即时筛选、四向键盘浏览（`↑/↓/←/→` 与 `j/k/h/l`）、Split Inspector 联动、跨列拖拽与移动端单列降级。 |
| **书架视图、双文档分屏与 Markdown 工作台** | 支持大纲提取、跨端阅读进度、**桌面端双文档分屏对照阅读**（左 PDF + 右 Markdown 笔记编辑与一键新建、`30%–70%` 拖拽调节）、**PDF/MD 划词四色原位荧光笔高亮**、贴图自动归档、`[[双链]]` 反链面板与版本 Diff。 |
| **目录视图预设与结构化资产模板** | 零新表支持为目录绑定默认视图/排序、可选莫兰迪 1px 编辑风顶部横幅与简介（离开回退全局默认），内置 **书库 / 科研论文 / 项目交付 / 摄影作品** 四套 `ext:meta:*` 结构化属性模板并与智能视图筛选联动。 |
| **知识中枢 `/knowledge` 与全站星标** | 零 Schema 变更汇总继续阅读/续播卡片、全站星标收藏（快捷键 `S` + 四视图徽记）、Readwise 风格跨文档批注流（四色/格式筛选 + 复制/下载/保存到网盘）以及纯 Canvas `[[双链]]` 知识图谱。 |
| **批量重命名与目录自动归档规则** | 内置批量重命名工具（正则、日期模板、序号递增、冲突检测），以及按扩展名/文件名模式在上传完成时零开销自动归档到 `{ext}` / `{YYYY}/{MM}` 子目录的规则引擎。 |

### 2. 协作、文件收集与分享交付
| 能力 | 说明 |
| :--- | :--- |
| **反向文件收集箱（File Requests）** | 生成只写 `/collect/:token` 收集链接，支持有效期、密码保护、扩展名/单文件体积/总份数限制、提交人备注及按提交人自动归档子目录。 |
| **共享空间与动态流（Shared Spaces）** | 面向项目与小团队的多成员空间，内置 `viewer`、`editor`、`manager` 三级角色、严格子树边界隔离及可筛选的**空间动态时间线**抽屉（`space_activities`）。 |
| **单文件讨论评论** | 右侧 Split Inspector「讨论」折叠区支持线程回复、未解决筛选、标记已解决/重新打开、图片归一化锚点与视频时间戳（`@ mm:ss`）一键秒跳播放，严格排除 `/vault` 保险箱条目。 |
| **分享交付页 v2 与审阅选片模式** | 支持**默认 / 画廊 / 阅读**模式、平铺 SVG **动态水印**、**阅后即焚**、**访问统计**，以及**默认关闭**的可选**审阅留言**（触发 `share.commented` Webhook）与**客户选片**（一键复制/导出 TXT、CSV）。 |
| **指定用户只读分享与收藏快捷方式** | 面向指定活跃用户的只读分享访问控制（`restricted_shares`），以及零实体配额占用的分享快捷入口（`saved_share_shortcuts`）。 |
| **签名事件 Webhooks** | 支持 HMAC-SHA256 签名校验、SSRF 防护、测试投递、自动重试与投递历史诊断面板。 |

### 3. 全文检索、内容去重与高性能核心
| 能力 | 说明 |
| :--- | :--- |
| **零外部依赖全文检索** | 基于可插拔 `SearchProvider`，原生支持 **SQLite FTS5** 与 **MariaDB/MySQL InnoDB `FULLTEXT`**（自动结合中文/短词子串匹配），内置纯 Go Markdown / 文本代码 / PDF 文本层提取器与 `⌘K` 高亮摘要。 |
| **智能视图（Smart Views）** | 将关键字、全文模式、扩展名、体积范围、最近修改天数与标签规则保存为动态视图，并置顶到侧边栏一键直达。 |
| **SHA-256 秒传与重复文件清理器** | 基于 `entities.content_sha256` 的同策略秒传去重，配套 `/duplicates` 清理器，支持「保留最新 / 保留最早」一键智能勾选与安全批量释放空间。 |
| **高吞吐后端与数据库优化** | 9 组核心复合索引、SQLite WAL 读写分离连接池、无临时落盘的流式 ZIP 打包下载、L1 LRU + Redis Pub/Sub 失效二级缓存、交互/后台优先级任务队列通道。 |

### 4. 身份认证、安全审计与开发者生态
| 能力 | 说明 |
| :--- | :--- |
| **原生 OIDC / OAuth2 单点登录** | 内置 GitHub、Authentik、Authelia、Keycloak 与通用 OIDC 自动发现，完整支持 PKCE、State/Nonce 防重放与用户组声明映射。 |
| **结构化审计日志与安全管控台** | 覆盖全链路的搜索/CSV/JSON 审计追踪，叠加 **在线会话与设备即时吊销**（`/settings` + `/admin/security`）及默认零噪音的外链 **防盗链与批量下载异常风控**（含 Dry-Run 规则测试器）。 |
| **存储一致性巡检（Storage Scrub）** | 支持 Dry-Run 只读预检与安全修复，精准发现物理文件缺失、未引用孤儿文件与引用计数漂移。 |
| **可观测性与队列死信台** | 鉴权保护的 Prometheus `/metrics` 接口（管理员会话或可轮换 Bearer Token），以及存储分布、L1 缓存/队列指标和失败任务重试台。 |
| **细粒度 PAT 与开源 `pagenest-cli`** | SHA-256 哈希落库的 `pn_pat_...` 令牌，支持细粒度 Scope、严格 `path_prefix` 目录沙箱与防提权保护；配套纯标准库 CLI（`login`、`ls`、`upload`、`download`、`sync`、`watch`、`share`、`search`、`rm`）。 |
| **零知识隐私保险箱（Vault）** | 浏览器原生 WebCrypto `AES-256-GCM` 端到端加密的 `/vault` 私密空间（文件名与 `PNV1` 分块文件密文、60 万次迭代 `PBKDF2-SHA256`、可下载 256-bit Recovery Key、仅内存驻留自动锁定密钥，并与检索/缩略图/分享/PAT/AI 严格隔离）。 |
| **内置新手引导与功能指南** | 首次登录自动展示 4 步交互式新手引导，内置可搜索的 `/guide` 功能速查页（快捷键表、可一键复制的模板示例与站内直达体验按钮）。 |

---

## 特色功能实战示例

> 完整分场景使用教程与零知识架构图见 **[`docs/GUIDE_zh-CN.md`](docs/GUIDE_zh-CN.md)**（也可登录网盘后直接访问 **`/guide`** 或按 `⌘K` 搜索「使用指南」互动体验）。

<details open>
<summary><b>1. 读书批注导出与 Markdown <code>[[双链]]</code></b> —— 把网盘里的文档与笔记串成知识库</summary>

<p align="center">
  <img src="docs/screenshots/03-markdown-reader-notes.png" alt="Markdown 阅读器与跨端批注抽屉" width="100%" />
</p>

```markdown
# 在任意 PDF / EPUB / Markdown 阅读器划线批注 → 一键导出 .notes.md：
---
title: "Distributed Systems — Reading Notes"
source_file: "Distributed Systems.pdf"
reading_progress: 75%
tags: [reading-notes, pagenest-drive]
---

## 1. [HIGHLIGHT] Page 7 · Consensus
> Safety holds even under asynchronous network partitions.

# 在 Markdown 正文编写双链（阅读模式点击直接跳转，右侧检视器自动展示反链）：
相关架构见 [[Storage Architecture]] · [发布检查清单](./deploy-checklist.md#verification)
```
</details>

<details>
<summary><b>2. 批量重命名与目录自动归档规则</b> —— 上传即自动分拣，告别杂乱目录</summary>

```text
# 多选文件 → 底部 Floating Action Dock → 批量重命名：
{YYYY}-{MM}-{DD}_report_{001}    →  2026-12-10_report_001.pdf
查找：\s+（正则）→ 替换为：-       →  Q4 Report.docx => Q4-Report.docx

# 文件夹菜单 → 自动归档规则（按目录显式启用，未启用零开销）：
*.pdf              →  Papers/{YYYY}/{MM}
*.png,*.jpg,*.webp →  Images/{YYYY}/{ext}
```
</details>

<details>
<summary><b>3. 零知识隐私保险箱（<code>/vault</code>）</b> —— 真正的浏览器端 AES-256-GCM 端到端加密</summary>

<p align="center">
  <img src="docs/screenshots/05-vault-zero-knowledge.png" alt="零知识隐私保险箱初始化与安全隔离架构" width="100%" />
</p>

- **纯客户端加解密**：文件名与 `1 MiB` 分块 `PNV1` 正文在浏览器端用 WebCrypto `AES-256-GCM` 加密后再上传，主密钥仅驻留内存并支持闲置自动锁定。
- **一次性 Recovery Key**：创建时生成 256-bit 恢复密钥供下载备份，忘密时可重设口令而无需重加密全部文件。
- **彻底防泄漏隔离**：严禁进入全文检索、缩略图/EXIF、公开分享、WebDAV、AI/OCR 与 PAT 通道。
</details>

<details>
<summary><b>4. 反向文件收集箱（<code>/file-requests</code>）与站内交互指南（<code>/guide</code>）</b></summary>

| 反向文件收集箱（只写投递链接） | 站内「使用指南与功能示例」（`/guide`） |
| :---: | :---: |
| <img src="docs/screenshots/04-file-requests.png" alt="反向文件收集箱管理台" width="100%" /> | <img src="docs/screenshots/06-feature-guide.png" alt="站内交互式功能指南" width="100%" /> |
</details>

<details>
<summary><b>5. 开发者 CLI 持续监听同步（<code>pagenest-cli watch</code>）</b> —— 纯 Go 标准库零依赖</summary>

```bash
pagenest-cli login --url https://pan.example.com --token pn_pat_xxxxxxxx_...
pagenest-cli watch ./notes /docs/notes --interval 2s --ignore ".git,.DS_Store,*.tmp"
```
</details>

---

## 系统架构概览

```mermaid
flowchart LR
    Browser["Web 前端 (React + Vite + MUI)"] --> Server["PageNest Drive (单 Go 二进制)"]
    CLI["pagenest-cli (PAT 鉴权)"] --> Server
    OIDC["OIDC / OAuth2 身份源"] -.-> Server
    Server --> DB[("SQLite WAL / MariaDB / PostgreSQL")]
    Server --> Cache[("L1 LRU + Redis Pub/Sub")]
    Server --> Storage[("本地 / S3 / OSS / COS / OBS / OneDrive / WebDAV")]
    Server --> Hooks["签名 Webhooks 与 Prometheus /metrics"]
```

---

## 快速开始

### 方式一：Docker Compose（推荐）

```bash
curl -O https://raw.githubusercontent.com/wzf2000/pagenest-drive/main/docker-compose.yml
# 生产部署前请先修改 docker-compose.yml 中的数据库密码
docker compose up -d
```

启动后访问 `http://localhost:5212`。多架构镜像（`linux/amd64`、`linux/arm64`）同步发布于 [GitHub Container Registry](https://github.com/wzf2000/pagenest-drive/pkgs/container/pagenest-drive)。

### 方式二：预编译单二进制直接运行

前往 [GitHub Releases](https://github.com/wzf2000/pagenest-drive/releases) 下载对应平台压缩包并解压启动：

```bash
tar -xzf pagenest-drive_v2.1.0_linux_amd64.tar.gz
./pagenest-drive
```

> 默认零配置自动初始化 SQLite（开启 WAL 读写分离与 FTS5 全文检索），监听 `:5212` 端口。

### 方式三：使用开发者 CLI（`pagenest-cli`）

在浏览器 **设置 → 访问令牌（Access Tokens）** 创建限定目录与权限的 PAT 后即可使用：

```bash
pagenest-cli login --url https://pan.example.com --token pn_pat_xxxxxxxx_...
pagenest-cli whoami
pagenest-cli sync ./notes /docs/notes --dry-run
pagenest-cli share /docs/notes/guide.md --mode reading --expires 7d
```

完整命令手册与 CI/CD 脚本示例见 [`docs/CLI.md`](docs/CLI.md)。

---

## 从源码构建

### 环境要求
- **Go** `1.23+`
- **Node.js** `20+` 与 **Yarn**（按 `assets/yarn.lock`）
- `zip`

### 编译前端并打包单二进制

```bash
# 1. 构建并打包内嵌前端静态资源（也可直接执行 .build/build-assets.sh 1.0.0）
cd assets
yarn install --frozen-lockfile
npm_package_name=pagenest-drive-frontend npm_package_version=1.0.0 yarn build
cd ..
zip -r - assets/build > application/statics/assets.zip

# 2. 编译 PageNest Drive 服务端
CGO_ENABLED=0 go build \
  -mod=readonly -trimpath -tags=ext_upload_keep_size \
  -ldflags="-s -w -buildid= -X github.com/wzf2000/pagenest-drive/application/constants.BackendVersion=1.0.0 -X github.com/wzf2000/pagenest-drive/application/constants.LastCommit=$(git rev-parse --short=7 HEAD)" \
  -o pagenest-drive .

# 3. 编译 pagenest-cli（纯 Go 标准库，可选）
CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o pagenest-cli ./cmd/pagenest-cli
```

---

## 路线图

- **Wave 1（`v1.0.0` — 已发布）**：编辑风 UI、`⌘K` 命令面板、Split Inspector 与 Quick Look、核心索引与 SHA-256 秒传、流式 ZIP 与 L1/L2 缓存、文件收集箱、Webhooks、全文检索与 Smart Views、重复文件清理、共享空间、分享交付页 v2、原生 OIDC SSO、审计日志、存储巡检、Prometheus `/metrics`、细粒度 PAT 与 `pagenest-cli`。
- **Wave 2（`v1.1.0` — 已发布）**：知识阅读工作台 2.0 —— 跨设备阅读进度同步、书签/高亮/批注结构化存储与一键导出 Frontmatter `.md` 读书笔记、纯 Go 扩展 DOCX/XLSX/PPTX/EPUB/ODT 全文索引、移动端底部 Tab 导航、沉浸式阅读器与 PWA 离线阅读缓存。
- **Wave 2（`v1.2.0` — 已发布）**：Markdown 贴图自动归档、`[[双链]]` 跳转与检视器反链面板、文本/Markdown 历史版本 Diff、批量重命名与目录自动归档规则、`pagenest-cli watch` 目录监听同步。
- **Wave 2（`v1.3.0` — 已发布）**：视频跨端断点续播与同目录字幕（`.srt`/`.vtt`/`.ass`）前端实时转 WebVTT 自动挂载、照片年月时间轴快速定位与原生 Leaflet 地图足迹聚合，以及默认完全关闭、前台零干扰的可选 OpenAI-Compatible 文档摘要/标签建议/单篇问答与扫描版 PDF OCR 钩子。
- **Wave 3（`v2.0.0` — 已发布）**：浏览器端零知识加密保险箱（`/vault` —— 原生 WebCrypto `AES-256-GCM` 双层信封加密、防篡改/防重排/防截断 `PNV1` 分块容器、可下载 256-bit Recovery Key、闲置自动锁定、`0600` 隔离 `.pnv` 密文落盘，并与服务端检索/缩略图/外链/PAT/AI 严格隔离）。详见 [`docs/ROADMAP.md`](docs/ROADMAP.md)。
- **Wave 3（`v2.3.0`）**：跨目录文件级剪贴板（`⌘C`/`⌘X`/`⌘V` + `FileClipboardPill` + 上传仲裁）、多列分栏视图（Miller Columns 与四向键盘浏览）、活跃会话即时吊销管理（`/settings` + `/admin/security`）以及外链防盗链与滑动窗口批量下载风控。详见 [`docs/ROADMAP.md`](docs/ROADMAP.md)。

---

## 许可证与致谢

- **PageNest Drive** 基于 [Cloudreve](https://github.com/cloudreve/Cloudreve) v4.3.0 派生，遵循 **GNU General Public License v3.0（`GPL-3.0-only`）** 协议，详见 [`LICENSE`](LICENSE) 与 [`NOTICE`](NOTICE)。
- `internal/sqlitecompat` 基于 `modernc.org/sqlite` v1.30.0 顶层驱动窄改，遵循 **BSD 3-Clause** 协议，详见 [`internal/sqlitecompat/LICENSE`](internal/sqlitecompat/LICENSE)。
- 本软件按“现状（AS IS）”提供，不附带任何明示或暗示担保；完整修改记录、第三方依赖许可与商标声明详见 [`NOTICE`](NOTICE)。
