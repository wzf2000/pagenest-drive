import Chunk, { ChunkInfo } from "./chunk";
import { confirmOSSUpload, s3LikeFinishUpload, s3LikeUploadChunk } from "../api";
import { Status } from "./base";

export default class OSS extends Chunk {
  protected async uploadChunk(chunkInfo: ChunkInfo) {
    return s3LikeUploadChunk(
      this.task.session?.upload_urls[chunkInfo.index]!,
      chunkInfo,
      (p) => {
        this.updateChunkProgress(p.loaded, chunkInfo.index);
      },
      this.cancelToken.token,
    );
  }

  protected async afterUpload(): Promise<any> {
    this.logger.info(`Finishing multipart upload...`);
    this.transit(Status.finishing);
    const session = this.task.session!;
    const cancelToken = this.cancelToken.token;
    const owner = this.manager.automaticOwnerId();
    try {
      return await s3LikeFinishUpload(session.completeURL, true, this.task.chunkProgress, cancelToken, {
        "x-oss-forbid-overwrite": "true",
        "x-oss-complete-all": "yes",
      });
    } catch (error) {
      cancelToken.throwIfRequested();
      if (session.oss_completion_token && owner && owner === this.manager.automaticOwnerId()) {
        const completed = await confirmOSSUpload(
          session.session_id,
          session.oss_completion_token,
          cancelToken,
        ).catch(() => false);
        cancelToken.throwIfRequested();
        if (completed && owner === this.manager.automaticOwnerId()) {
          return;
        }
      }
      throw error;
    }
  }
}
