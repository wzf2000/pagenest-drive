export type GuideCategory =
  | "all"
  | "workspace"
  | "reading"
  | "writing"
  | "automation"
  | "collaboration"
  | "media"
  | "security";

export interface GuideShortcut {
  keys: string[];
  labelKey: string;
  descKey: string;
}

export interface GuidePlaybook {
  id: string;
  category: Exclude<GuideCategory, "all">;
  versionBadge: string;
  titleKey: string;
  summaryKey: string;
  stepKeys: string[];
  exampleTitleKey?: string;
  exampleCode?: string;
  actionLabelKey: string;
  actionRoute?: string;
  actionType?: "navigate" | "commandPalette";
}

export interface OnboardingStepSpec {
  id: string;
  badge: string;
  titleKey: string;
  descKey: string;
  highlightsKeys: string[];
  shortcutHint?: string;
  actionLabelKey?: string;
  actionRoute?: string;
  actionType?: "navigate" | "commandPalette";
}

export const ONBOARDING_STORAGE_PREFIX = "pagenest_onboarding_v1_";
export const REPLAY_TOUR_EVENT = "pagenest:open-onboarding-tour";

export const GUIDE_CATEGORIES: GuideCategory[] = [
  "all",
  "workspace",
  "reading",
  "writing",
  "automation",
  "collaboration",
  "media",
  "security",
];

export const GUIDE_SHORTCUTS: GuideShortcut[] = [
  { keys: ["⌘ / Ctrl", "K"], labelKey: "guide.scCommandPalette", descKey: "guide.scCommandPaletteDesc" },
  { keys: ["/"], labelKey: "guide.scQuickSearch", descKey: "guide.scQuickSearchDesc" },
  { keys: ["Space"], labelKey: "guide.scQuickLook", descKey: "guide.scQuickLookDesc" },
  { keys: ["j / k", "↑ / ↓"], labelKey: "guide.scNavigate", descKey: "guide.scNavigateDesc" },
  { keys: ["⌘ / Ctrl", "V"], labelKey: "guide.scPasteUpload", descKey: "guide.scPasteUploadDesc" },
  { keys: ["⌘ / Ctrl", "C / X"], labelKey: "guide.scClipboardCopyCut", descKey: "guide.scClipboardCopyCutDesc" },
  { keys: ["← / →", "h / l"], labelKey: "guide.scColumnsNav", descKey: "guide.scColumnsNavDesc" },
  { keys: ["S"], labelKey: "guide.scStarToggle", descKey: "guide.scStarToggleDesc" },
  { keys: ["Esc"], labelKey: "guide.scDismiss", descKey: "guide.scDismissDesc" },
];

export const ONBOARDING_STEPS: OnboardingStepSpec[] = [
  {
    id: "workspace",
    badge: "01 / 04",
    titleKey: "guide.tourStep1Title",
    descKey: "guide.tourStep1Desc",
    highlightsKeys: ["guide.tourStep1H1", "guide.tourStep1H2", "guide.tourStep1H3"],
    shortcutHint: "⌘K / Space / ⌘V",
    actionLabelKey: "guide.actionTryCommandPalette",
    actionType: "commandPalette",
  },
  {
    id: "reading",
    badge: "02 / 04",
    titleKey: "guide.tourStep2Title",
    descKey: "guide.tourStep2Desc",
    highlightsKeys: ["guide.tourStep2H1", "guide.tourStep2H2", "guide.tourStep2H3"],
    actionLabelKey: "guide.actionOpenSmartViews",
    actionRoute: "/smart-views",
    actionType: "navigate",
  },
  {
    id: "collaboration",
    badge: "03 / 04",
    titleKey: "guide.tourStep3Title",
    descKey: "guide.tourStep3Desc",
    highlightsKeys: ["guide.tourStep3H1", "guide.tourStep3H2", "guide.tourStep3H3"],
    actionLabelKey: "guide.actionOpenFileRequests",
    actionRoute: "/file-requests",
    actionType: "navigate",
  },
  {
    id: "vault",
    badge: "04 / 04",
    titleKey: "guide.tourStep4Title",
    descKey: "guide.tourStep4Desc",
    highlightsKeys: ["guide.tourStep4H1", "guide.tourStep4H2", "guide.tourStep4H3"],
    actionLabelKey: "guide.actionOpenVault",
    actionRoute: "/vault",
    actionType: "navigate",
  },
];

