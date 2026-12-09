# Changelog

All notable changes to **PageNest Drive** are documented in this file.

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
