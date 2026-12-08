// Local to the administrator import dialog. The server still authenticates the
// administrator and validates all policy and filesystem constraints.
export type ImportSourceMode = "protected" | "compatibility";

export interface ImportSourcePolicy {
  id: number;
  type: string;
  dir_name_rule?: string;
}

export interface ImportDraft {
  mode: ImportSourceMode;
  policyId: number | undefined;
  source: string;
  targetUserId: string | null;
  destination: string;
  recursive: boolean;
  extractMediaMeta: boolean;
}

export const initialImportDraft: Readonly<ImportDraft> = Object.freeze({
  mode: "protected",
  policyId: undefined,
  source: "",
  targetUserId: null,
  destination: "/",
  recursive: true,
  extractMediaMeta: false,
});

const unsupportedPathChar = /[\\\u0000-\u001f\u007f]/u;

// Mirror the static, POSIX directory prefix used by V7's scoped import.
// A relative root cannot establish the server's current directory in the UI.
function localPolicyRoot(rule: string | undefined): string | null {
  if (!rule || unsupportedPathChar.test(rule)) return null;
  const placeholder = rule.indexOf("{");
  let prefix = placeholder < 0 ? rule : rule.slice(0, placeholder);
  if (!prefix) return null;
  if (placeholder >= 0 && !prefix.endsWith("/")) prefix = prefix.slice(0, prefix.lastIndexOf("/") + 1);
  const parts: string[] = [];
  const absolute = prefix.startsWith("/");
  for (const part of prefix.split("/")) {
    if (!part || part === ".") continue;
    if (part === "..") {
      if (parts.length && parts[parts.length - 1] !== "..") parts.pop();
      else if (!absolute) parts.push(part);
    } else {
      parts.push(part);
    }
  }
  if (!parts.length) return null; // Avoid an ambiguous working directory or system root.
  return (absolute ? "/" : "") + parts.join("/");
}

export function resolveProtectedImportSource(policy: ImportSourcePolicy, input: string): string | null {
  if (policy.type !== "local") return null;
  const root = localPolicyRoot(policy.dir_name_rule);
  if (!root || !input.trim() || /^[a-z]:/iu.test(input) || unsupportedPathChar.test(input)) {
    return null;
  }
  const segments = input.split("/");
  if (segments.includes("..")) return null;
  const relative = segments.filter((part) => part !== "" && part !== ".").join("/");
  if (input.startsWith("/")) {
    const normalizedAbsolute = `/${relative}`;
    if (root.startsWith("/") && normalizedAbsolute !== root && !normalizedAbsolute.startsWith(`${root}/`)) return null;
    // Preserve V7's raw valid absolute paths. If the root is stored relative,
    // only the scoped server validation can determine containment.
    return input;
  }
  // The backend rejects any parent path segment in `src`; don't prepend an
  // unresolved parent from a configured relative root. Accept an absolute paste instead.
  if (root.split("/").includes("..")) return null;
  return relative ? `${root}/${relative}` : root;
}

export function visibleImportPolicies<T extends ImportSourcePolicy>(policies: readonly T[], mode: ImportSourceMode): readonly T[] {
  return mode === "protected" ? policies.filter((policy) => policy.type === "local") : policies;
}

export function selectImportMode(draft: ImportDraft, mode: ImportSourceMode): ImportDraft {
  if (draft.mode === mode) return draft;
  // A protected relative folder and an original-mode path have different
  // meanings, even if they display identical characters.
  return { ...draft, mode, policyId: undefined, source: "" };
}

export interface ImportConfirmation {
  snapshot: string;
}

function importSnapshot(draft: ImportDraft): string {
  return JSON.stringify([
    draft.mode, draft.policyId, draft.source, draft.targetUserId, draft.destination, draft.recursive, draft.extractMediaMeta,
  ]);
}

export function confirmOriginalImport(draft: ImportDraft): ImportConfirmation | null {
  return draft.mode === "compatibility" ? { snapshot: importSnapshot(draft) } : null;
}

export function originalImportConfirmed(draft: ImportDraft, confirmation: ImportConfirmation | null): boolean {
  return draft.mode === "compatibility" && confirmation?.snapshot === importSnapshot(draft);
}

export type ImportProblem = "policy" | "source" | "target" | "destination" | "capability" | "confirmation";

interface SubmitImportPayload {
  src: string;
  dst: string;
  extract_media_meta: boolean;
  user_id: string;
  recursive: boolean;
  policy_id: number;
  ext_scoped_source?: true;
  ext_preserve_source?: true;
}

export type PrepareImportResult = { payload: SubmitImportPayload } | { problem: ImportProblem };

export function prepareImport(
  draft: ImportDraft,
  policies: readonly ImportSourcePolicy[],
  protectedCapability: boolean | null,
  confirmation: ImportConfirmation | null,
): PrepareImportResult {
  if (draft.mode === "protected" && protectedCapability !== true) return { problem: "capability" };
  const policy = visibleImportPolicies(policies, draft.mode).find((item) => item.id === draft.policyId);
  if (!policy) return { problem: "policy" };
  if (!draft.targetUserId) return { problem: "target" };
  if (!draft.destination) return { problem: "destination" };
  const source = draft.mode === "protected" ? resolveProtectedImportSource(policy, draft.source) : draft.source;
  // Original 4.3.0 uses HTML `required` AND Go `binding:"required"` on `src`.
  // Do not trim, normalize or apply protected path rules to this mode.
  if (!source) return { problem: "source" };
  if (draft.mode === "compatibility" && !originalImportConfirmed(draft, confirmation)) return { problem: "confirmation" };
  const payload: SubmitImportPayload = {
    src: source,
    dst: draft.destination,
    extract_media_meta: draft.extractMediaMeta,
    user_id: draft.targetUserId,
    recursive: draft.recursive,
    policy_id: policy.id,
  };
  if (draft.mode === "protected") {
    payload.ext_scoped_source = true;
    payload.ext_preserve_source = true;
  }
  return { payload };
}
