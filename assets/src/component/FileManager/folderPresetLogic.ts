export const FOLDER_PREF_KEYS = {
  view: "ext:folder_view",
  sort: "ext:folder_sort",
  sortDir: "ext:folder_sort_dir",
  bannerColor: "ext:folder_banner_color",
  bannerDesc: "ext:folder_banner_desc",
  template: "ext:folder_template",
} as const;

export const META_TEMPLATE_PREFIX = "ext:meta:";

export type FolderPresetView = "" | "grid" | "list" | "gallery" | "bookshelf" | "columns";
export type FolderPresetSort = "" | "name" | "size" | "updated_at" | "created_at";
export type FolderPresetSortDir = "" | "asc" | "desc";
export type FolderBannerColor = "" | "sage" | "sand" | "slate" | "terracotta";
export type MetadataTemplateId = "" | "books" | "papers" | "projects" | "photos";

export interface FolderPreferences {
  view: FolderPresetView;
  sort: FolderPresetSort;
  sortDir: FolderPresetSortDir;
  bannerColor: FolderBannerColor;
  bannerDesc: string;
  template: MetadataTemplateId;
  hasBanner: boolean;
  hasPreset: boolean;
}

export interface BannerColorPalette {
  lightBg: string;
  darkBg: string;
  lightBorder: string;
  darkBorder: string;
  lightAccent: string;
  darkAccent: string;
}

export const FOLDER_BANNER_COLORS: Exclude<FolderBannerColor, "">[] = ["sage", "sand", "slate", "terracotta"];

export const FOLDER_BANNER_PALETTE: Record<Exclude<FolderBannerColor, "">, BannerColorPalette> = {
  sage: {
    lightBg: "#EEF3F0",
    darkBg: "#1F2A25",
    lightBorder: "#CBD8D0",
    darkBorder: "#32473D",
    lightAccent: "#355848",
    darkAccent: "#8BC0A5",
  },
  sand: {
    lightBg: "#F6F1E7",
    darkBg: "#29251D",
    lightBorder: "#DFD4C0",
    darkBorder: "#4A4030",
    lightAccent: "#8C652D",
    darkAccent: "#DFB878",
  },
  slate: {
    lightBg: "#EDF1F5",
    darkBg: "#1E252B",
    lightBorder: "#CBD5DF",
    darkBorder: "#34424E",
    lightAccent: "#3D5A73",
    darkAccent: "#90B4D4",
  },
  terracotta: {
    lightBg: "#F6ECE8",
    darkBg: "#2B201D",
    lightBorder: "#DFC8BE",
    darkBorder: "#4D362F",
    lightAccent: "#9A4A38",
    darkAccent: "#DF9A87",
  },
};

export interface TemplateFieldOption {
  value: string;
  labelKey: string;
}

export interface TemplateFieldDef {
  key: string;
  labelKey: string;
  kind: "text" | "select";
  options?: TemplateFieldOption[];
  placeholderKey?: string;
}

export interface AssetMetadataTemplate {
  id: Exclude<MetadataTemplateId, "">;
  labelKey: string;
  fields: TemplateFieldDef[];
}

