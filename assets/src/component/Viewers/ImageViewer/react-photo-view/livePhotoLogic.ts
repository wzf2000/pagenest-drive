export interface LivePhotoPlaybackState {
  available: boolean;
  playing: boolean;
  videoUrl: string | null;
}

export function createLivePhotoState(videoUrl?: string | null): LivePhotoPlaybackState {
  const trimmed = (videoUrl ?? "").trim();
  return {
    available: trimmed.length > 0,
    playing: false,
    videoUrl: trimmed.length > 0 ? trimmed : null,
  };
}

export function toggleLivePhotoPlayback(state: LivePhotoPlaybackState, force?: boolean): LivePhotoPlaybackState {
  if (!state.available) {
    return { ...state, playing: false };
  }
  const next = typeof force === "boolean" ? force : !state.playing;
  return { ...state, playing: next };
}
