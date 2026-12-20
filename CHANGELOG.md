# Changelog

All notable changes to **PageNest Drive** are documented in this file.

## [v3.1.0] - 2026-12-20

- **个人存储空间洞察页（`/storage-insights`，零数据库 Schema 变更）**：新增 `GET /api/ext/v1/storage/insights`（`service/ext/storage_insights.go`、`routers/controllers/ext_storage_insights.go`），严格执行当前用户隔离与 PAT `files:read` + `path_prefix` 边界校验，**严格排除零知识隐私保险箱 `/vault`**（路径受限 PAT 同时屏蔽回收站汇总防元数据泄露）；实时汇总账号配额与已用空间、文件/目录总数、6 大分类（`documents` / `photos` / `video` / `audio` / `archives` / `other`）体积与占比、Top 20 最大活跃文件、Top 10 最大递归目录排行、超过 180 天未更新大文件（默认 `>= 5 MiB`，最多返回 20 条）清单以及回收站空间估算；前端采用 `React.lazy` 路由懒加载（独立 chunk **20.01 kB / 5.34 kB gzip**）、**纯原生 SVG 环形分布图与水平比例条**（零重型图表库依赖、适配浅色暖纸/深色青松主题及 `390×844` 移动端），并接入侧栏导航、可点击容量卡片与 `⌘K` 命令面板。
- **浏览器端批量图片压缩与转格式（零服务端 CPU 压力）**：新增纯 TypeScript 逻辑模块（`imageOptimizerLogic.ts` + 单测）与懒加载弹窗 `BatchImageOptimizeDialog.tsx`（独立 chunk **13.40 kB / 4.55 kB gzip**）；工作台选中 `.png` / `.jpg` / `.jpeg` / `.webp` / `.bmp` 后在右键菜单与悬浮多选 Dock 展示「批量优化图片」（非图片、回收站、共享只读态与 `/vault` 自动隐藏）；基于 `createImageBitmap` + `HTMLCanvasElement.toBlob` 纯本地处理，支持目标格式（WebP 推荐 / JPEG / PNG）、画质滑块（`0.50`–`0.98`，PNG 自动置灰说明无损）、最大边长（原尺寸 / `2560` / `1920` / `1280`）及输出方式（「另存到 `optimized/` 子目录」安全默认 / 「仅同格式原地覆写 + 二次风险确认」），实时对比压缩前后体积与节省百分比，并一键上传回网盘刷新列表。
- **纯 TypeScript 零依赖分享二维码卡片（Share QR Code Card）**：新增零三方依赖 ISO/IEC 18004 二维码矩阵编码器（`assets/src/util/qrCode.ts` + 单测，Byte 模式、纠错等级 M、自动版本 1–10、GF(256) Reed-Solomon 纠错与块交错、8 掩码 4 惩罚规则优选、15 位 BCH 格式信息与 V7–V10 版本信息）及懒加载弹窗 `ShareQrCardDialog.tsx`（独立 chunk **16.18 kB / 6.24 kB gzip**）；在分享成功弹窗与「我的分享」卡片菜单新增「二维码卡片」，支持暖纸浅色 / 青松深色样式切换、提取码与有效期显示开关、下载矢量 SVG 与纯 Canvas 导出高清 PNG 分享卡。
- **保持首屏轻量、能力标识与文档补全**：主入口 `assets/build/assets/index-*.js` 保持在 **1,344.69 kB（415.41 kB gzip）**（延续 v3.0.0 拆包瘦身成果，新增功能全部按需懒加载）；在 `/api/ext/v1/build` 声明 `storage_insights`、`batch_image_optimizer`、`share_qr_card`；补齐四语 `application.json`（`storageInsights` / `imageOptimizer` / `shareQr` / `navbar` / `guide`）与 parity 单测；更新 `/guide`、`docs/GUIDE.md`、`docs/GUIDE_zh-CN.md`、`docs/ROADMAP.md`、`README.md`、`README_zh-CN.md`，并附实拍截图 `docs/screenshots/15-storage-insights-qr.png`。

## [v3.0.0] - 2026-12-20

