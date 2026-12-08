import type { StoragePolicy } from "../../../../api/explorer.ts";

export interface ReloadUploadLocation {
  readonly folderUri: string;
  readonly policy: StoragePolicy;
}

export interface ReloadUploadPlaceholder {
  readonly targetUri: string;
  readonly fileId: string;
  readonly sessionId: string;
  readonly name: string;
}

export type ReloadUploadPhase = "negotiating" | "uploading" | "saving" | "saved" | "verifying" | "complete" | "canceled" | "error";
export type ReloadUploadError = "not-resumable" | "file-mismatch" | "unconfirmed" | "storage" | "conflict";

export interface ReloadUploadTaskView {
  readonly phase: ReloadUploadPhase;
  readonly name: string;
  readonly uri: string;
  readonly totalBytes: number;
  readonly acknowledgedBytes: number;
  readonly error?: ReloadUploadError;
}

export interface ReloadUploadSnapshot {
  readonly enabled: boolean;
  /** Null is the idle state. Return a stable object until state actually changes. */
  readonly task: ReloadUploadTaskView | null;
}

export interface ReloadUploadController {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => ReloadUploadSnapshot;
  readonly probe: () => void | Promise<void>;
  readonly canStart: (location: ReloadUploadLocation) => boolean;
  /** Read-only; check current owner, destination, expiry and exact session from the placeholder. */
  readonly checkPlaceholder: (placeholder: ReloadUploadPlaceholder, signal?: AbortSignal) => Promise<boolean>;
  readonly start: (location: ReloadUploadLocation & { readonly file: File }) => void | Promise<void>;
  /** Queue pause at the next confirmed boundary, never abort an in-flight write to guess its outcome. */
  readonly prepareToRefresh: () => void | Promise<void>;
  readonly resume: (placeholder: ReloadUploadPlaceholder, file: File) => void | Promise<void>;
  readonly cancel: () => void | Promise<void>;
  readonly dismiss: () => void | Promise<void>;
}
