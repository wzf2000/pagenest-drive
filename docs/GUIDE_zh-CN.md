# PageNest Drive 特色功能使用指南与实战示例

> **内置交互指引**：登录 PageNest Drive 后，首次使用将自动弹出 4 步新手引导；随时可在左侧栏点击 **使用指南（`/guide`）** 或按 `⌘K` / `Ctrl+K` 搜索「使用指南」打开交互式速查页并一键复制模板或重播新手引导。

![站内使用指南与功能示例页](screenshots/06-feature-guide.png)

---

## 目录

1. [工作台与键盘流（`⌘K` · `Space` · `⌘V` · Split Inspector）](#1-工作台与键盘流)
2. [跨设备知识阅读、批注与离线缓存](#2-跨设备知识阅读批注与离线缓存)
3. [Markdown 贴图自动归档、`[[双链]]`与历史版本 Diff](#3-markdown-贴图自动归档双链与历史版本-diff)
4. [多格式全文检索、智能视图、批量重命名与目录自动归档](#4-多格式全文检索智能视图批量重命名与目录自动归档)
5. [反向文件收集箱、共享空间与分享交付页 v2](#5-反向文件收集箱共享空间与分享交付页-v2)
6. [视频断点续播、自动字幕与照片地图足迹](#6-视频断点续播自动字幕与照片地图足迹)
7. [零知识隐私保险箱（Zero-Knowledge Vault）](#7-零知识隐私保险箱zero-knowledge-vault)
8. [细粒度 PAT、`pagenest-cli watch` 与可选 AI / OCR](#8-细粒度-patpagenest-cli-watch-与可选-ai--ocr)

---

## 1. 工作台与键盘流

PageNest Drive 将日常高频文件操作收拢到键盘与非阻塞面板中，避免反复弹窗打断上下文：

| 快捷键 | 功能 | 使用场景 |
| :--- | :--- | :--- |
| `⌘K` / `Ctrl+K` | 全局命令面板 | 任意页面搜文件名、全文正文、Smart Views 或直达设置/保险箱 |
| `/` | 快速唤起检索 | 非输入框焦点时单键打开命令面板 |
| `Space` | Quick Look 快速预览 | 选中图片/PDF/Markdown/视频后按空格即开即关 |
| `j` / `k` 或 `↑` / `↓` | 连续键盘浏览 | 上下移动选中文件，右侧 Split Inspector 实时联动刷新 |
| `h` / `l` 或 `←` / `→` | 分栏四向导航 | 在「分栏视图 (Columns)」中跨父/子目录列平滑展开或返回上级 |
| `⌘C` / `⌘X` / `⌘V` | 文件剪贴板 / 粘贴上传 | 跨目录复制/剪切/粘贴文件（若系统剪贴板含真实图片/文件则优先触发粘贴上传） |
| `Esc` | 清除 / 关闭浮层 | 优先清除活跃文件剪贴板，或收起 Quick Look、侧边抽屉与弹窗 |

**小技巧：**
- 在顶部视图选项或 `⌘K` 中可一键切换 **分栏视图（Miller Columns）**：多级目录按 `1px` 细线横向展开，每列自带即时筛选与跨列拖拽，移动端自动降级为单列 + 面包屑快切。
- 选中单个文件时，右侧 **Split Inspector** 会直接显示缩略图、EXIF、SHA-256、分享状态、反向链接与历史版本，可拖拽左边缘自由调节宽度。
- 多选文件时，底部会平滑弹出 **Floating Action Dock**（复制、剪切、移动、批量重命名、打包下载、删除等），顶部搜索栏始终保持稳定不跳动。

![暖纸编辑风工作台与右侧 Split Inspector](screenshots/01-workspace-inspector.png)

| 全局 `⌘K` 全文搜索与高亮摘要 | 低疲劳松岩暗色主题 |
| :---: | :---: |
| ![全局命令面板](screenshots/02-command-palette.png) | ![暗色主题工作台](screenshots/07-dark-theme-workspace.png) |

---

## 2. 跨设备知识阅读、批注与离线缓存

### 2.1 跨设备进度自动合并（LWW）
打开任意 **Markdown**、**PDF** 或 **EPUB** 文档时，阅读器会自动从 `/api/ext/v1/reading/progress` 拉取远端进度，并按 `updatedAt` 时间戳与本地 `localStorage` 执行 Last-Write-Wins 合并：
- 电脑读到 PDF 第 42 页，切到手机打开同一文件会自动定位到第 42 页；
- 地铁/飞机等离线环境下继续翻页，进度自动进入离线队列，恢复网络后静默补传。

### 2.2 书签、四色高亮与 Frontmatter `.notes.md` 导出

![Markdown 阅读器与跨端书签批注抽屉](screenshots/03-markdown-reader-notes.png)
1. 在阅读器顶栏点击 **批注（Notes）** 打开侧栏抽屉。
2. 点击 **+ 添加当前书签** 一键记录当前页码 / 章节 / 滚动位置；或在正文中选中文字后打开批注，系统自动填入摘录原文，支持 `sage` / `amber` / `sky` / `rose` 四色标记。
3. 点击任意批注的定位标签（如 `P.7 · Consensus`）立即跳回原位置。
4. 点击 **导出 `.md`** 或 **复制 MD**，即生成兼容 **PageNest / MarkBridge / Obsidian** 的标准 Frontmatter 读书笔记：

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

对比 Raft 的 Leader Lease 假设，整理到架构复习清单。
```

> 所有批注存储在独立的 `reading_annotations` 表中，**不会改写原始 PDF/EPUB 字节**，完整保留同策略 `SHA-256` 秒传去重能力。

### 2.4 原位荧光笔高亮、目录外观预设与结构化资产属性（`v2.7.0`）

![目录封面横幅、书架视图预设与结构化属性检视器](screenshots/11-folder-presets-highlights.png)

- **PDF & Markdown 划词荧光笔**：在 PDF 或 Markdown 阅读模式下直接划选正文，即可弹出四色（`sage` / `amber` / `sky` / `rose`）浮动工具条（一键高亮 / 写批注 / 复制引用）；已保存的高亮以零 DOM 侵入的透明叠加层原位回显，缩放、翻页与深浅主题切换均精准贴合，并支持与右侧批注抽屉双向点击定位与脉冲闪烁。
- **目录默认视图与莫兰迪横幅**：在目录顶栏更多操作或右键菜单点击 **目录外观与默认视图**，为单个目录绑定默认视图（`grid`/`list`/`gallery`/`bookshelf`/`columns`）、默认排序、低饱和编辑风封面横幅及简介；预设仅在当前目录生效，离开后自动回退全局默认。
- **4 套结构化资产属性模板与智能视图联动**：右侧 Split Inspector **结构化属性** 内置 **书库（Books）**、**科研论文（Papers）**、**项目交付（Projects）** 与 **摄影作品（Photos）** 字段（以公开 `ext:meta:*` 存储，零新表），并可在 `/smart-views` 通过快捷属性标签跨目录筛选（如筛选所有 `reading_status: reading` 的在读藏书）。

### 2.3 PWA 离线缓存与移动端专注阅读
- 在阅读器顶栏点击 **离线缓存（Offline）**，即可将当前文档缓存至浏览器 Cache API（再次点击可移除）；无网时打开同一文件会自动无缝从本地缓存加载。
- 手机端底部提供 5 栏原生风格导航（**文件 / 资料库 / 检索 / 空间 / 更多**）；在移动端阅读器向下滚动时，顶栏自动收起进入全屏专注阅读，轻点右上角「控制栏」悬浮胶囊即可恢复。

---

## 3. Markdown 贴图自动归档、`[[双链]]`与历史版本 Diff

### 3.1 粘贴截图自动归档插图
在 Markdown 查看器切换到 **编辑模式** 后，直接按 `⌘V` / `Ctrl+V` 粘贴剪贴板图片：
- 系统自动将图片上传至当前目录同级 `attachments/` 归档目录（或当前目录）；
- 上传完成后自动在光标处插入干净的 Markdown 图片语法，例如：
  ```markdown
  ![pasted-image](./attachments/pasted-20261210-011500.png)
  ```
- 在任意文件的 Split Inspector 或右键菜单中，也可以一键 **复制 Markdown 引用** 或 **复制直链引用**。

### 3.2 `[[双链]]` 与相对路径跳转 + 反链面板
在 Markdown 文档中编写 Wiki 风格双链或相对路径链接：

```markdown
## 架构设计
- 核心存储见 [[Storage Architecture]]
- 切换检查项见 [生产发布清单](./deploy-checklist.md#verification)
```

- **阅读模式**下点击上述链接，PageNest Drive 会通过 `/api/ext/v1/docs/resolve` 解析并直接打开目标文档（若存在多个同名文件，弹出消歧候选列表；带 `#heading` 锚点时自动滚动到对应标题）。
- 选中任意 Markdown 文件时，右侧 **Split Inspector → 反向链接（Backlinks）** 会自动列出所有引用了当前文档的笔记，点击即可跳转。

### 3.3 文本 / Markdown 历史版本可视化 Diff
打开任意 `.md` / `.txt` / 代码文件的 **版本历史（Version Control）** 面板，点击任意历史版本的 **对比差异（Diff）**，即可在 **并排（Split）** 或 **统一（Unified）** 视图下逐行高亮查看增删改动，确认无误后再决定是否回滚恢复。

---

## 4. 多格式全文检索、智能视图、批量重命名与目录自动归档

### 4.1 零外部依赖全文检索
PageNest Drive 纯 Go 内置文本抽取器，支持无需外接 Elastic/Meilisearch 的开箱即用全文检索：
- 支持格式：Markdown、纯文本、常见代码文件、**PDF 文本层**、**DOCX**、**XLSX**、**PPTX**、**EPUB**（按 OPF 章节顺序并过滤脚本样式）、**ODT**。
- 在 `⌘K` 中切到全文搜索，匹配词将以安全高亮片段展示并支持直接打开原文件。

### 4.2 批量重命名实战示例
在目录中多选文件 → 点击底部 Floating Action Dock 的 **批量重命名**：

| 需求场景 | 规则配置 | 效果预览 |
| :--- | :--- | :--- |
| 统一加日期前缀 + 3 位序号 | 模板 `{YYYY}-{MM}-{DD}_notes_{001}` | `2026-12-10_notes_001.pdf` |
| 批量清洗文件名中空格 | 查找 `\s+`（勾选正则）→ 替换为 `-` | `Q4 Report Final.docx` → `Q4-Report-Final.docx` |
| 去除前缀编号 | 查找 `^\d+[-_\s]+`（勾选正则）→ 替换为空 | `01_intro.md` → `intro.md` |

执行前自动检测目标重名与循环重命名冲突，实时预览所有变更后再安全提交。

### 4.3 目录自动归档规则
在任意文件夹菜单打开 **自动归档规则（Auto-Filing Rules）**，为该目录配置上传完成自动分拣规则（默认关闭、未配置目录零开销）：

```text
规则 1：匹配 *.pdf                → 归档至 Papers/{YYYY}/{MM}
规则 2：匹配 *.png,*.jpg,*.webp   → 归档至 Images/{YYYY}/{ext}
规则 3：匹配 *invoice*.pdf        → 归档至 Finance/{YYYY}
```

配置窗口内置**模拟测试预览**，输入测试文件名即可实时确认命中的规则与最终目标路径。

---

## 5. 反向文件收集箱、共享空间与分享交付页 v2

### 5.1 反向文件收集箱（File Requests）

![反向文件收集箱管理台](screenshots/04-file-requests.png)
适用于向客户、同学、外部协作者收集材料而不暴露自己的目录：
1. 进入 **文件收集箱（`/file-requests`）** → 新建收集箱，选择归档目标目录。
2. 按需设置：访问密码、截止有效期、允许扩展名（如 `.pdf,.docx,.zip`）、单文件大小上限、最大投递份数、是否按「提交人姓名」自动建子目录。
3. 把生成的 `/collect/<token>` 链接发给对方——对方**无需注册登录**即可拖拽投递并附带备注，无法查看已上传的其他文件。

### 5.2 共享空间（Shared Spaces）
在 **共享空间（`/spaces`）** 创建团队/项目空间并添加成员：
- `viewer`：只读浏览与下载；
- `editor`：上传、新建目录、重命名与删除空间内文件；
- `manager`：额外管理空间成员与角色。
所有操作严格限定在空间子树边界内。

### 5.3 分享交付页 v2
创建或编辑分享后，进入交付设置：
- **交付视图模式**：`default`（标准列表）/ `gallery`（相册画廊）/ `reading`（沉浸文档阅读）；
- **动态平铺水印**：支持模板变量 `{{viewer}} · {{ip}} · {{date}} · {{share_id}}`，按访问者实时渲染防截屏追踪水印；
- **阅后即焚（Burn-after-reading）**：首次访问/下载达到上限后并发安全原子失效；
- **访问统计**：查看浏览次数、下载趋势与最近访问记录。

---

## 6. 视频断点续播、自动字幕与照片地图足迹

- **视频断点续播**：播放进度自动同步到跨设备进度表；下次打开自动提示并跳回上次观看秒数（已看完 >95% 时自动从头开始）。
- **同目录字幕自动挂载**：把字幕文件放在视频同目录即可自动识别并前端转换为 WebVTT 轨道，无需服务端转码：
  ```text
  Talk-2026.mp4
  Talk-2026.zh.srt   ← 自动识别并挂载中文轨道
  Talk-2026.en.ass   ← 自动过滤特效标签转 WebVTT 挂载英文轨道
  ```
- **照片时间轴与 Leaflet 地图足迹**：
  - 在图片较多的目录中，右侧自动出现 **照片时间轴滚动条（Timeline Scrubber）**，拖拽或点击即可按「年-月」秒级定位；
  - 进入 **照片地图（`/media-map`）**，通过原生 Leaflet 地图按缩放级别聚合展示带有 GPS EXIF 的照片气泡，点击即可预览同地点全部照片。

---

## 7. 零知识隐私保险箱（Zero-Knowledge Vault）

面向证件扫描件、财务凭证、私钥备份等最高敏文件，PageNest Drive 提供真正的**浏览器端零知识加密空间（`/vault`）**：

![零知识隐私保险箱初始化与安全边界](screenshots/05-vault-zero-knowledge.png)

```mermaid
flowchart LR
    Pass["用户口令"] -->|"PBKDF2-SHA256 (≥600k)"| KEK1["口令 KEK"]
    Rec["一次性 256-bit Recovery Key"] -->|"PBKDF2-SHA256"| KEK2["恢复 KEK"]
    KEK1 -->|"AES-256-GCM 包裹"| MK["Vault Master Key (仅驻留内存)"]
    KEK2 -->|"AES-256-GCM 包裹"| MK
    MK -->|"包裹单文件随机 DEK"| File["PNV1 1MiB 分块 AEAD 密文 + 加密文件名"]
    File -->|"仅上传密文"| Server["PageNest 服务端 (不可见任何明文)"]
```

### 安全边界一览

| 维度 | 零知识保险箱（`/vault`）行为 |
| :--- | :--- |
| 文件名与目录名 | 浏览器端 `AES-256-GCM` 加密后上传，服务端仅存不透明密文 |
| 文件内容 | 独立随机 DEK + `PNV1` 1 MiB 分块 AEAD（含块序号与末块 AAD，防截断/重排/篡改） |
| 密钥生命周期 | 解锁后仅存于当前页面内存（不落 `localStorage`/Cookie），支持闲置自动锁定与一键立即锁定 |
| 忘记口令 | 服务端与管理员**无法找回**；仅可通过创建时下载的一次性 `Recovery Key` 重设口令 |
| 防泄漏隔离 | **绝不进入**全文检索、缩略图/EXIF 队列、公开分享、收集箱、WebDAV、AI/OCR 或 PAT 通道 |

---

## 8. 细粒度 PAT、`pagenest-cli watch` 与可选 AI / OCR

### 8.1 细粒度 PAT + `pagenest-cli watch` 持续同步
1. 在浏览器 **个人设置 → 访问令牌（Access Tokens）** 创建新令牌，例如仅授予 `files:read` + `files:write` 并限定目录前缀 `/docs/notes`。
2. 在本地终端登录并开启实时目录监听同步：

```bash
pagenest-cli login --url https://your-drive.example.com --token pn_pat_xxxxxxxx_...
pagenest-cli whoami

# 首次预演同步
pagenest-cli sync ./notes /docs/notes --dry-run

# 开启跨平台轮询 + 防抖监听（本地保存即自动上传）
pagenest-cli watch ./notes /docs/notes \
  --interval 2s \
  --debounce 800ms \
  --ignore ".git,.DS_Store,*.tmp"
```

更多命令参数与 CI 脚本见 [`docs/CLI.md`](CLI.md)。

### 8.2 可选智能增强（AI 摘要/问答 & 扫描 PDF OCR）
- **默认完全关闭、界面零 AI 噪音**：未配置时前端不展示任何 AI 按钮，服务端零外部请求。
- 管理员可在 **后台管理 → 智能增强（AI & OCR）** 按需配置任意 OpenAI-Compatible 接口（支持本地 Ollama / vLLM 或云端端点）及可选扫描版 PDF OCR 钩子；启用后，用户即可在 Split Inspector 与阅读器中对单篇文档发起一键摘要、标签建议或上下文问答。

### 8.3 在线会话即时吊销 & 外链防盗链/批量下载风控
- **个人在线设备管控**：在 **个人设置 → 密码与安全 → 活跃会话与在线设备** 查看当前所有已登录设备、IP 与认证方式（密码 / OIDC / Passkey），支持单台即时下线或一键「下线其他设备」，未到期 Access Token 也会立即失效。
- **后台安全与会话管理台（`/admin/security`）**：管理员可全站检索并强制注销任意会话，按需启用零噪音默认关闭的 **外链防盗链**（`/f/:id/:name` 直链与公开分享支持通配符 Referer 白/黑名单与 UA 拦截，绝不误伤私有网盘文件）及 **滑动窗口批量下载风控**（支持仅告警推送 `security.download_anomaly` Webhook 或 `HTTP 429` 限流），并附 **Dry-Run 规则实时测试器**。

---

## 9. 知识中枢（`/knowledge`）与全站星标收藏（`v2.4.0`）

- **全站星标收藏（复用 `metadata` `ext:starred = "1"`，零 Schema 变更）**：在文件工作台选中任意文件或文件夹后按下快捷键 `S`，或通过右键菜单、底部悬浮 Dock、Split Inspector 顶栏一键标星/取消标星；网格、列表、书架与多列分栏视图均展示星标徽记，回收站内容自动过滤。
- **继续阅读与星标总览（`/knowledge`）**：顶部 KPI 卡片聚合在读项目、累计高亮批注、星标收藏与关联双链数；下方展示跨 Markdown / PDF / EPUB / 视频 的「继续阅读与观看」进度卡片与星标文件快捷清单。
- **跨文档批注流（`/knowledge?tab=annotations`）**：Readwise 风格流式检索全部书签、高亮与笔记，支持关键词、类型、四色色标（`sage` / `amber` / `sky` / `rose`）与文档格式筛选，并可一键**复制 Markdown**、**下载 `.md`** 或**保存到网盘指定目录**（带 YAML Frontmatter，按文档分组）。
- **双链知识图谱（`/knowledge?tab=graph`）**：基于 `file_search_indexes` 与纯 Canvas + TypeScript 力导向引擎解析 `[[双链]]` 与相对 `.md` 引用（零重型三方图库），支持滚轮缩放、画布平移、单节点拖拽、搜索高亮、隐藏孤立笔记与点击节点查看入链/出链面板。

<p align="center">
  <img src="screenshots/08-knowledge-hub-graph.png" alt="PageNest Drive 知识中枢与双链知识图谱" width="100%" />
</p>

---

## 10. 文件讨论评论、空间动态流与分享交付审阅模式（`v2.5.0`）

- **Split Inspector「讨论」折叠区（`file_comments`）**：在任意个人文件或共享空间文件的右侧检视器发表/回复线程评论、筛选未解决项、标记已解决或重新打开，并支持为视频文件捕获当前播放时间或点击 `@ mm:ss` 时间戳徽标直接跳转播放（API 同时支持图片归一化锚点坐标）。零知识隐私保险箱（`/vault`）条目严格禁止写入任何讨论、动态或选片表。
- **共享空间「空间动态」抽屉（`space_activities`）**：进入 `/spaces/:id` 点击工具栏「动态」即可查看成员操作时间线（上传、新建目录、重命名、删除、成员变更、评论与空间设置），支持按动作类型筛选。
- **可选「审阅与客户选片模式」（`share_picks`）**：分享交付设置新增 `allow_review_comments`（允许审阅留言）与 `allow_picks`（允许客户选片）两个开关，**默认全关、界面零噪音**。开启后，画廊/阅读交付页会显示选片按钮、短备注、「仅看已选」筛选与侧边审阅评论栏（内置 IP/分享维度限流保护，并在新留言时派发 `share.commented` Webhook）；文件主人可在「我的分享」打开「查看客户选片」，一键复制文件名列表或导出 **TXT / CSV**。

<p align="center">
  <img src="screenshots/09-share-review-comments.png" alt="PageNest Drive 分享交付审阅留言与客户选片模式" width="100%" />
</p>

---

## 11. 全局吸底播客音频播放器、数据生命周期治理与 `pagenest-cli pull/diff`（`v2.6.0`）

- **全局持久化吸底迷你音频/播客播放器**：复用 `reading_progress`（新增 `kind: "audio"`，零新表）实现跨设备 LWW 断点续听（超过 95% 自动从头播放），并在 `/knowledge`「继续阅读与观看」展示音频续听卡片；挂载于全局布局层，切换目录或跳转到 `/knowledge` / `/spaces` 时音频不中断；移动端 `< sm` 自动抬升在底部导航栏上方。内置同目录自动入队、同名 `.lrc` 同步歌词抽屉（高亮 + 点击跳转）、`0.75×–2.0×` 倍速记忆、`±15s` 快进退（`Alt+←`/`Alt+→`）及睡眠定时倒计时（15/30/60 分钟 / 播完本曲）。
- **管理员数据生命周期治理引擎（`/admin/lifecycle`）**：增量演进 Schema 至 `milestone-11a`（`lifecycle_policies`、`lifecycle_runs`，兼容 SQLite / MariaDB / PostgreSQL），提供仅管理员会话可访（严禁 PAT）的管理接口。支持 **回收站超期清理**、**过期/耗尽分享清理** 与 **本地冷热存储分层迁移**（原子复制 + SHA-256 校验，严格排除 `/vault` 与回收站，非本地策略对安全跳过并统计原因）。所有规则支持只读 **Dry-Run 预览** 并写入审计日志，默认零自动任务运行。
- **`pagenest-cli diff` 与 `pull`**：纯 Go 标准库递归对比本地与远端四类差异（`only_local` / `only_remote` / `modified` / `unchanged`），支持增量拉取、SHA-256 跳过未变更文件、`--dry-run`、`--delete`、`--ignore`、`--json` 及严格本地路径边界防护。

<p align="center">
  <img src="screenshots/10-audio-player-lifecycle.png" alt="PageNest Drive 全局吸底播客播放器与数据生命周期治理" width="100%" />
</p>

---

## 12. PWA 离线阅读包、全局快捷键自定义与管理员配置快照（`v2.8.0`）

- **PWA 离线阅读包（`/knowledge?tab=offline`）**：基于 `CacheStorage` + `IndexedDB` 清单索引升级，支持通过右键菜单（仅 Markdown / PDF / EPUB）、阅读器顶栏或知识中枢「缓存全部星标文档」一键离线保存（含实时进度条、体积估算、浏览器配额占比与一键清空），并严格禁止缓存零知识隐私保险箱（`/vault`）内容。断网时顶栏展示克制的离线胶囊，已缓存文档直接本地秒开，离线产生的阅读进度（LWW）与批注高亮自动入队并在恢复网络后同步至服务端。
- **全局快捷键自定义与 `?` 速查浮层**：在任意非输入态（自动屏蔽 `input` / `textarea` / `contenteditable` / CodeMirror / Monaco）按 `?` 弹出极简编辑风两栏速查模态框；前往 `/settings?tab=preference#keybindings` 可点击录制新组合键（跨平台自动映射 `⌘` / `Ctrl`），冲突时高亮提示并阻止静默覆盖，支持单条与全部恢复默认。
- **管理员配置快照与健康体检（`/admin/backup`）**：仅管理员会话独占（严禁 PAT，零新表）。集中展示数据库方言、Schema 修订版本（`milestone-11a`）、SQLite `PRAGMA integrity_check`（或 MariaDB / PostgreSQL 连通性与版本探测）、核心业务表统计与存储策略容量汇总；支持一键导出自动脱敏的结构化 JSON 配置快照（严格排除密码哈希、活跃会话、PAT 与零知识保险箱，并记录审计日志）以及上传历史快照（`<= 5 MiB`）执行只读 Diff 差异对比。

<p align="center">
  <img src="screenshots/12-offline-shortcuts-snapshot.png" alt="PageNest Drive 离线阅读包、快捷键自定义与管理员配置快照" width="100%" />
</p>

---

## 13. 专业摄影 EXIF 直方图、双文档分屏对照与高级搜索语法（`v2.9.0`）

- **专业摄影 EXIF 参数卡与纯 Canvas RGB 直方图**：在图片灯箱按 `I` 或打开右侧 Split Inspector，即可查看去重排版后的相机机身、镜头、焦距 / 光圈 / 快门 / ISO、拍摄时间、分辨率及零三方依赖的 256 级 R/G/B + Rec.709 亮度叠层直方图（支持点击/悬停 `L/R/G/B` 通道开关及高光/暗部裁切占比提示）。遇到 SVG 或跨域受限图片时静默降级隐藏、零控制台报错。`GalleryView` 仅在当前目录存在 EXIF 元数据时自动展示「相机 / 年份 / 焦段」筛选胶囊与命中计数。
- **双文档并排分屏对照阅读（Side-by-Side Split Reader）**：在桌面端（`>= md`）打开 `MarkdownViewer` 或 `PdfViewer`，点击顶栏「分屏对照」即可拖拽 6px 分割条调节 `30%–70%` 比例（自动记忆），右栏伴侣面板支持从「当前目录 / 星标 / 最近阅读 / 双链反链」及搜索中打开第二篇文档，支持 Markdown 阅读态与简洁源码编辑态切换（`⌘/Ctrl+S` 保存），并可一键创建 `Notes - <原名>.md` 实现「左看 PDF 论文 + 右写 Markdown 笔记」。
- **`⌘K` 与全文检索高级结构化语法**：在搜索框或 `GET /api/ext/v1/search/fulltext` 直接输入 `starred:true ext:pdf,md in:/Research size:>10mb after:2026-01-01 before:2026-12`（支持纯条件检索与自由关键词混排），`⌘K` 实时渲染可点击 `×` 删除的彩色筛选胶囊并提供空态快捷语法提示；后端始终保持用户隔离、`/vault` 排除与 PAT `path_prefix` 安全边界不变。

<p align="center">
  <img src="screenshots/13-split-reader-histogram.png" alt="PageNest Drive 双文档分屏对照阅读、EXIF 直方图与高级搜索语法" width="100%" />
</p>

---

## 14. 首屏分包瘦身、便携知识库导出、目录固定与 E2E 冒烟基建（`v3.0.0`）

- **前端首屏架构瘦身**：拆分稳定供应商分块并全面将低频独立页面、重型阅读器与弹窗接入 `React.lazy` + `<Suspense>`，主入口 `assets/index-*.js` 从 **2,539.03 kB（773.96 kB gzip）** 降至 **1,338.05 kB（413.36 kB gzip）**（**-47.3% / gzip -46.6%**），零 Rollup 循环依赖警告，仍严格输出单一 `/assets/index-<hash>.js` 入口。
- **便携知识库一键导出（`.zip` — 零锁定数据主权）**：进入 `/knowledge` 点击「导出知识库 (.zip)」，调用流式接口 `POST /api/ext/v1/knowledge/export-vault` 按「全部笔记 / 仅星标 / 指定目录前缀」打包 Obsidian 兼容压缩包，可选附带 `Reading-Highlights/`（YAML Frontmatter 批注）、`README-MOC.md` 总览索引与 `knowledge-graph.json` 双链图谱；严格排除 `/vault` 与回收站，内置单次 `1,000` 文件 / `200 MiB` 上限、防 `..` 路径穿越清洗与 `knowledge.export_vault` 审计日志。
- **侧栏「已固定」快捷入口**：在目录右键菜单或目录顶栏更多菜单点击「固定到快捷入口」（复用公开元数据 `ext:pinned = "1"`，零新表）；仅当存在至少 1 个固定目录时在侧栏展示克制的「已固定」折叠分组（未固定时完全隐藏），支持一键直达与悬停取消固定。
- **内置零依赖 CDP 端到端冒烟脚本**：执行 `node scripts/e2e-smoke.mjs --bin ./pagenest-drive --shots /tmp/e2e-shots`，即可在隔离 SQLite 实例中一键验证 `/api/ext/v1/build` 能力声明、固定目录、知识中枢与真实 `.zip` 导出（校验无 `/vault` 泄漏）、懒加载路由、深色模式、`390×844` 移动端零横向溢出与零控制台异常。

<p align="center">
  <img src="screenshots/14-v3-knowledge-export.png" alt="PageNest Drive 知识中枢导出弹窗与侧栏已固定目录" width="100%" />
</p>

---

## 15. 个人存储洞察、批量图片优化与分享二维码卡片（`v3.1.0`）

- **个人存储空间洞察（`/storage-insights`）**：从侧栏「存储洞察」、点击侧栏容量条或 `⌘K` 命令面板进入，调用实时聚合接口 `GET /api/ext/v1/storage/insights`（严格当前用户隔离、PAT `files:read` + `path_prefix` 校验，**严格排除零知识隐私保险箱 `/vault`**）；使用**纯原生 SVG 环形分布图与水平比例条**展示 6 大分类占比、Top 10 最大目录排行（点击直达）、Top 20 最大活跃文件、超 180 天冷大文件（默认 `>= 5 MiB`）与回收站空间估算，支持一键跳转 `/duplicates` 或回收站释放空间。
- **浏览器端批量图片压缩与转格式**：在工作台单选或多选 `.png` / `.jpg` / `.jpeg` / `.webp` / `.bmp` 后，从右键菜单或悬浮多选 Dock 点击「批量优化图片」；纯前端 `createImageBitmap` + Canvas 本地处理（零服务端 CPU 压力），支持目标格式（WebP 推荐 / JPEG / PNG）、画质滑块（`0.50`–`0.98`，PNG 自动置灰说明无损）、最大边长（原尺寸 / `2560` / `1920` / `1280`）、安全默认输出至同目录 `optimized/` 子目录（或同格式原地覆写二次确认），实时预览压缩前后体积与节省百分比，一键批量上传回网盘并刷新目录。
- **纯 TypeScript 零依赖分享二维码卡片**：在分享成功弹窗与「我的分享」卡片菜单点击「二维码卡片」，使用零三方依赖的纯 TS 二维码编码器（ISO/IEC 18004 Byte 模式、纠错等级 M、自动版本 1–10）渲染暖纸浅色 / 青松深色品牌分享卡，支持开关提取码与有效期提示、下载矢量 SVG 与导出高清 PNG 分享卡。

<p align="center">
  <img src="screenshots/15-storage-insights-qr.png" alt="PageNest Drive 个人存储空间洞察页" width="100%" />
</p>