- **前端首屏分包瘦身与 Core Web Vitals 架构优化（零数据库 Schema 变更）**：优化 `assets/vite.config.ts` 的 `manualChunks` 拆出稳定供应商分块（`vendor-react`、`vendor-mui`、`vendor-i18n`，严格包名匹配并将 `commonjsHelpers` 固定至 `vendor-react`，零 Rollup 循环依赖警告、经 `e2e-smoke.mjs` 验证零运行时 TDZ 异常），同时严格保留单一主入口 `/assets/index-<hash>.js` 兼容生产激活校验；将 `router/index.tsx` 中全部低频独立页面（`/knowledge`、`/media-map`、`/vault`、`/guide`、`/duplicates`、`/smart-views`、`/spaces`、`/spaces/:id`、`/tasks`、`/downloads`、`/shares`、`/file-requests`、`/connect`、`/settings`、`/profile/:id`、`/collect/:token`）脱离 `Pages.tsx` 聚合改为按路由 `React.lazy` + 骨架 `<Suspense>`，并将 `Dialogs.tsx`、`GlobalDialogs.tsx`、`NavBarFrame.tsx`、`MarkdownViewer.tsx`、`PdfViewer.tsx`、`MediaInfo.tsx` 中的重型阅读器与弹窗（`SplitReaderCompanion`、`PhotoHistogramCanvas`、`ShortcutsHelpDialog`、`FolderPresetDialog`、各类 Viewer 与批量对话框）按需懒加载。主入口 `assets/build/assets/index-*.js` 从 **2,539.03 kB（773.96 kB gzip）** 降至 **1,338.05 kB（413.36 kB gzip）**，体积压降 **47.3%（gzip 46.6%）**。
- **便携知识库一键流式导出（Portable Knowledge Vault `.zip` — 零锁定数据主权）**：新增 `POST /api/ext/v1/knowledge/export-vault`（`service/ext/knowledge_export.go`、`routers/controllers/ext_knowledge_export.go`），支持会话或含 `files:read` 权限及 `path_prefix` 边界校验的 PAT；严格排除零知识隐私保险箱 `/vault` 与回收站条目，内置安全上限（单次最多 `1,000` 个文件、总原始体积上限 `200 MiB`）与 `SanitizeZipEntryPath` 防 `..` 穿越/绝对路径清洗；使用 Go 标准库 `archive/zip` 直接流式输出 `pagenest-knowledge-vault-YYYY-MM-DD.zip`，支持 `all` / `starred` / `folder` 三种范围，可选打包 `Reading-Highlights/` YAML Frontmatter 批注笔记、根目录 `README-MOC.md` 知识库总览（统计摘要、星标清单、继续阅读、目录导航、孤立笔记提示）与 `knowledge-graph.json` 双链图谱拓扑，并写入 `knowledge.export_vault` 审计日志；`/knowledge` 顶栏新增「导出知识库 (.zip)」按钮与编辑风选项弹窗，采用 `fetch` Blob 流式触发浏览器下载。
- **侧栏「已固定」快捷入口（Pinned Quick Access — 零新表）**：复用目录公开元数据 `ext:pinned = "1"`（`SkipSoftDelete` 清理后写入防唯一键冲突），新增 `GET /api/ext/v1/folders/pinned`、`POST /api/ext/v1/folders/pin` 与 `DELETE /api/ext/v1/folders/pin`（严格校验所有权、目录类型、排除根目录/回收站/`/vault`，并执行 PAT `files:read`/`files:write` + `path_prefix` 边界校验）；在目录右键菜单与目录顶栏更多菜单新增「固定到快捷入口 / 取消固定」；侧栏仅在存在至少 1 个固定目录时展示克制的「已固定」折叠分组（未固定时完全隐藏、零噪音），支持一键跳转与悬停取消固定。
- **永久化零依赖 CDP 端到端冒烟回归套件（`scripts/e2e-smoke.mjs`）**：沉淀零外部 npm 依赖、仅使用 Node 原生 `fetch` / `WebSocket` 与本地 Chrome 的冒烟回归脚本，支持 `--bin`、`--port`、`--shots` 参数，一键隔离启动临时 SQLite 实例并验证 `/api/ext/v1/build` 能力标识、`/home` 侧栏固定分组、`/knowledge` 四标签与真实 `.zip` 导出流及防 `/vault` 泄漏、懒加载路由、深色模式与 `390×844` 移动端零横向溢出与零未捕获异常，输出结构化 JSON 摘要。
- **能力标识、四语词条与文档补全**：在 `/api/ext/v1/build` 声明 `portable_knowledge_export`、`pinned_quick_access` 与 `optimized_chunk_splitting`；补齐 `en-US` / `zh-CN` / `zh-TW` / `ja-JP` 四语 `application.json`（`knowledgeExport` / `pinnedFolders` / `guide`）与 parity 单测；更新 `/guide`、`docs/GUIDE.md`、`docs/GUIDE_zh-CN.md`、`docs/ROADMAP.md`、`README.md` 与 `README_zh-CN.md`，并附实拍截图 `docs/screenshots/14-v3-knowledge-export.png`。

## [v2.9.0] - 2026-12-20

- **专业摄影 EXIF 参数卡、纯 Canvas RGB 直方图与画廊器材筛选（零数据库 Schema 变更）**：新增零三方依赖的纯前端直方图计算引擎（`histogramLogic.ts` + `PhotoHistogramCanvas.tsx`），将图片缩放至最长边 `<= 320px` 离屏采样并绘制 Retina 256 级 R/G/B 与 Rec.709 亮度叠层直方图，支持悬停/点击切换 `L/R/G/B` 通道开关、暗部/高光裁切占比提示与均值亮度（`μ`）；严格跳过 `.svg`/非光栅格式并静默捕获跨域 `SecurityError` 优雅隐藏零报错；在灯箱（支持按 `I` 键切换信息抽屉）与 Split Inspector 升级专业摄影参数卡（相机机身/镜头去重拼接、焦距/光圈/快门/ISO 四格等宽表格数值、拍摄时间、分辨率与曝光补偿）；`GalleryView` 在当前目录存在 EXIF 元数据时自动出现克制的「相机 / 年份 / 焦段」筛选胶囊与命中计数（无 EXIF 时零噪音隐藏）。
- **双文档并排分屏对照阅读（Side-by-Side Split Reader）**：在桌面端（`>= md`）`MarkdownViewer` 与 `PdfViewer` 阅读对话框顶栏新增「分屏对照」开关（移动端优雅隐藏），开启后对话框自动扩展至宽屏左右双栏并支持拖拽 6px 分割条在 `30%–70%` 区间持久化调节比例（拖拽时启用全屏透明遮罩防止 PDF `<iframe>` 吞没指针事件）；右栏对照伴侣面板（`SplitReaderCompanion`）支持从「当前目录 / 星标文档 / 最近阅读 / 双链反链」及远程全文检索中切换 Markdown / PDF / 纯文本文档，支持 Markdown 阅读态与轻量源码编辑态切换（`⌘/Ctrl+S` 保存回网盘），并提供「一键新建读书笔记」在同目录创建 `Notes - <原文件名>.md` 立即进入编辑。
- **`⌘K` 与全文检索高级结构化语法（前后端联动）**：新增对称的 Go（`service/ext/search_syntax.go`）与 TypeScript（`searchSyntax.ts`）结构化查询解析器，支持自由混排与纯条件检索 `ext:pdf,md`、`in:/Research`、`starred:true` / `is:starred`、`size:>10mb` / `size:<500kb`、`after:2026-01-01` / `before:2026-12`（严格防注入、过滤 `..` 穿越与 `/vault` 路径，并始终受用户隔离与 PAT `path_prefix` 双重约束）；扩展 `pkg/search` 在 SQL 层前置应用扩展名/目录/星标/大小/日期过滤并返回透明的 `parsed_filters`；`⌘K` 命令面板实时将语法解析为可点击 `×` 删除的彩色筛选胶囊，并在空输入时展示一行快捷语法提示胶囊。
- **能力标识、四语词条与文档补全**：在 `/api/ext/v1/build` 声明 `photo_exif_histogram`、`split_side_by_side_reader` 与 `advanced_search_syntax`；补齐 `en-US` / `zh-CN` / `zh-TW` / `ja-JP` 四语 `application.json`（`photoPro` / `splitReader` / `searchSyntax` / `guide`）与 parity 单测；更新 `/guide`、`docs/GUIDE.md`、`docs/GUIDE_zh-CN.md`、`docs/ROADMAP.md`、`README.md` 与 `README_zh-CN.md`，并附实拍截图 `docs/screenshots/13-split-reader-histogram.png`。

