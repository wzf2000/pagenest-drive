import Chunk, { ChunkInfo } from "./chunk";
import { localUploadChunk } from "../api";
import { LocalUploadRecoveryError } from "../errors";
import { setResumeCtx } from "../utils";
import { browserOffline, unconfirmedLocalUpload } from "./direct-local-recovery";

export default class Local extends Chunk {
  protected async uploadChunk(chunkInfo: ChunkInfo) {
    const stamp = this.task.directLocalResume, id = this.task.session?.session_id!;
    if (!stamp) {
      return localUploadChunk(id, chunkInfo, (p) => this.updateChunkProgress(p.loaded, chunkInfo.index), this.cancelToken.token);
    }
    const index = chunkInfo.index, last = index === this.chunks.length - 1;
    this.cancelToken.token.throwIfRequested();
    if (stamp.ownerId !== this.manager.automaticOwnerId()) throw new LocalUploadRecoveryError("check-destination");
    if (browserOffline()) throw new LocalUploadRecoveryError("resume");
    // A possibly committed final chunk, or an unacknowledged first write,
    // must not be replayed on reload. No client progress is persisted here.
    if (last || index === 0) {
      if (last) stamp.pendingFinal = true;
      else stamp.pendingFirst = true;
      setResumeCtx(this.task, this.logger);
    }
    const acknowledged = this.task.chunkProgress[index].loaded;
    let acceptProgress = true;
    try {
      await localUploadChunk(id, chunkInfo, (p) => {
        if (acceptProgress) this.updateChunkProgress(p.loaded, index);
      }, this.cancelToken.token, true);
      acceptProgress = false;
      this.updateChunkProgress(chunkInfo.chunk.size, index);
      delete stamp.pendingFirst;
      delete stamp.pendingFinal;
    } catch (e) {
      acceptProgress = false;
      this.updateChunkProgress(acknowledged, index);
      if (unconfirmedLocalUpload(e, "post", `/file/upload/${id}/${index}`)) {
        const confirmedPrefix = index > 0 && this.chunks.slice(0, index).every((blob, i) => this.task.chunkProgress[i].loaded === blob.size);
        if (!last && confirmedPrefix) {
          // This new fault-recovery path may retry only the retained File
          // object. Metadata alone cannot prove an already-uploaded prefix
          // matches a newly selected file after reload.
          stamp.sameFileOnly = true;
          setResumeCtx(this.task, this.logger);
          throw new LocalUploadRecoveryError("resume");
        }
        stamp.uncertain = true;
        setResumeCtx(this.task, this.logger);
        throw new LocalUploadRecoveryError("check-destination");
      }
      delete stamp.pendingFirst;
      delete stamp.pendingFinal;
      throw e;
    }
  }
}
