import Chunk, { ChunkInfo } from "./chunk";
import { qiniuDriveUploadChunk, qiniuFinishUpload } from "../api";
import { Status } from "./base";
import { LocalUploadRecoveryError } from "../errors";
import { Task } from "../types";
import UploadManager from "../index";
import * as utils from "../utils";

export default class ResumeHint extends Chunk {
  constructor(task: Task, manager: UploadManager) {
    super(task, manager);
    const unconfirmed = task.directLocalResume?.sameFileOnly || task.directLocalResume?.pendingFirst || task.directLocalResume?.pendingFinal || task.directLocalResume?.uncertain;
    this.status = unconfirmed ? Status.error : Status.resumable;
    if (unconfirmed) this.error = new LocalUploadRecoveryError("check-destination");
    this.progress = {
      total: this.getProgressInfoItem(utils.sumChunk(this.task.chunkProgress), this.task.size + 1),
    };
    this.subscriber.onProgress(this.progress);
  }

  protected async uploadChunk(chunkInfo: ChunkInfo) {
    return null;
  }
}