## [v2.8.0] - 2026-12-20

- **PWA 离线阅读包（Offline Reading Pack，零数据库 Schema 变更）**：基于浏览器 `CacheStorage` + `IndexedDB` 清单索引（自动兼容镜像回退至 `localStorage`）升级 `offlineReadingCache.ts`，支持在文件右键菜单（仅限 Markdown / PDF / EPUB）、阅读器顶栏离线徽标与 `/knowledge?tab=offline` 批量缓存全部星标文档（带实时进度条、体积估算、浏览器配额占比、单条移除与一键清空）；严格禁止缓存零知识隐私保险箱（`/vault`）内容；`vite-plugin-pwa` 增补 `.mjs` 静态资源预缓存并排除 `/vault` 路径；顶栏新增克制的离线状态胶囊（`OfflineStatusPill`），离线打开已缓存文档直接从本地秒开，断网产生的阅读进度（LWW）与批注/高亮自动写入待同步队列并在恢复网络后自动冲洗同步。
- **全局快捷键自定义与 `?` 速查浮层**：新增纯 TypeScript 统一快捷键解析、冲突检测与持久化引擎（`assets/src/util/keybindings.ts`），覆盖命令面板（`Mod+K`）、打开知识中枢（`Alt+K`）、快速预览（`Space`）、星标（`S`）、复制/剪切/粘贴（`Mod+C`/`X`/`V`）、重命名（`F2`）、新建目录（`Shift+N`）、切换检视器（`I`）与快捷键速查（`Shift+/` 即 `?`），自动适配 macOS（`⌘`/`⌥`）与 Windows/Linux（`Ctrl`/`Alt`）并在 `input` / `textarea` / `contenteditable` / CodeMirror / Monaco 输入态自动屏蔽；`/settings?tab=preference#keybindings` 新增可录制、防冲突覆盖、支持单条与全部重置的快捷键卡片，工作台任意非输入态按 `?` 弹出极简编辑风两栏速查模态框。
- **管理员一键配置快照与健康体检（`/admin/backup`）**：新增仅限管理员会话（严禁 PAT、零新表）的三枚接口——`GET /api/ext/v1/admin/snapshot/export`（导出格式 `v1` 的脱敏 JSON 配置快照，涵盖站点非敏感设置、存储策略结构、用户组配额、智能视图、归档规则、生命周期策略、Webhook 与风控配置，敏感凭据字段自动标记 `redacted: true`，严格排除密码哈希、活跃会话、PAT 令牌与零知识隐私保险箱，并记录 `admin.snapshot_exported` 审计日志）、`POST /api/ext/v1/admin/snapshot/diff`（校验 `<= 5 MiB` 与格式合法性，只读返回新增/变更/移除项字段级差异）与 `GET /api/ext/v1/admin/snapshot/health`（返回数据库方言、Schema 修订版本 `milestone-11a`、SQLite `PRAGMA integrity_check` / MariaDB & PostgreSQL 版本探测、核心业务表统计及存储策略容量汇总）；配套上线编辑风 `/admin/backup` 管理页。
- **能力标识、四语词条与文档补全**：在 `/api/ext/v1/build` 声明 `offline_reading_pack`、`custom_keybindings` 与 `admin_config_snapshot`；补齐 `en-US` / `zh-CN` / `zh-TW` / `ja-JP` 四语 `application.json` 与 `dashboard.json` 词条及 parity 单测；更新 `/guide`、`docs/GUIDE.md`、`docs/GUIDE_zh-CN.md`、`docs/ROADMAP.md`、`README.md` 与 `README_zh-CN.md`，并附实拍截图 `docs/screenshots/12-offline-shortcuts-snapshot.png`。

## [v2.7.0] - 2026-12-20

