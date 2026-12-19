// Lightweight bridge connecting Split Inspector discussion comments with the active VideoViewer.
export const VIDEO_SEEK_EVENT = "pagenest:video-seek";

interface VideoBridgeState {
  fileId: string | null;
  getCurrentTime: (() => number) | null;
  pendingSeek: { fileId: string; seconds: number } | null;
}

const bridge: VideoBridgeState = {
  fileId: null,
  getCurrentTime: null,
  pendingSeek: null,
};

export function registerActiveVideoPlayer(fileId: string, getCurrentTime: () => number): () => void {
  bridge.fileId = fileId;
  bridge.getCurrentTime = getCurrentTime;
  return () => {
    if (bridge.fileId === fileId) {
      bridge.fileId = null;
      bridge.getCurrentTime = null;
    }
  };
}

export function getActiveVideoCurrentTime(fileId?: string | null): number | null {
  if (!bridge.getCurrentTime) {
    return null;
  }
  if (fileId && bridge.fileId !== fileId) {
    return null;
  }
  const t = bridge.getCurrentTime();
  return Number.isFinite(t) && t >= 0 ? Math.round(t * 10) / 10 : null;
}

export function requestVideoSeek(fileId: string, seconds: number): boolean {
  if (!Number.isFinite(seconds) || seconds < 0) {
    return false;
  }
  bridge.pendingSeek = { fileId, seconds };
  if (typeof window !== "undefined") {
    window.dispatchEvent(new CustomEvent(VIDEO_SEEK_EVENT, { detail: { fileId, seconds } }));
  }
  return bridge.fileId === fileId;
}

export function consumePendingVideoSeek(fileId: string): number | null {
  if (!bridge.pendingSeek || bridge.pendingSeek.fileId !== fileId) {
    return null;
  }
  const sec = bridge.pendingSeek.seconds;
  bridge.pendingSeek = null;
  return sec;
}