export const GUIDE_PLAYBOOKS: GuidePlaybook[] = [
  {
    id: "keyboard-workbench",
    category: "workspace",
    versionBadge: "v1.0+",
    titleKey: "guide.pbWorkspaceTitle",
    summaryKey: "guide.pbWorkspaceSummary",
    stepKeys: ["guide.pbWorkspaceS1", "guide.pbWorkspaceS2", "guide.pbWorkspaceS3"],
    exampleTitleKey: "guide.pbWorkspaceExTitle",
    exampleCode: "⌘K / Ctrl+K → 搜索文件名、全文内容或直达页面\nSpace       → 选中文件快速预览（Quick Look）\n⌘V / Ctrl+V → 在目录中直接粘贴截图或文本生成文件",
    actionLabelKey: "guide.actionTryCommandPalette",
    actionType: "commandPalette",
  },
  {
    id: "miller-columns-clipboard",
    category: "workspace",
    versionBadge: "v2.3+",
    titleKey: "guide.pbColumnsClipboardTitle",
    summaryKey: "guide.pbColumnsClipboardSummary",
    stepKeys: ["guide.pbColumnsClipboardS1", "guide.pbColumnsClipboardS2", "guide.pbColumnsClipboardS3"],
    exampleTitleKey: "guide.pbColumnsClipboardExTitle",
    exampleCode: `⌘C / ⌘X → 跨目录复制或剪切选中文件/目录（支持网格、列表、书架与分栏视图）
⌘V      → 进入目标目录一键粘贴（若系统剪贴板含截图/真实文件则优先触发粘贴上传）
←/→ h/l → 在多列分栏视图 (Columns) 中切换父子列、实时过滤当前列并联动右侧详情面板`,
    actionLabelKey: "guide.actionOpenHome",
    actionRoute: "/home",
    actionType: "navigate",
  },
  {
    id: "knowledge-reading",
    category: "reading",
    versionBadge: "v1.1+",
    titleKey: "guide.pbReadingTitle",
    summaryKey: "guide.pbReadingSummary",
    stepKeys: ["guide.pbReadingS1", "guide.pbReadingS2", "guide.pbReadingS3"],
    exampleTitleKey: "guide.pbReadingExTitle",
    exampleCode: `---
title: "Distributed Systems — Reading Notes"
source_file: "Distributed Systems.pdf"
reading_progress: 75%
tags: [reading-notes, pagenest-drive]
---

## 1. [HIGHLIGHT] Page 7 · Consensus
> Safety holds even under asynchronous network partitions.`,
    actionLabelKey: "guide.actionOpenHome",
    actionRoute: "/home",
    actionType: "navigate",
  },
  {
    id: "markdown-writing-diff",
    category: "writing",
    versionBadge: "v1.2+",
    titleKey: "guide.pbWritingTitle",
    summaryKey: "guide.pbWritingSummary",
    stepKeys: ["guide.pbWritingS1", "guide.pbWritingS2", "guide.pbWritingS3"],
    exampleTitleKey: "guide.pbWritingExTitle",
    exampleCode: `## 架构笔记
相关设计见 [[Storage Architecture]] 或 [部署清单](./deploy-checklist.md#mariadb)

# 在编辑器中按 Cmd/Ctrl+V 粘贴截图，自动上传并插入：
![architecture-diagram](./attachments/pasted-20261210.png)`,
    actionLabelKey: "guide.actionOpenHome",
    actionRoute: "/home",
    actionType: "navigate",
  },
  {
    id: "search-automation",
    category: "automation",
    versionBadge: "v1.1 – v1.2",
    titleKey: "guide.pbAutomationTitle",
    summaryKey: "guide.pbAutomationSummary",
    stepKeys: ["guide.pbAutomationS1", "guide.pbAutomationS2", "guide.pbAutomationS3"],
    exampleTitleKey: "guide.pbAutomationExTitle",
    exampleCode: `# 批量重命名模板示例
{YYYY}-{MM}-{DD}_report_{001}  →  2026-12-10_report_001.pdf

# 目录自动归档规则示例
匹配 *.pdf      →  Papers/{YYYY}/{MM}
匹配 *.png,*.jpg →  Assets/{ext}`,
    actionLabelKey: "guide.actionOpenSmartViews",
    actionRoute: "/smart-views",
    actionType: "navigate",
  },
  {
    id: "collaboration-delivery",
    category: "collaboration",
    versionBadge: "v1.0+",
    titleKey: "guide.pbCollabTitle",
    summaryKey: "guide.pbCollabSummary",
    stepKeys: ["guide.pbCollabS1", "guide.pbCollabS2", "guide.pbCollabS3"],
    exampleTitleKey: "guide.pbCollabExTitle",
    exampleCode: `# 动态水印模板变量
{{viewer}} · {{ip}} · {{date}} · {{share_id}}

# 反向收集箱公开投递链接
https://your-drive.example.com/collect/<token>`,
    actionLabelKey: "guide.actionOpenFileRequests",
    actionRoute: "/file-requests",
    actionType: "navigate",
  },
  {
    id: "media-gallery-video",
    category: "media",
    versionBadge: "v1.3+",
    titleKey: "guide.pbMediaTitle",
    summaryKey: "guide.pbMediaSummary",
    stepKeys: ["guide.pbMediaS1", "guide.pbMediaS2", "guide.pbMediaS3"],
    exampleTitleKey: "guide.pbMediaExTitle",
    exampleCode: `# 同目录自动字幕匹配命名示例
lecture-01.mp4
lecture-01.zh.srt   ← 自动转换 WebVTT 并挂载
lecture-01.en.vtt   ← 支持播放器内自由切换轨道`,
    actionLabelKey: "guide.actionOpenPhotoMap",
    actionRoute: "/media-map",
    actionType: "navigate",
  },
  {
    id: "vault-and-cli",
    category: "security",
    versionBadge: "v1.0 – v2.0",
    titleKey: "guide.pbSecurityTitle",
    summaryKey: "guide.pbSecuritySummary",
    stepKeys: ["guide.pbSecurityS1", "guide.pbSecurityS2", "guide.pbSecurityS3"],
    exampleTitleKey: "guide.pbSecurityExTitle",
    exampleCode: `# 使用细粒度 PAT 登录并实时监听同步本地笔记目录
pagenest-cli login --endpoint https://your-drive.example.com --token pn_pat_...
pagenest-cli watch ./notes /docs/notes --interval 2s --ignore ".git,.DS_Store,*.tmp"

# 零知识隐私保险箱（/vault）：客户端 AES-256-GCM 加密 + 一次性 Recovery Key
# 活跃会话与防盗链风控：/settings 查看在线设备并即时吊销，/admin/security 配置 Referer 白名单与批量下载限流`,
    actionLabelKey: "guide.actionOpenVault",
    actionRoute: "/vault",
    actionType: "navigate",
  },
  {
    id: "knowledge-hub",
    category: "reading",
    versionBadge: "v2.4.0",
    titleKey: "guide.pbKnowledgeTitle",
    summaryKey: "guide.pbKnowledgeSummary",
    stepKeys: ["guide.pbKnowledgeS1", "guide.pbKnowledgeS2", "guide.pbKnowledgeS3"],
    exampleTitleKey: "guide.pbKnowledgeExTitle",
    exampleCode: `S                          → 快速切换当前选中文件/文件夹的星标收藏（ext:starred）
/knowledge                 → 继续阅读与星标总览（跨 Markdown / PDF / EPUB / 视频）
/knowledge?tab=annotations → Readwise 风格跨文档批注流，支持四色筛选与导出 Markdown
/knowledge?tab=graph       → 纯 Canvas [[双链]] 与相对 .md 引用知识图谱`,
    actionLabelKey: "guide.actionOpenKnowledge",
    actionRoute: "/knowledge",
    actionType: "navigate",
  },
  {
    id: "collaboration-review",
    category: "collaboration",
    versionBadge: "v2.5.0",
    titleKey: "guide.pbCollabReviewTitle",
    summaryKey: "guide.pbCollabReviewSummary",
    stepKeys: ["guide.pbCollabReviewS1", "guide.pbCollabReviewS2", "guide.pbCollabReviewS3"],
    exampleTitleKey: "guide.pbCollabReviewExTitle",
    exampleCode: `Split Inspector → 「讨论」折叠区：线程回复、已解决筛选、视频时间戳 @ mm:ss 秒跳
/spaces/:id     → 「空间动态」抽屉：按上传/建目录/重命名/删除/成员/评论筛选时间线
分享交付审阅     → 分享设置开启 allow_review_comments / allow_picks（默认全关零噪音）
我的分享 → 客户选片 → 一键复制文件名清单或导出 TXT / CSV`,
    actionLabelKey: "guide.actionOpenSpaces",
    actionRoute: "/spaces",
    actionType: "navigate",
  },
  {
    id: "audio-lifecycle-cli",
    category: "media",
    versionBadge: "v2.6.0",
    titleKey: "guide.pbAudioLifecycleTitle",
    summaryKey: "guide.pbAudioLifecycleSummary",
    stepKeys: ["guide.pbAudioLifecycleS1", "guide.pbAudioLifecycleS2", "guide.pbAudioLifecycleS3"],
    exampleTitleKey: "guide.pbAudioLifecycleExTitle",
    exampleCode: `Alt + ← / →                    → 全局吸底播客播放器快退 / 快进 15 秒
/admin/lifecycle               → 回收站清理、过期分享清理与冷热迁移（Dry-Run 预览）
pagenest-cli diff ./docs /Docs → 递归对比本地与远端差异（only_local / only_remote / modified / unchanged）
pagenest-cli pull /Docs ./docs --dry-run --delete --ignore "*.tmp"`,
    actionLabelKey: "guide.actionOpenLifecycle",
    actionRoute: "/admin/lifecycle",
    actionType: "navigate",
  },
  {
    id: "highlights-presets-templates",
    category: "reading",
    versionBadge: "v2.7.0",
    titleKey: "guide.pbHighlightsPresetsTitle",
    summaryKey: "guide.pbHighlightsPresetsSummary",
    stepKeys: [
      "guide.pbHighlightsPresetsS1",
      "guide.pbHighlightsPresetsS2",
      "guide.pbHighlightsPresetsS3",
    ],
    exampleTitleKey: "guide.pbHighlightsPresetsExTitle",
    exampleCode: `PUT /api/ext/v1/folders/preferences    → 设置目录默认视图 / 排序 / 莫兰迪横幅 / 模板
PUT /api/ext/v1/files/metadata-template → 批量保存 ext:meta:* 结构化资产属性（books/papers/projects/photos）
/smart-views                           → 支持快捷点击 ext:meta:reading_status 等属性规则跨目录筛选
PDF / Markdown 阅读模式划词             → 四色原位荧光笔高亮 + 批注抽屉双向精准定位`,
    actionLabelKey: "guide.actionOpenSmartViews",
    actionRoute: "/smart-views",
    actionType: "navigate",
  },
  {
    id: "offline-shortcuts-snapshot",
    category: "reading",
    versionBadge: "v2.8.0",
    titleKey: "guide.pbOfflineShortcutsSnapshotTitle",
    summaryKey: "guide.pbOfflineShortcutsSnapshotSummary",
    stepKeys: [
      "guide.pbOfflineShortcutsSnapshotS1",
      "guide.pbOfflineShortcutsSnapshotS2",
      "guide.pbOfflineShortcutsSnapshotS3",
    ],
    exampleTitleKey: "guide.pbOfflineShortcutsSnapshotExTitle",
    exampleCode: `/knowledge?tab=offline           → 离线阅读包：批量缓存全部星标 MD/PDF/EPUB，自动排除 /vault
? / /settings?tab=preference    → 全局快捷键速查浮层与自定义录制（冲突保护）
GET /api/ext/v1/admin/snapshot/export  → 导出脱敏配置快照 JSON（排除密码/令牌/保险箱）
POST /api/ext/v1/admin/snapshot/diff   → 只读对比历史快照差异（<= 5 MiB，零写入）`,
    actionLabelKey: "guide.actionOpenBackup",
    actionRoute: "/admin/backup",
    actionType: "navigate",
  },
  {
    id: "exif-histogram-split-search",
    category: "reading",
    versionBadge: "v2.9.0",
    titleKey: "guide.pbSplitHistogramSearchTitle",
    summaryKey: "guide.pbSplitHistogramSearchSummary",
    stepKeys: [
      "guide.pbSplitHistogramSearchS1",
      "guide.pbSplitHistogramSearchS2",
      "guide.pbSplitHistogramSearchS3",
    ],
    exampleTitleKey: "guide.pbSplitHistogramSearchExTitle",
    exampleCode: `# ⌘K / 全文检索高级结构化语法示例
starred:true ext:pdf,md in:/Research size:>1mb after:2026-01-01

# 摄影与对照阅读工作流
LightBox 按 I 切换 EXIF 参数卡 + 256 级 RGB/亮度直方图
PDF / Markdown 阅读器顶栏 → 「分屏对照」→ 右侧「新建读书笔记」`,
    actionLabelKey: "guide.actionOpenHome",
    actionRoute: "/home",
    actionType: "navigate",
  },
  {
    id: "v3-portable-export-pins-e2e",
    category: "workspace",
    versionBadge: "v3.0.0",
    titleKey: "guide.pbV3ExportPinsTitle",
    summaryKey: "guide.pbV3ExportPinsSummary",
    stepKeys: [
      "guide.pbV3ExportPinsS1",
      "guide.pbV3ExportPinsS2",
      "guide.pbV3ExportPinsS3",
    ],
    exampleTitleKey: "guide.pbV3ExportPinsExTitle",
    exampleCode: `# 便携知识库一键导出（零锁定 Obsidian 兼容 ZIP，自动排除 /vault 与回收站）
/knowledge → Export Vault (.zip)
POST /api/ext/v1/knowledge/export-vault

# 侧栏「已固定」快捷入口（仅在固定 >= 1 个目录时展示，零新表）
目录右键 / 顶栏更多菜单 → 固定到快捷入口（ext:pinned = "1"）

# 内置零依赖 CDP 端到端冒烟回归
node scripts/e2e-smoke.mjs --bin ./pagenest --shots /tmp/e2e-shots`,
    actionLabelKey: "guide.actionOpenKnowledge",
    actionRoute: "/knowledge",
    actionType: "navigate",
  },
  {
    id: "v31-insights-optimizer-qr",
    category: "workspace",
    versionBadge: "v3.1.0",
    titleKey: "guide.pbV31InsightsQrTitle",
    summaryKey: "guide.pbV31InsightsQrSummary",
    stepKeys: [
      "guide.pbV31InsightsQrS1",
      "guide.pbV31InsightsQrS2",
      "guide.pbV31InsightsQrS3",
    ],
    exampleTitleKey: "guide.pbV31InsightsQrExTitle",
    exampleCode: `# 个人存储空间洞察（零新表、严格排除 /vault）
GET /api/ext/v1/storage/insights
/storage-insights  → 分类环形图 / Top 20 大文件 / 目录排行 / 180 天冷文件

# 浏览器端批量图片压缩与转格式（纯 Canvas，零服务端 CPU 压力）
工作台选中 PNG/JPG/WebP/BMP → 右键 / 多选 Dock → 批量优化图片
默认安全输出到同目录 optimized/ 子目录

# 零依赖纯 TS 分享二维码卡片
分享成功弹窗 / 我的分享 → 二维码卡片（下载 SVG / 导出 PNG）`,
    actionLabelKey: "guide.actionOpenStorageInsights",
    actionRoute: "/storage-insights",
    actionType: "navigate",
  },
];