- **PDF 与 Markdown 划词荧光笔原位高亮（零数据库 Schema 变更）**：复用 `reading_annotations` 表与现有 `/api/ext/v1/reading/annotations` API，扩展 `anchor` JSON 兼容并校验归一化矩形数组 `rects`（`[0, 1]` 区间、单条上限 40 个）与 `prefix` / `suffix` 上下文（上限 120 字符），完全向后兼容历史无 `rects` 批注；`PdfViewer` 基于同源安全桥接在 PDF.js 文本层划词弹出四色（`sage` / `amber` / `sky` / `rose`）浮动工具条（一键高亮 / 高亮并写批注 / 复制引用），并按归一化百分比叠加透明混合荧光笔层（缩放、翻页与深浅主题精准贴合）；`MarkdownViewer` 在阅读模式提供同款浮动工具条与**零 DOM 侵入的绝对定位高亮叠加层**（避免影响 Lexical/MDXEditor 节点、代码块、数学公式与双链，随 `ResizeObserver` 自适应，并在只读态隐藏代码块编辑工具条与保存按钮），支持页面高亮与右侧 `ReadingAnnotationsDrawer` 双向点击定位与脉冲提示。
- **目录偏好记忆与编辑风封面横幅（零数据库 Schema 变更）**：修复 `DBFS.List` 提前注入 `LoadFilePublicMetadata` 使 `ListDirectory` 与 `FileInfo` 自动带出 `ext:folder_*` 公开键（零额外往返）；新增 `PUT /api/ext/v1/folders/preferences`（严格校验所有权、PAT `files:write` + `path_prefix` 边界，严禁用于回收站与零知识保险箱 `/vault`），支持按目录持久化默认视图（`grid` / `list` / `gallery` / `bookshelf` / `columns`）、默认排序/方向、低饱和莫兰迪顶部封面横幅（`sage` / `sand` / `slate` / `terracotta`）与目录简介；进入目录自动临时应用预设且不永久覆盖全局默认，离开平滑回退。
- **结构化资产元数据模板与智能视图联动**：新增 `PUT /api/ext/v1/files/metadata-template`（白名单正则 `^[a-z0-9_]{1,32}$`、值长 `<= 256` 字符、`SkipSoftDelete` 清理后写入防唯一键冲突），内置 **书库（Books）**、**科研论文（Papers）**、**项目交付（Projects）** 与 **摄影作品（Photos）** 四套模板；Split Inspector 新增「结构化属性」卡片（绑定模板或已有属性时自动展开编辑表单，未绑定时克制折叠）；扩展 `/smart-views` 支持可选 `metadata_key` + `metadata_value` 与 `metadata` 映射筛选，在新建/编辑弹窗提供快捷模板属性标签并在视图标题下方展示属性筛选规则胶囊。
- **能力标识、四语词条与文档补全**：在 `/api/ext/v1/build` 声明 `pdf_inline_highlights`、`folder_view_presets` 与 `metadata_templates`；补齐 `en-US` / `zh-CN` / `zh-TW` / `ja-JP` 四语 `application.json`（`highlight` / `folderPreset` / `metaTemplate` / `guide`）与 parity 单测；更新 `/guide`、`docs/GUIDE.md`、`docs/GUIDE_zh-CN.md`、`docs/ROADMAP.md`、`README.md` 与 `README_zh-CN.md`，并附实拍截图 `docs/screenshots/11-folder-presets-highlights.png`。

## [v2.6.0] - 2026-12-19

- **全局持久化吸底迷你音频/播客播放器**：扩展 `reading_progress` 支持 `kind: "audio"`（零新表、复用 `/api/ext/v1/reading/progress`），实现跨设备 LWW 断点续听、超过 95% 自动从头播放、播放节流同步与 `/knowledge`「继续阅读与观看」音频续听卡片；将 `MusicPlayer` 提升至全局布局层 `NavBarFrame` 实现切换目录/跳转页面不中断播放，纯 HTML5 `<audio>` + TypeScript 支持同目录自动入队、列表/单曲/随机循环、同名 `.lrc` 同步歌词面板（高亮 + 点击跳转）、`0.75×–2.0×` 倍速记忆、`±15s` 快进退（`Alt+←`/`Alt+→`）与睡眠定时关闭（关闭 / 15 / 30 / 60 分钟 / 播完本曲倒计时）；移动端 `< sm` 自动抬升在底部导航栏上方，零遮挡。
- **管理员数据生命周期与存储自动治理引擎（`/admin/lifecycle`）**：增量演进数据库 Schema 至 `milestone-11a`（SQLite / MariaDB InnoDB `utf8mb4_unicode_ci` / PostgreSQL 兼容），新增 `lifecycle_policies` 与 `lifecycle_runs` 表；支持 `trash_cleanup`（仅命中含 `sys:restore_uri` 的回收站条目）、`expired_share_cleanup`（已过期或剩余可用次数耗尽的分享）与 `storage_tier_migrate`（本地→本地原子复制 + SHA-256 校验与引用计数安全切换；严格排除 `/vault` 与回收站；非本地策略对给出清晰跳过原因统计且绝不破坏源数据）；默认零自动任务运行，全部规则均支持只读 Dry-Run 预览与审计日志（`audit_logs`）；提供仅限管理员会话（严禁 PAT）的 `/api/ext/v1/admin/lifecycle/*` 接口与编辑风管理控制台（KPI 卡片、策略 CRUD、Dry-Run 预览弹窗、执行历史桌面表格 + 移动端卡片）。
- **`pagenest-cli` 增量拉取与差异对比（`diff` & `pull`）**：纯 Go 标准库扩展 `pkg/cli/diff_pull.go` 与 `cmd/pagenest-cli/`，新增 `pagenest-cli diff <local_dir> <remote_path>`（输出 `only_local`、`only_remote`、`modified`、`unchanged` 四类差异）与 `pagenest-cli pull <remote_path> <local_dir>`（增量下载、SHA-256 跳过未变更文件、支持 `--dry-run`、`--delete`、`--ignore`、`--json` 与严格本地路径边界/符号链接穿越防御）；`CLIDownload` 补充 `X-Content-SHA256` 响应头。
- **能力标识、四语词条与文档补全**：在 `/api/ext/v1/build` 声明 `persistent_audio_player`、`lifecycle_engine` 与 `cli_pull_diff`；补齐 `en-US` / `zh-CN` / `zh-TW` / `ja-JP` 四语 `application.json`、`dashboard.json` 与 parity 单测；更新 `/guide`、`docs/GUIDE.md`、`docs/GUIDE_zh-CN.md`、`docs/CLI.md`、`docs/ROADMAP.md`、`README.md` 与 `README_zh-CN.md`，并附实拍截图 `docs/screenshots/10-audio-player-lifecycle.png`。

## [v2.5.0] - 2026-12-19

