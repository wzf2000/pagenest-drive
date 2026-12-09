import { isGenericClipboardImageName, resolveClipboardImageExtension } from "../../Uploader/clipboardPaste.ts";

export const WIKILINK_HREF_PREFIX = "#pagenest-wikilink:";

const MARKDOWN_EXTS = new Set(["md", "markdown", "mdx"]);
const IMAGE_EXTS = new Set(["png", "jpg", "jpeg", "gif", "webp", "svg", "bmp", "avif", "ico"]);
const GENERIC_STEM_EXT_RE = /\.(png|jpe?g|webp|gif|bmp|svg|avif)$/i;
const FENCE_RE = /^\s{0,3}(`{3,}|~{3,})/;

export interface ClipboardItemInput {
  kind: string;
  type?: string;
  getAsFile: () => File | null;
}

export interface ClipboardInputLike {
  files?: ArrayLike<File>;
  items?: ArrayLike<ClipboardItemInput>;
}

export function getLowerExtension(name: string): string {
  const base = (name ?? "").split(/[\\/]/).pop() ?? "";
  const dot = base.lastIndexOf(".");
  if (dot <= 0 || dot === base.length - 1) {
    return "";
  }
  return base.slice(dot + 1).toLowerCase();
}

export function stripExtension(name: string): string {
  const base = (name ?? "").split(/[\\/]/).pop() ?? "";
  const dot = base.lastIndexOf(".");
  if (dot <= 0) {
    return base;
  }
  return base.slice(0, dot);
}

export function isMarkdownFileName(name: string): boolean {
  return MARKDOWN_EXTS.has(getLowerExtension(name));
}

export function isImageFileName(name: string): boolean {
  return IMAGE_EXTS.has(getLowerExtension(name));
}

export function extractClipboardImageFiles(clipboardData: ClipboardInputLike | null | undefined): File[] {
  if (!clipboardData) {
    return [];
  }
  const out: File[] = [];
  const seen = new Set<string>();
  const pushIfImage = (f: File | null | undefined) => {
    if (!f) return;
    const isImage =
      (f.type && f.type.toLowerCase().startsWith("image/")) || (!f.type && isImageFileName(f.name));
    if (!isImage) return;
    const sig = `${f.name}:${f.size}:${f.type}`;
    if (seen.has(sig)) return;
    seen.add(sig);
    out.push(f);
  };

  if (clipboardData.items && clipboardData.items.length > 0) {
    for (let i = 0; i < clipboardData.items.length; i++) {
      const item = clipboardData.items[i];
      if (item && item.kind === "file") {
        pushIfImage(item.getAsFile());
      }
    }
  }
  if (out.length === 0 && clipboardData.files && clipboardData.files.length > 0) {
    for (let i = 0; i < clipboardData.files.length; i++) {
      pushIfImage(clipboardData.files[i]);
    }
  }
  return out;
}

const pad2 = (n: number): string => String(n).padStart(2, "0");

export function buildPastedImageFileName(
  fileName: string,
  mimeType: string,
  now: Date = new Date(),
  uniqueSuffix?: string,
): string {
  const stamp =
    `${now.getFullYear()}${pad2(now.getMonth() + 1)}${pad2(now.getDate())}-` +
    `${pad2(now.getHours())}${pad2(now.getMinutes())}${pad2(now.getSeconds())}`;
  const suffix = uniqueSuffix ? `-${uniqueSuffix.replace(/[^a-zA-Z0-9]/g, "").slice(0, 6)}` : "";
  const ext = resolveClipboardImageExtension(mimeType || `image/${getLowerExtension(fileName) || "png"}`);

  if (isGenericClipboardImageName(fileName, mimeType || `image/${ext}`)) {
    return `paste-${stamp}${suffix}.${ext}`;
  }

  const rawStem = stripExtension(fileName)
    .replace(/[\\/:*?"<>|\s]+/g, "-")
    .replace(/-+/g, "-")
    .replace(/^-|-$/g, "");
  const safeStem = rawStem || `paste-${stamp}`;
  const fileExt = getLowerExtension(fileName) || ext;
  if (suffix) {
    return `${safeStem}${suffix}.${fileExt}`;
  }
  return `${safeStem}.${fileExt}`;
}

export function buildImageMarkdownSyntax(fileName: string, relativePath: string): string {
  const alt = stripExtension(fileName).replace(/[\[\]\r\n]/g, " ").trim() || "image";
  const safePath = relativePath.includes(" ") ? `<${relativePath}>` : relativePath;
  return `![${alt}](${safePath})`;
}

export function formatMarkdownReference(fileName: string, targetUrl: string, allowWikilinkFallback = false): string {
  const cleanName = fileName.replace(/[\[\]\r\n]/g, " ").trim() || "file";
  if (!targetUrl && allowWikilinkFallback && isMarkdownFileName(fileName)) {
    return `[[${stripExtension(cleanName)}]]`;
  }
  if (isImageFileName(fileName)) {
    const alt = stripExtension(cleanName) || "image";
    return `![${alt}](${targetUrl})`;
  }
  return `[${cleanName}](${targetUrl})`;
}

export function formatWikilinkReference(fileName: string): string {
  return `[[${stripExtension(fileName)}]]`;
}

/**
 * Transforms [[Note Name]] and [[Note Name|Alias]] wikilinks into clickable anchor links
 * using `#pagenest-wikilink:...` for read-only display, skipping fenced code blocks and inline code.
 */
export function transformWikilinksForDisplay(markdown: string): string {
  if (!markdown || !markdown.includes("[[")) {
    return markdown;
  }

  const lines = markdown.split(/\r?\n/);
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;

  const transformed = lines.map((line) => {
    const fenceMatch = FENCE_RE.exec(line);
    if (fenceMatch) {
      const marker = fenceMatch[1];
      if (!inFence) {
        inFence = true;
        fenceChar = marker[0];
        fenceLen = marker.length;
        return line;
      }
      if (
        marker[0] === fenceChar &&
        marker.length >= fenceLen &&
        line.trim().replace(new RegExp(`^\\${fenceChar}+`), "").length === 0
      ) {
        inFence = false;
        fenceChar = "";
        fenceLen = 0;
        return line;
      }
    }
    if (inFence || !line.includes("[[")) {
      return line;
    }

    // Split by inline code spans so `[[example]]` remains literal code.
    const parts = line.split(/(`[^`]*`)/g);
    return parts
      .map((part) => {
        if (part.startsWith("`") && part.endsWith("`")) {
          return part;
        }
        return part.replace(/(!?)\[\[([^\]\n]+)\]\]/g, (full, bang, inner: string) => {
          if (bang === "!") {
            return full;
          }
          const trimmed = inner.trim();
          if (!trimmed) {
            return full;
          }
          const pipeIdx = trimmed.indexOf("|");
          const rawTarget = (pipeIdx >= 0 ? trimmed.slice(0, pipeIdx) : trimmed).trim();
          const alias = (pipeIdx >= 0 ? trimmed.slice(pipeIdx + 1) : "").trim();
          if (!rawTarget) {
            return full;
          }
          const label = (alias || rawTarget.replace(/#/g, " > ")).replace(/[\[\]]/g, "");
          return `[${label}](${WIKILINK_HREF_PREFIX}${encodeURIComponent(rawTarget)})`;
        });
      })
      .join("");
  });

  return transformed.join("\n");
}

export type ParsedMarkdownLink =
  | { kind: "wikilink"; target: string; heading?: string }
  | { kind: "relative_doc"; targetUri: string; heading?: string }
  | { kind: "external" };

export function resolveRelativeCrUri(relativePath: string, currentDocUri: string): { uri: string; heading?: string } | null {
  if (!relativePath || !currentDocUri || !currentDocUri.startsWith("cloudreve://")) {
    return null;
  }
  let clean = relativePath.trim();
  let heading: string | undefined;
  const hashIdx = clean.indexOf("#");
  if (hashIdx >= 0) {
    heading = decodeURIComponentSafe(clean.slice(hashIdx + 1)).trim() || undefined;
    clean = clean.slice(0, hashIdx);
  }
  const queryIdx = clean.indexOf("?");
  if (queryIdx >= 0) {
    clean = clean.slice(0, queryIdx);
  }
  clean = decodeURIComponentSafe(clean).replace(/\\/g, "/").trim();
  if (!clean) {
    return null;
  }

  const schemeEnd = "cloudreve://".length;
  const firstSlash = currentDocUri.indexOf("/", schemeEnd);
  const authority = firstSlash >= 0 ? currentDocUri.slice(0, firstSlash) : currentDocUri;
  const rawDocPath = firstSlash >= 0 ? currentDocUri.slice(firstSlash) : "/";
  const docParts = rawDocPath
    .split("/")
    .filter(Boolean)
    .map((p) => decodeURIComponentSafe(p));
  // Drop current filename to get parent directory segments.
  docParts.pop();

  const targetParts = clean.startsWith("/") ? [] : [...docParts];
  for (const seg of clean.split("/")) {
    if (!seg || seg === ".") {
      continue;
    }
    if (seg === "..") {
      if (targetParts.length > 0) {
        targetParts.pop();
      }
      continue;
    }
    targetParts.push(seg);
  }
  if (targetParts.length === 0) {
    return null;
  }
  const encodedPath = "/" + targetParts.map((seg) => encodeURIComponent(seg)).join("/");
  return {
    uri: `${authority}${encodedPath}`,
    heading,
  };
}

export function parseMarkdownAnchorHref(rawHref: string, currentDocUri: string): ParsedMarkdownLink {
  const href = (rawHref ?? "").trim();
  if (!href) {
    return { kind: "external" };
  }
  if (href.startsWith(WIKILINK_HREF_PREFIX)) {
    const decoded = decodeURIComponentSafe(href.slice(WIKILINK_HREF_PREFIX.length)).trim();
    if (!decoded) {
      return { kind: "external" };
    }
    const hashIdx = decoded.indexOf("#");
    if (hashIdx >= 0) {
      const target = decoded.slice(0, hashIdx).trim();
      const heading = decoded.slice(hashIdx + 1).trim() || undefined;
      return target ? { kind: "wikilink", target, heading } : { kind: "external" };
    }
    return { kind: "wikilink", target: decoded };
  }

  const lower = href.toLowerCase();
  if (
    href.startsWith("#") ||
    lower.startsWith("http://") ||
    lower.startsWith("https://") ||
    lower.startsWith("mailto:") ||
    lower.startsWith("tel:") ||
    lower.startsWith("data:") ||
    lower.startsWith("blob:")
  ) {
    return { kind: "external" };
  }

  const resolved = resolveRelativeCrUri(href, currentDocUri);
  if (!resolved) {
    return { kind: "external" };
  }
  const pathPart = resolved.uri.split("/").pop() ?? "";
  if (!isMarkdownFileName(decodeURIComponentSafe(pathPart))) {
    return { kind: "external" };
  }
  return {
    kind: "relative_doc",
    targetUri: resolved.uri,
    heading: resolved.heading,
  };
}

export function resolveRelativeAssetUri(src: string, currentDocUri: string): string | null {
  const trimmed = (src ?? "").trim();
  if (!trimmed) {
    return null;
  }
  const lower = trimmed.toLowerCase();
  if (
    lower.startsWith("http://") ||
    lower.startsWith("https://") ||
    lower.startsWith("data:") ||
    lower.startsWith("blob:") ||
    lower.startsWith("/")
  ) {
    return null;
  }
  const resolved = resolveRelativeCrUri(trimmed, currentDocUri);
  if (!resolved) {
    return null;
  }
  return GENERIC_STEM_EXT_RE.test(resolved.uri) || isImageFileName(decodeURIComponentSafe(resolved.uri))
    ? resolved.uri
    : null;
}

function decodeURIComponentSafe(s: string): string {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}