export const ASSET_METADATA_TEMPLATES: AssetMetadataTemplate[] = [
  {
    id: "books",
    labelKey: "application:metaTemplate.tplBooks",
    fields: [
      { key: "author", labelKey: "application:metaTemplate.fieldAuthor", kind: "text" },
      { key: "year", labelKey: "application:metaTemplate.fieldYear", kind: "text" },
      { key: "isbn", labelKey: "application:metaTemplate.fieldIsbn", kind: "text" },
      {
        key: "reading_status",
        labelKey: "application:metaTemplate.fieldReadingStatus",
        kind: "select",
        options: [
          { value: "want", labelKey: "application:metaTemplate.optWant" },
          { value: "reading", labelKey: "application:metaTemplate.optReading" },
          { value: "finished", labelKey: "application:metaTemplate.optFinished" },
        ],
      },
      {
        key: "rating",
        labelKey: "application:metaTemplate.fieldRating",
        kind: "select",
        options: [
          { value: "5", labelKey: "application:metaTemplate.optRating5" },
          { value: "4", labelKey: "application:metaTemplate.optRating4" },
          { value: "3", labelKey: "application:metaTemplate.optRating3" },
          { value: "2", labelKey: "application:metaTemplate.optRating2" },
          { value: "1", labelKey: "application:metaTemplate.optRating1" },
        ],
      },
    ],
  },
  {
    id: "papers",
    labelKey: "application:metaTemplate.tplPapers",
    fields: [
      { key: "author", labelKey: "application:metaTemplate.fieldAuthor", kind: "text" },
      { key: "venue", labelKey: "application:metaTemplate.fieldVenue", kind: "text" },
      { key: "year", labelKey: "application:metaTemplate.fieldYear", kind: "text" },
      { key: "doi", labelKey: "application:metaTemplate.fieldDoi", kind: "text" },
      {
        key: "study_status",
        labelKey: "application:metaTemplate.fieldStudyStatus",
        kind: "select",
        options: [
          { value: "queued", labelKey: "application:metaTemplate.optQueued" },
          { value: "reading", labelKey: "application:metaTemplate.optReading" },
          { value: "cited", labelKey: "application:metaTemplate.optCited" },
          { value: "archived", labelKey: "application:metaTemplate.optArchived" },
        ],
      },
    ],
  },
  {
    id: "projects",
    labelKey: "application:metaTemplate.tplProjects",
    fields: [
      { key: "client", labelKey: "application:metaTemplate.fieldClient", kind: "text" },
      {
        key: "stage",
        labelKey: "application:metaTemplate.fieldStage",
        kind: "select",
        options: [
          { value: "draft", labelKey: "application:metaTemplate.optDraft" },
          { value: "in_progress", labelKey: "application:metaTemplate.optInProgress" },
          { value: "review", labelKey: "application:metaTemplate.optReview" },
          { value: "delivered", labelKey: "application:metaTemplate.optDelivered" },
        ],
      },
      { key: "version", labelKey: "application:metaTemplate.fieldVersion", kind: "text" },
      { key: "due_date", labelKey: "application:metaTemplate.fieldDueDate", kind: "text" },
    ],
  },
  {
    id: "photos",
    labelKey: "application:metaTemplate.tplPhotos",
    fields: [
      { key: "subject", labelKey: "application:metaTemplate.fieldSubject", kind: "text" },
      {
        key: "pick_status",
        labelKey: "application:metaTemplate.fieldPickStatus",
        kind: "select",
        options: [
          { value: "candidate", labelKey: "application:metaTemplate.optCandidate" },
          { value: "selected", labelKey: "application:metaTemplate.optSelected" },
          { value: "rejected", labelKey: "application:metaTemplate.optRejected" },
          { value: "final", labelKey: "application:metaTemplate.optFinal" },
        ],
      },
      {
        key: "license",
        labelKey: "application:metaTemplate.fieldLicense",
        kind: "select",
        options: [
          { value: "personal", labelKey: "application:metaTemplate.optPersonal" },
          { value: "commercial", labelKey: "application:metaTemplate.optCommercial" },
          { value: "editorial", labelKey: "application:metaTemplate.optEditorial" },
          { value: "cc_by", labelKey: "application:metaTemplate.optCcBy" },
        ],
      },
      { key: "location_note", labelKey: "application:metaTemplate.fieldLocationNote", kind: "text" },
    ],
  },
];

const VALID_VIEWS = new Set<string>(["grid", "list", "gallery", "bookshelf", "columns"]);
const VALID_SORTS = new Set<string>(["name", "size", "updated_at", "created_at"]);
const VALID_SORT_DIRS = new Set<string>(["asc", "desc"]);
const VALID_BANNER_COLORS = new Set<string>(["sage", "sand", "slate", "terracotta"]);
const VALID_TEMPLATES = new Set<string>(["books", "papers", "projects", "photos"]);