- **数据库增量 Schema `milestone-10a`（SQLite / MariaDB / PostgreSQL 兼容）**：新增 `file_comments`（线程评论、视频时间戳/图片归一化锚点、解决态、软删与访客署名）、`space_activities`（空间协作动态流）与 `share_picks`（分享选片幂等记录），兼容生产 `RequireExistingSchema=true` 无停机升级，并严格排除零知识隐私保险箱（`/vault`）。
- **单文件讨论评论与视频时间戳跳转**：新增 `GET/POST /api/ext/v1/files/:id/comments`、`PATCH /api/ext/v1/files/:id/comments/:comment_id/resolve` 与 `DELETE /api/ext/v1/files/:id/comments/:comment_id`（严格校验文件所有权/空间成员权限与 PAT `files:read`/`files:write` + `path_prefix` 边界）；Split Inspector 新增「讨论」折叠区，支持线程回复、已解决筛选与点击 `@ mm:ss` 时间戳跳转/捕获当前视频播放位置。
- **共享空间动态时间线**：新增 `GET /api/ext/v1/spaces/:id/activities`（仅空间成员可访，支持按事件类型筛选与分页），在空间上传、建目录、重命名、删除、成员变更、空间设置修改与文件评论后安全追加记录（失败绝不阻塞主业务）；`/spaces/:id` 新增「动态」抽屉/面板。
- **分享交付 v2 审阅模式与客户选片**：分享交付设置扩展 `allow_review_comments` 与 `allow_picks`（**默认全关、界面零噪音**）；公开端提供受口令与 IP/分享限流保护的 `GET /api/ext/v1/shares/:id/review`、`POST /api/ext/v1/shares/:id/comments`（触发 `share.commented` Webhook）与 `POST/DELETE /api/ext/v1/shares/:id/picks`；主人端提供 `GET /api/ext/v1/shares/:id/picks/summary`（JSON / TXT / 防公式注入 CSV）并在「我的分享」接入「查看客户选片」弹窗与一键复制/导出；在 `/api/ext/v1/build` 声明 `file_comments`、`space_activities` 与 `share_review_mode` 能力标识，补齐四语词条、`/guide` 与双语文档。

## [v2.4.0] - 2026-12-19

- **全站星标收藏（Starred Files）**：复用 `metadata` 表（`ext:starred = "1"`, `is_public = true`，零数据库 Schema 变更），新增 `POST /api/ext/v1/files/star`、`DELETE /api/ext/v1/files/star` 与 `GET /api/ext/v1/files/starred`（严格校验文件所有权、回收站过滤与 PAT `files:read` / `files:write` + `path_prefix` 权限边界）；在工作台网格、列表、书架与分栏（Miller Columns）四大视图展示精致金色星标徽章，并接入右键菜单、多选悬浮 Dock、Split Inspector 标题栏星标切换与快捷键 `S` + `⌘K` 命令面板入口。
- **跨文件阅读进度与全局批注摘录流（Annotations Stream）**：新增 `GET /api/ext/v1/reading/recent`、`GET /api/ext/v1/reading/annotations/all` 与 `POST /api/ext/v1/reading/annotations/export`（支持按类型/颜色/文档格式/关键词多维筛选，一键复制、下载或直接保存为带 YAML Frontmatter 的归档 Markdown 笔记到网盘目录），自动过滤孤立/回收站文件。
- **零重型依赖的双链知识图谱（Wikilink Knowledge Graph）**：后端新增 `GET /api/ext/v1/docs/graph`（复用 `search_documents` 索引解析 `[[wikilink]]` 与相对 `.md` 链接，返回节点、有向边、目录簇与统计指标，支持高连接度优先上限截断防过载）；前端新增纯原生 HTML5 Canvas 确定性力导向图谱（零 `d3`/`cytoscape` 依赖），支持目录着色、拖拽节点/画布、滚轮缩放到光标、搜索高亮、隐藏孤立节点开关、节点胶囊标签背景防叠字与点击节点展开入链/出链双栏详情面板。
- **知识中枢工作台（`/knowledge`）与文档补全**：在左侧导航与 `⌘K` 命令面板新增「知识中枢」三标签聚合页（继续阅读与星标 / 批注摘录流 / 双链知识图谱），在 `/api/ext/v1/build` 声明 `knowledge_hub`、`file_stars` 与 `docs_graph` 能力标识，同步补全中/繁/英/日四语词条、`/guide` 指南、双语文档与实拍图谱截图 `docs/screenshots/08-knowledge-hub-graph.png`。

## [v2.3.0] - 2026-12-11

- **文件级剪贴板（`⌘C`/`⌘X`/`⌘V` 跨目录复制移动）**：在工作台全面接入文件剪贴板快捷键、底部状态胶囊（`FileClipboardPill`）、右键/空白区菜单、悬浮多选 Dock 与 `⌘K` 命令面板入口，并对所有视图中的剪切条目提供半透明虚线提示；严格仲裁系统剪贴板与网盘剪贴板（系统剪贴板含真实图片/文件时优先上传，否则执行网盘跨目录复制/移动），内置自目录/子目录防循环与只读/回收站保护。
- **多列分栏视图（Miller Columns）**：在视图切换器新增「分栏视图」（`Layouts.columns`），支持按路径多级横向展开与 URL 同步、`1px` 细线分割与平滑滚屏、`ResizeObserver` 联动右侧 Split Inspector 与 `Space` 快速预览、列内即时筛选与分页加载、`↑/↓/←/→`（`j/k/h/l`）四向键盘导航、跨列拖拽以及移动端 `< sm` 单列 + 面包屑降级。
- **活跃会话即时吊销与在线设备管理**：同步在 `AccessToken` 与 `RefreshToken` 写入 `RootTokenID`（平滑兼容旧无字段令牌）并在鉴权中间件实时校验吊销列表实现**秒级踢下线**；增量演进数据库 Schema 至 `milestone-9a` 新增 `user_sessions` 表（SQLite / MariaDB / PostgreSQL 兼容，含 `uap-go` 设备解析与 5 分钟节流活跃时间更新）；新增严格禁止 PAT 的 `/api/ext/v1/sessions` 与 `/api/ext/v1/admin/sessions` 全套接口，并在 `/settings`「密码和安全」上线「活跃会话与在线设备」卡片。
- **外链防盗链（Referer / UA）与异常批量下载风控**：新增默认关闭、零噪音的 `pkg/security/riskcontrol` 引擎（配置持久化在 `settings` 表），覆盖公开直链 `/f/:id/:name` 与公开分享下载/预览，支持精确/通配符域名白黑名单、允许空 Referer 开关、UA 黑名单与基于滑动时间窗的异常批量下载检测（支持 `alert_only` 冷却去重审计告警 + `security.download_anomaly` Webhook 与 `throttle` HTTP `429` 限流模式）；管理后台新增 `/admin/security`「安全与风控」双页签控制台（含规则实时 Dry-Run 测试器），并在 `/api/ext/v1/build` 声明 `file_clipboard`、`miller_columns`、`session_management` 与 `anti_hotlink_risk_control` 能力标识，同步补全四语词条、`/guide` 与双语文档。

