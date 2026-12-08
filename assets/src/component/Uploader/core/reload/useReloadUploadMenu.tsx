import { type ChangeEvent, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { type FileResponse, FileType, Metadata, PolicyType, type StoragePolicy } from "../../../../api/explorer.ts";
import SessionManager from "../../../../session";
import { uploadReloadController } from "./controller.ts";
import { canonicalReloadUploadTarget } from "./negotiate.ts";
import type { ReloadUploadLocation, ReloadUploadPlaceholder } from "./ui-contract.ts";

interface UseReloadUploadMenuArgs {
  readonly active: boolean;
  readonly open: boolean;
  /** The immutable anchor object changes even when the same physical menu is opened again. */
  readonly anchor: object | null | undefined;
  readonly folderUri?: string | null;
  readonly policy?: StoragePolicy;
  readonly mayUpload: boolean;
  readonly selected?: FileResponse;
  readonly close: () => void;
  readonly openUploadPanel: () => void;
}

type Choice = ({ readonly kind: "start"; readonly location: ReloadUploadLocation } |
  { readonly kind: "resume"; readonly placeholder: ReloadUploadPlaceholder }) &
  { readonly ownerId: string; readonly folderUri: string };

const controller = uploadReloadController;
const publicID = (value: string) => /^[A-Za-z0-9]{1,128}$/u.exec(value)?.[0] === value;
const uuidV8 = (value: string) => value.length === 36 && /^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u.test(value);
const child = (folder: string, name: string) => folder.replace(/\/$/u, "") + "/" + encodeURIComponent(name);

function ownFolder(folderUri: string | null | undefined, ownerId?: string): folderUri is string {
  return !!folderUri && !!ownerId && publicID(ownerId) && canonicalReloadUploadTarget(child(folderUri, "_"), ownerId) !== null;
}

function exactPlaceholder(selected: FileResponse | undefined, folderUri: string | null | undefined,
  ownerId?: string): ReloadUploadPlaceholder | null {
  if (!ownerId || !ownFolder(folderUri, ownerId) || selected?.owned !== true || selected.type !== FileType.file ||
      !publicID(selected.id) || !selected.name) return null;
  const sessionId = selected.metadata?.[Metadata.upload_session_id];
  if (!sessionId || !uuidV8(sessionId)) return null;
  try {
    const actual = canonicalReloadUploadTarget(selected.path, ownerId);
    const sameFolderAndName = canonicalReloadUploadTarget(child(folderUri, selected.name), ownerId);
    if (!actual || actual !== sameFolderAndName) return null;
    return { targetUri: actual, fileId: selected.id, sessionId, name: selected.name };
  } catch { return null; }
}

/** Opt-in only; this picker never dispatches the ordinary multi-file uploader. */
export function useReloadUploadMenu({active, open, anchor, folderUri, policy, mayUpload, selected, close, openUploadPanel}: UseReloadUploadMenuArgs) {
  const snapshot = useSyncExternalStore(controller.subscribe, controller.getSnapshot);
  const ownerId = SessionManager.currentLoginOrNull()?.user.id;
  const picker = useRef<HTMLInputElement>(null), choice = useRef<Choice | null>(null);
  const location = useMemo<ReloadUploadLocation | null>(() => mayUpload && policy?.type === PolicyType.local && !policy.relay &&
    ownFolder(folderUri, ownerId) ? { folderUri, policy } : null, [mayUpload, policy, folderUri, ownerId]);
  const placeholder = useMemo(() => exactPlaceholder(selected, folderUri, ownerId), [selected, folderUri, ownerId]);
  const [match, setMatch] = useState<Readonly<{ anchor: object; ownerId: string; placeholder: ReloadUploadPlaceholder }> | null>(null);

  // No capability traffic while browsing normally. This is an authenticated,
  // read-only opt-in probe only when an eligible upload context menu opens.
  useEffect(() => {
    if (open && (location || placeholder)) void Promise.resolve().then(() => controller.probe()).catch(() => {});
  }, [open, anchor, location, placeholder]);

  useEffect(() => {
    setMatch(null);
    if (!open || !anchor || !ownerId || !snapshot.enabled || !placeholder) return;
    const abort = new AbortController();
    void controller.checkPlaceholder(placeholder, abort.signal).then(ok => {
      if (ok && !abort.signal.aborted) setMatch({ anchor, ownerId, placeholder });
    }).catch(() => {});
    return () => abort.abort();
  }, [open, anchor, ownerId, snapshot.enabled, snapshot.task?.phase, placeholder]);

  useEffect(() => {
    const node = picker.current;
    if (!node) { choice.current = null; return; }
    const forget = () => { choice.current = null; };
    node.addEventListener("cancel", forget);
    return () => node.removeEventListener("cancel", forget);
  }, [active, snapshot.enabled]);

  const startVisible = !!(open && snapshot.enabled && location && controller.canStart(location));
  const resumeVisible = !!(open && snapshot.enabled && placeholder && match && match.anchor === anchor &&
    match.ownerId === ownerId && match.placeholder === placeholder);

  const launch = (request: Choice) => {
    const node = picker.current;
    if (!node || SessionManager.currentLoginOrNull()?.user.id !== request.ownerId) return;
    choice.current = request;
    node.value = "";
    close();
    // Do not await a fetch before consuming the user's native picker activation.
    node.click();
  };

  const start = () => {
    if (startVisible && location && ownerId && folderUri) launch({ kind: "start", location, ownerId, folderUri });
  };
  const resume = () => {
    if (resumeVisible && placeholder && ownerId && folderUri) launch({ kind: "resume", placeholder, ownerId, folderUri });
  };
  const picked = (event: ChangeEvent<HTMLInputElement>) => {
    const pending = choice.current;
    choice.current = null;
    const files = event.currentTarget.files;
    const file = files?.length === 1 ? files[0] : undefined;
    event.currentTarget.value = "";
    if (!pending || !file || !snapshot.enabled || folderUri !== pending.folderUri ||
        SessionManager.currentLoginOrNull()?.user.id !== pending.ownerId) return;
    if (pending.kind === "start" && !controller.canStart(pending.location)) return;
    openUploadPanel();
    const action = pending.kind === "start" ? controller.start({ ...pending.location, file }) : controller.resume(pending.placeholder, file);
    void Promise.resolve(action).catch(() => {});
  };

  return { startVisible, resumeVisible, start, resume, input: active && snapshot.enabled ?
    <input ref={picker} type="file" hidden aria-hidden="true" tabIndex={-1} onChange={picked} data-testid="upload-reload-native-file" /> : null };
}