export function getOnboardingStorageKey(userId: string): string {
  return `${ONBOARDING_STORAGE_PREFIX}${userId || "anon"}`;
}

export function isOnboardingDismissed(userId?: string, storage?: Pick<Storage, "getItem">): boolean {
  if (!userId) return true;
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    return store?.getItem(getOnboardingStorageKey(userId)) === "done";
  } catch {
    return false;
  }
}

export function markOnboardingDismissed(userId?: string, storage?: Pick<Storage, "setItem">): void {
  if (!userId) return;
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    store?.setItem(getOnboardingStorageKey(userId), "done");
  } catch {
    // Ignore storage quota errors safely.
  }
}

export function shouldAutoOpenOnboarding(opts: {
  userId?: string;
  pathname: string;
  isDashboard: boolean;
  storage?: Pick<Storage, "getItem">;
}): boolean {
  if (!opts.userId || opts.isDashboard) {
    return false;
  }
  const clean = (opts.pathname || "/").toLowerCase();
  if (
    clean.startsWith("/admin") ||
    clean.startsWith("/session") ||
    clean.startsWith("/collect/") ||
    clean.startsWith("/s/") ||
    clean.startsWith("/guide")
  ) {
    return false;
  }
  return !isOnboardingDismissed(opts.userId, opts.storage);
}

export function filterGuidePlaybooks(
  playbooks: GuidePlaybook[],
  category: GuideCategory,
  query: string,
  translate: (key: string) => string,
): GuidePlaybook[] {
  const q = query.trim().toLowerCase();
  return playbooks.filter((pb) => {
    if (category !== "all" && pb.category !== category) {
      return false;
    }
    if (!q) return true;
    const haystack = [
      translate(pb.titleKey),
      translate(pb.summaryKey),
      ...pb.stepKeys.map((k) => translate(k)),
      pb.exampleCode ?? "",
      pb.versionBadge,
    ]
      .join(" ")
      .toLowerCase();
    return haystack.includes(q);
  });
}