## [v2.2.1] - 2026-12-10

- **根因级布局边距与深色主题基线补强**：在 `PageContainer` 内置共享水平边距 token（`PAGE_CONTAINER_PADDING_X`，自动避免与 `<Container>` 叠加双边距）；在 `pagenestTheme` 补充全局 `colorScheme: mode`（修复深色模式下原生日期选择器图标不可见）与 `MuiToggleButton` 浅/深色选中对比度。
- **工作台、Split Inspector、列表视图与深色阅读器精修**：将 Split Inspector 实体存储表格改写为紧凑两行式卡片列表（彻底消除 `320px` 侧栏横向溢出）；优化移动端 `390×844` 列表视图列宽与表头排序按钮占位（避免表头被截断为单字）；统一消除文件小图标、侧栏标题与阅读器标题栏上的分享角标叠压；为深色模式 Markdown 阅读器内的 CodeMirror 代码块补齐 slate-pine 深色样式，并调轻桌面端批注抽屉遮罩以保持文章亮度。
- **地图足迹、共享空间与管理台细节打磨**：为 `MediaMapPage` 补齐 Leaflet 深色缩放控件与版权栏样式、修正跨太平洋经度居中与选中聚落视图重算并移除冗余按钮；提升深色模式下共享空间自定义主题色角色 Chip 文本对比度；优化 `StorageScrubPage` 移动端滚动标签与 `ObservabilityPage` 移动端 `2×2` KPI 卡片等高对齐，并同步刷新 3 张 Retina 文档截图（`01` / `03` / `07`）。

## [v2.2.0] - 2026-12-10

- **全站全页面浏览器实拍驱动的布局与边距统一**：修复 `PageContainer` 合并 `props.sx` 行为，为 `/smart-views`、`/duplicates` 与 `/media-map` 统一接入 `<Container maxWidth="xl">`，彻底消除标题与左侧卡片紧贴外框边缘的问题；同步优化 `SmartViewsPage` 左栏宽度与长名称防重叠、清理 `MediaMapPage` 重复按钮并修正地图高度防圆角裁切。
- **移动端（`390×844`）全站响应式排版与表格卡片化**：重构 `PageHeader` 为响应式换行布局（根治窄屏单字竖排与按钮挤压），为智能视图、重复文件清理、WebDAV 设备管理、共享空间详情、审计日志、OIDC、监控与死信队列、存储巡检及 Webhook 页面补齐移动端卡片视图或自适应列布局；优化书架视图、列表视图、公开收集页（去除重复标题）与新手引导弹窗的窄屏呈现。
- **深浅模式对比度、重影修复与管理台精修**：修复深色模式下字母用户头像黑字紫底对比度不足（显式使用 `getContrastText`）；修复网格与书架文件卡片中分享角标与文件类型图标重叠；修正管理后台审计日志「筛选」按钮竖排裁切、Webhook 列表 URL 断行、存储巡检表头留白与移动端多标签截断、管理首页底部卡片比例失衡与版本文字对比度。
- **阅读器批注抽屉实际请求修复与四语 i18n 键名补齐**：修复 `ReadingAnnotationsDrawer` 未经 Redux `dispatch` 调用导致书签/高亮/批注增删改查与导出请求未发出的问题，桌面端展开批注抽屉时自动为阅读器对话框预留右侧空间避免遮挡正文，并同步更新 `docs/screenshots/03-markdown-reader-notes.png`；补齐并修正中/繁/英/日四语 `common.json` 与 `application.json` 中 `back`、`fileManager.updatedAt`、`fileManager.create` 等错位/缺失词条。

## [v2.1.2] - 2026-12-10

- **修复版本升级后浏览器 `localStorage` 国际化词条缓存过期失效问题**：在 Vite 构建阶段基于 `assets/public/locales/**/*.json` 内容自动生成确定性 `__LOCALE_HASH__`，并同时注入 `i18next-localstorage-backend` 的 `defaultVersion` 与 HTTP 请求查询参数 `?v=<hash>`，同时在初始化时自动清理历史未带版本号的 `pagenest_2_i18next_*` / `i18next_res_*` 旧缓存键，彻底避免老访客升级后 7 天内界面出现原始 i18n key（如 `navbar.*`、`guide.*`）。

## [v2.1.1] - 2026-12-10

- **仓库文档实拍界面截图与图文教程补全**：基于隔离脱敏的演示数据实拍 7 张 Retina（`1440×900 @2x`）界面截图（`docs/screenshots/01..07.png`），涵盖暖纸工作台与分栏检视器、`⌘K` 全文检索命令面板、Markdown 阅读器与批注抽屉、文件收集箱、零知识隐私保险箱、`/guide` 功能指南与低疲劳深色主题，并全部嵌入 `README.md`、`README_zh-CN.md`、`docs/GUIDE.md` 与 `docs/GUIDE_zh-CN.md`。
- **修复阅读器批注抽屉层级遮挡（z-index）**：修复 `ReadingAnnotationsDrawer` 嵌套在阅读器模态对话框内时因 MUI `<Drawer>` 默认层级（`1200`）低于 `<Dialog>`（`1300`）而被遮罩覆盖的问题，确保 Markdown / PDF / EPUB 阅读器的书签与批注抽屉始终清晰置顶。

## [v2.1.0] - 2026-12-10

