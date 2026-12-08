import axios from "axios";
import { PolicyType } from "../../../../api/explorer.ts";
import { ApiPrefix, UnconfirmedApiResponse } from "../../../../api/request.ts";
import { Task } from "../types";

export function isDirectLocal(task: Task): boolean {
  return task.policy.type === PolicyType.local && !task.policy.relay && !task.extServerAuto &&
    !task.policy.ext_server_auto && !task.overwrite;
}

export function browserOffline(): boolean {
  return typeof navigator !== "undefined" && navigator.onLine === false;
}

export function unconfirmedLocalUpload(error: unknown, method: "put" | "post", url: string): boolean {
  if (error instanceof UnconfirmedApiResponse) return true;
  if (axios.isCancel(error) || !axios.isAxiosError(error) ||
      error.config?.baseURL !== ApiPrefix || error.config?.method?.toLowerCase() !== method || error.config?.url !== url) return false;
  // A gateway/upstream error is not an authoritative mutation reply.
  return error.response ? [502, 503, 504].includes(error.response.status) :
    ["ERR_NETWORK", "ECONNABORTED", "ETIMEDOUT"].includes(error.code ?? "");
}

export function matchesDirectLocalSource(task: Task, file: File, owner: string | undefined): boolean {
  const stamp = task.directLocalResume;
  return !!stamp && isDirectLocal(task) && !!owner && stamp.ownerId === owner &&
    stamp.lastModified === file.lastModified && stamp.sourceName === file.name && task.size === file.size;
}

export function validDirectLocalCredential(task: Task, s: Task["session"]): s is NonNullable<Task["session"]> {
  return !!s && typeof s.session_id === "string" && /^[a-z0-9-]{1,128}$/i.test(s.session_id) &&
    Number.isFinite(s.expires) && s.expires > Math.floor(Date.now() / 1000) &&
    s.storage_policy?.id === task.policy.id && s.storage_policy?.type === PolicyType.local && !s.storage_policy.relay &&
    Number.isSafeInteger(task.size) && task.size >= 0 && Number.isSafeInteger(s.chunk_size) && s.chunk_size >= 0;
}

// Progress from an in-flight XHR cannot cross an attempt boundary. Only the
// sequential, exactly acknowledged prefix is valid persisted local progress.
export function validDirectLocalSession(task: Task, owner: string | undefined): boolean {
  const stamp = task.directLocalResume, s = task.session;
  if (!stamp || !isDirectLocal(task) || !owner || stamp.ownerId !== owner || !validDirectLocalCredential(task, s)) return false;
  const chunkSize = s.chunk_size || Math.max(task.size, 1), count = Math.max(1, Math.ceil(task.size / chunkSize));
  if (!Array.isArray(task.chunkProgress) || task.chunkProgress.length !== count) return false;
  let ended = false;
  return task.chunkProgress.every((part, index) => {
    const size = Math.min(chunkSize, task.size - chunkSize * index);
    if (part?.index !== index || (part.loaded !== 0 && (ended || part.loaded !== size))) return false;
    if (part.loaded === 0) ended = true;
    return true;
  });
}