export function parseFolderPreferences(metadata?: Record<string, string> | null): FolderPreferences {
  const m = metadata ?? {};
  const rawView = (m[FOLDER_PREF_KEYS.view] ?? "").trim().toLowerCase();
  const rawSort = (m[FOLDER_PREF_KEYS.sort] ?? "").trim().toLowerCase();
  const rawSortDir = (m[FOLDER_PREF_KEYS.sortDir] ?? "").trim().toLowerCase();
  const rawColor = (m[FOLDER_PREF_KEYS.bannerColor] ?? "").trim().toLowerCase();
  const rawDesc = (m[FOLDER_PREF_KEYS.bannerDesc] ?? "").trim();
  const rawTemplate = (m[FOLDER_PREF_KEYS.template] ?? "").trim().toLowerCase();

  const view = (VALID_VIEWS.has(rawView) ? rawView : "") as FolderPresetView;
  const sort = (VALID_SORTS.has(rawSort) ? rawSort : "") as FolderPresetSort;
  const sortDir = (VALID_SORT_DIRS.has(rawSortDir) ? rawSortDir : "") as FolderPresetSortDir;
  const bannerColor = (VALID_BANNER_COLORS.has(rawColor) ? rawColor : "") as FolderBannerColor;
  const template = (VALID_TEMPLATES.has(rawTemplate) ? rawTemplate : "") as MetadataTemplateId;

  const hasBanner = Boolean(bannerColor || rawDesc || template);
  const hasPreset = Boolean(view || sort || sortDir || hasBanner);
  return { view, sort, sortDir, bannerColor, bannerDesc: rawDesc, template, hasBanner, hasPreset };
}

export function extractMetaTemplateFields(metadata?: Record<string, string> | null): Record<string, string> {
  const out: Record<string, string> = {};
  if (!metadata) return out;
  for (const [k, v] of Object.entries(metadata)) {
    if (k.startsWith(META_TEMPLATE_PREFIX)) {
      const field = k.slice(META_TEMPLATE_PREFIX.length);
      if (field) {
        out[field] = v;
      }
    }
  }
  return out;
}

export function getAssetMetadataTemplate(id?: string): AssetMetadataTemplate | undefined {
  if (!id) return undefined;
  return ASSET_METADATA_TEMPLATES.find((tpl) => tpl.id === id);
}

export function detectActiveTemplate(
  fileMetadata?: Record<string, string> | null,
  parentFolderMetadata?: Record<string, string> | null,
): MetadataTemplateId {
  const folderPrefs = parseFolderPreferences(parentFolderMetadata);
  if (folderPrefs.template) {
    return folderPrefs.template;
  }
  const fields = extractMetaTemplateFields(fileMetadata);
  const keys = Object.keys(fields);
  if (keys.length === 0) {
    return "";
  }
  let bestId: MetadataTemplateId = "";
  let bestScore = 0;
  for (const tpl of ASSET_METADATA_TEMPLATES) {
    const score = tpl.fields.filter((f) => Object.prototype.hasOwnProperty.call(fields, f.key)).length;
    if (score > bestScore) {
      bestScore = score;
      bestId = tpl.id;
    }
  }
  return bestId;
}

export interface SmartViewMetadataSuggestion {
  key: string;
  labelKey: string;
  templateId: Exclude<MetadataTemplateId, "">;
  sampleValue: string;
}

export function getSmartViewMetadataSuggestions(): SmartViewMetadataSuggestion[] {
  return [
    { key: "ext:meta:reading_status", labelKey: "application:metaTemplate.fieldReadingStatus", templateId: "books", sampleValue: "reading" },
    { key: "ext:meta:author", labelKey: "application:metaTemplate.fieldAuthor", templateId: "books", sampleValue: "" },
    { key: "ext:meta:study_status", labelKey: "application:metaTemplate.fieldStudyStatus", templateId: "papers", sampleValue: "reading" },
    { key: "ext:meta:stage", labelKey: "application:metaTemplate.fieldStage", templateId: "projects", sampleValue: "in_progress" },
    { key: "ext:meta:pick_status", labelKey: "application:metaTemplate.fieldPickStatus", templateId: "photos", sampleValue: "selected" },
    { key: "ext:meta:license", labelKey: "application:metaTemplate.fieldLicense", templateId: "photos", sampleValue: "commercial" },
  ];
}

export function isVaultVirtualPath(uriOrPath?: string | null): boolean {
  if (!uriOrPath) return false;
  const cleaned = uriOrPath
    .replace(/^cloudreve:\/\/my/i, "")
    .replace(/\/+/g, "/")
    .replace(/\/$/, "") || "/";
  return cleaned === "/vault" || cleaned.startsWith("/vault/");
}