- **站内交互式新手引导（Onboarding Tour）**：首次登录自动展示 4 步编辑风引导弹窗（覆盖键盘流工作台、跨端阅读批注与双链写作、收集箱与交付页、零知识隐私保险箱与 CLI），按用户 ID 持久化已读状态，绝不打扰管理后台、公开分享与收集箱页面，并支持随时重播。
- **站内「使用指南与功能示例」页（`/guide`）**：在侧边栏与 `⌘K` 全局命令面板新增直达入口，内置 6 项核心快捷键速查卡片、7 大特色场景分步教程、可一键复制的实用模板/命令代码片段（Frontmatter 读书笔记、双链语法、批量重命名与自动归档模板、字幕匹配、水印变量、`pagenest-cli watch`），以及一键直达对应功能页的体验按钮；同步补全中/繁/英/日四语 104 项词条与单测。
- **仓库双语特色功能教程与 README 实战展示**：新增完整双语手册 `docs/GUIDE_zh-CN.md` 与 `docs/GUIDE.md`（含零知识保险箱加密架构 Mermaid 图、场景实战表与安全边界说明），并在 `README.md` 与 `README_zh-CN.md` 增加折叠式实战示例展示区。

## [v2.0.0] - 2026-12-10

- **浏览器端零知识加密引擎（WebCrypto `AES-256-GCM`）与 `PNV1` 分块容器**：新增零外部加密依赖的纯标准 `crypto.subtle` 客户端引擎，采用两层信封加密结构（随机 256-bit `Master Key` + 口令 `PBKDF2-SHA256` >= 600,000 次迭代包裹 + 256-bit 高熵一次性 `Recovery Key` `HKDF-SHA256` 包裹 + 独立 `key_verifier` 校验），每个文件独立生成随机 256-bit `DEK` 并按 `1 MiB` 块结合确定性 IV 与含版本号/块序号/末块标记的 AAD 封装为版本化 `PNV1` 二进制容器，全面防止字节篡改、块重排与截断；配套完整 Node 原生 WebCrypto 单测验证篡改检测与恢复流程。
- **隔离密文存储与零泄漏后端 API**：升级数据库增量 Schema 至 `milestone-8a`（新增 SQLite / MariaDB / PostgreSQL 兼容的 `zk_vaults` 与 `zk_vault_items` 表），密文 Blob 以纯随机 UUID 落盘至严格隔离的 `<data>/vault/<user_id>/<vault_id>/<random_blob_id>.pnv`（`0600` 权限与路径穿越防御）；新增会话鉴权独占、严格禁止 PAT 令牌的 `/api/ext/v1/vault` 全套接口，并在 `/api/ext/v1/build` 声明 `zero_knowledge_vault: true`，确保保险箱条目绝不进入全文检索、缩略图/EXIF 解析、外链分享、WebDAV 或 AI/OCR 通道。
- **零知识隐私保险箱工作台（`/vault`）与四语完整适配**：在侧边栏与 `⌘K` 全局命令面板新增「隐私保险箱」入口，构建「未初始化引导（强制备份并支持 `.txt` 下载一次性 Recovery Key）→ 锁定态（支持口令解锁与 Recovery Key 重设口令且仅内存驻留主密钥、可配闲置自动锁定与一键立即锁定）→ 解锁工作台（加密目录树、拖拽分块加密上传进度、浏览器内存安全解密预览图片/PDF/Markdown/纯文本并即时 `revokeObjectURL`、解密下载、重命名、移动、递归删除与显式确认销毁）」三态编辑风 UI，同步补全 `en-US`、`zh-CN`、`zh-TW`、`ja-JP` 四语词条与 parity 校验单测。

## [v1.3.0] - 2026-12-10

- **视频跨设备断点续播与同目录字幕自动挂载**：复用已有 `reading_progress` 表与 `/api/ext/v1/reading/progress`（`kind: "video"`，零 Schema 变更）在 `VideoViewer` / Artplayer 中实现跨端 LWW 续播定位、接近结尾（>95%）自动从头播放提示与一键重播、播放节流同步及断网队列补传；自动发现同目录前缀/同名匹配的 `.vtt` / `.srt` / `.ass` / `.ssa` 字幕，前端纯 TypeScript 实时转码为 WebVTT 并支持轨道切换（修复原有 `vrr` 拼写边界并补充完整 `.test.mjs` 单测）。
- **照片年月时间轴滚动条与原生 Leaflet 地图足迹聚合**：后端新增严格用户隔离、零新表负担的 `GET /api/ext/v1/media/timeline`（优先 `exif:taken_at` 回退 `UpdatedAt` 按月聚合，支持目录与回收站排除）与 `GET /api/ext/v1/media/map-points`（GPS EXIF 照片与缩放分级聚合）；前端在画廊与网格视图右侧提供可悬停/拖拽跳转的 `PhotoTimelineScrubber`，并新增基于原生 Leaflet（BSD-2-Clause，零 `react-leaflet`）的 `/media-map` 地图足迹视图与同点照片预览/原图灯箱。
- **默认关闭的可选 OpenAI-Compatible 文档智能助手**：新增 `pkg/ai` 客户端与管理员后台「智能增强 (AI & OCR)」面板（配置持久化在既有 `settings` 表且对 `GetSetting` 脱敏防泄露，前端在 `/admin/intelligence` 与阅读器/Split Inspector 遵循严格零噪音原则——未启用时渲染为零，不显示任何占位或推广）；管理员显式开启后提供 `/api/ext/v1/ai/{summarize,tags,ask}`（基于 `pkg/search/extract` 提取文本，支持 SSRF 防护策略、UTF-8 上下文截断、用户限流与历史标签确认应用）。
- **默认关闭的可选扫描版 PDF OCR 钩子**：在 `pkg/search/extract` 与搜索异步索引流水线中增加 `OCRProvider` 抽象（支持受控 HTTP Multipart/JSON 与无 Shell `Command` argv 钩子，默认关闭零开销），仅当管理员开启且 PDF 文本层抽取返回 `empty_or_scanned` 时带超时与体积上限触发补充索引，并在 `/api/ext/v1/build` 声明 `media_timeline_map`、`video_resume_subtitles`、`optional_ai_ocr` 与 `ai_assistant_available` / `ai_assistant_enabled` 能力标识及完整四语支持。

## [v1.2.0] - 2026-12-09

- **Markdown 贴图自动归档与一键复制引用**：在 `MarkdownViewer` 编辑模式（含富文本与源码视图）拦截剪贴板图片粘贴，自动创建并上传至同级 `attachments/` 目录后在光标处插入 `![alt](attachments/...)` 语法且支持相对路径预览；在右键菜单与 Split Inspector 新增「复制 Markdown 引用」「复制直链引用」与 `[[双链]]` 快捷复制，方便衔接 PageNest / MarkBridge / Obsidian。
- **文档 `[[双链]]` / 相对 `.md` 链接跳转与检视器反链面板**：阅读模式自动渲染 `[[Note Name]]` 与 `./xxx.md` / `../xxx.md` 内部链接并支持直接点击跳转（含重名候选弹窗消歧与 `#heading` 锚点定位）；后端新增 `GET /api/ext/v1/docs/backlinks` 与 `GET /api/ext/v1/docs/resolve`（严格用户隔离），并在 Split Inspector 展示当前笔记的「反向链接」列表。
- **文本 / Markdown 历史版本可视化 Diff**：新增纯 TypeScript 逐行 LCS Diff 与 hunk 折叠模块（零重型三方依赖），在版本历史面板为 Markdown、纯文本与代码文件提供任意两版本对比的 Split 并排 / Unified 统一差异高亮视图。
- **批量重命名工具与目录自动归档规则**：多选悬浮操作栏与右键菜单新增「批量重命名」（支持查找/替换、正则、日期 `{YYYY}/{MM}/{DD}` 与序号 `{n}/{001}` 模板、实时预览、冲突与重名环检测）；后端升级 Schema 至 `milestone-6a` 新增 `folder_filing_rules` 表（SQLite / MariaDB / PostgreSQL 兼容）、`/api/ext/v1/filing-rules` CRUD/预览接口与上传完成零开销（未开启目录不查询）自动归档钩子，并在 `/api/ext/v1/build` 声明对应能力。
- **`pagenest-cli watch` 本地目录监听同步**：在纯 Go 标准库 `pagenest-cli` 中新增跨平台轮询与防抖的 `watch` 子命令，支持 `--interval`、`--debounce`、`--ignore`（默认忽略 `.git`、`.DS_Store`、`*.tmp`）、`--dry-run` 与流式 `--json` 事件输出，并补齐 `-race` 单元测试与完整中/繁/英/日四语前端文案。

## [v1.1.0] - 2026-12-09

- **跨设备阅读进度同步（Markdown / PDF / EPUB）**：新增 `reading_progress` 增量表与 `/api/ext/v1/reading/progress` 接口（SQLite / MariaDB / PostgreSQL 兼容），基于时间戳 LWW（Last-Write-Wins）自动合并本地与远端进度，离线时自动入队并在恢复联网后补传。
- **结构化书签、高亮与批注导出**：新增 `reading_annotations` 表与 `/api/ext/v1/reading/annotations` 系列接口，在 Markdown、PDF、EPUB 阅读器内置「批注」抽屉，支持一键添加书签/选区摘录高亮/四色批注、点击跳转回原页/章节/标题位置，以及一键导出或复制带 YAML Frontmatter 的 `.notes.md` 读书笔记（不改动原文件字节，完整保留 SHA-256 秒传去重）。
- **纯 Go 扩展多格式全文检索**：在零外部依赖的前提下新增 `.docx`、`.xlsx`、`.pptx`、`.epub`（按 OPF Spine 顺序并过滤脚本/样式）与 `.odt` 的纯标准库文本抽取器，并内置防 ZIP 炸弹与损坏文档安全降级。
- **移动端原生体感与 PWA 离线阅读缓存**：新增移动端底部 5 栏导航（文件 / 资料库 / 检索 / 空间 / 更多）、阅读器移动端沉浸专注模式（下滑自动隐藏顶栏、轻点悬浮按钮恢复），以及基于浏览器 Cache API 的单篇文档离线缓存与断网无缝回退加载；同步补全中/繁/英/日四语词条。

## [v1.0.0] - 2026-12-09

- **编辑风工作台与阅读体验**：新增暖纸浅色与低疲劳深色主题，移除商业付费墙占位，内置 `⌘K` / `Ctrl+K` 全局命令面板、剪贴板粘贴上传、右侧分栏检视器、`Space` 快速预览、键盘导航、书架视图，以及 Markdown / PDF / EPUB 阅读进度记忆。
- **后端与数据库优化**：补齐热点复合索引与同策略 `SHA-256` 秒传去重，支持 SQLite WAL 读写池分离、SQLite / MariaDB 幂等增量迁移、流式 ZIP 打包下载、L1 LRU + L2 Redis 缓存失效广播及优先级任务队列。
- **协作、收集与交付**：提供只写文件收集箱（`/collect/:token`）、支持角色隔离的共享空间、分享交付 v2（画廊/阅读模式、动态平铺水印、阅后即焚、访问统计与下载通知），以及带 HMAC-SHA256 签名和 SSRF 防护的事件 Webhook。
- **检索、智能视图与存储清理**：内置零外部依赖全文检索（SQLite FTS5 / MariaDB `FULLTEXT`，含纯 Go PDF / Markdown / 文本提取与高亮片段）、侧边栏智能视图和重复文件清理工具（`/duplicates`）。
- **身份认证、运维与 CLI 自动化**：支持原生 OIDC / OAuth2 单点登录（GitHub / Authentik / Authelia / Keycloak 等）、可检索与导出的结构化审计日志、本地存储巡检与安全修复（Scrub）、受保护 Prometheus `/metrics` 指标与死信队列控制台，以及支持目录前缀隔离的细粒度 PAT 与纯标准库 `pagenest-cli`。
- **开源合规清理**：将非 GPL 兼容依赖替换为原生 Leaflet 与 HTML5 `<video>` 实况图播放，移除测试期 GPLv2 依赖，补齐 `NOTICE` 归属与商标说明。
