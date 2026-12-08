// 所有 Uploader 的基类
import { Task } from "../types";
import UploadManager from "../index";
import Logger from "../logger";
import { validate } from "../utils/validator";
import { CancelToken } from "../utils/request";
import axios, { CanceledError, CancelTokenSource } from "axios";
import { createUploadSession, deleteUploadSession, ownsPendingLocalUpload } from "../api";
import * as utils from "../utils";
import { LocalUploadRecoveryError, UnknownPolicyError, UploaderError } from "../errors";
import { browserOffline, matchesDirectLocalSource, unconfirmedLocalUpload, validDirectLocalCredential, validDirectLocalSession } from "./direct-local-recovery";
import { PolicyType } from "../../../../api/explorer.ts";
import CrUri from "../../../../util/uri.ts";

export enum Status {
  added,
  resumable,
  initialized,
  queued,
  preparing,
  processing,
  finishing,
  finished,
  error,
  canceled,
}

export interface UploadHandlers {
  onTransition: (newStatus: Status) => void;
  onError: (err: Error) => void;
  onProgress: (data: UploadProgress) => void;
  onMsg: (msg: string, color: MessageColor) => void;
}
export type MessageColor = "error" | "default" | "success" | "warning" | "info" | "loading" | undefined;

export interface UploadProgress {
  total: ProgressCompose;
  chunks?: ProgressCompose[];
}

export interface ProgressCompose {
  size: number;
  loaded: number;
  percent: number;
  fromCache?: boolean;
}

export interface Progress {
  total?: number;
  loaded: number;
}

export interface RetryOption {
  overwrite?: boolean;
  new_prefix?: string;
}

const resumePolicy = [
  PolicyType.local,
  PolicyType.remote,
  PolicyType.qiniu,
  PolicyType.oss,
  PolicyType.onedrive,
  PolicyType.s3,
];
const deleteUploadSessionDelay = 500;

export default abstract class Base {
  public child?: Base[];
  public status: Status = Status.added;
  public error?: Error;
  public progress?: UploadProgress;

  public id = ++Base.id;
  private static id = 0;
  private readonly retainedLocalFile?: File;

  protected logger: Logger;
  protected subscriber: UploadHandlers;
  // 用于取消请求
  protected cancelToken: CancelTokenSource = CancelToken.source();

  public lastTime = Date.now();
  public startTime = Date.now();

  constructor(
    public task: Task,
    protected manager: UploadManager,
  ) {
    this.retainedLocalFile = task.directLocalResume ? task.file : undefined;
    this.logger = new Logger(this.manager.logger.level, "UPLOADER", this.id);
    this.logger.info(
      "Initialize new uploader for task: ",
      task.extServerAuto || task.policy.type === PolicyType.oss
        ? { size: task.size, policy: task.policy.type, resumed: task.resumed }
        : task,
    );
    this.subscriber = {
      /* eslint-disable @typescript-eslint/no-empty-function */
      onTransition: (_newStatus: Status) => {},
      onError: (_err: Error) => {},
      onProgress: (_data: UploadProgress) => {},
      onMsg: (_msg, _color: MessageColor) => {},
      /* eslint-enable @typescript-eslint/no-empty-function */
    };
  }

  public subscribe = (handlers: UploadHandlers) => {
    this.subscriber = handlers;
  };

  public start = async () => {
    this.logger.info("Activate uploading task");
    this.transit(Status.initialized);
    this.lastTime = this.startTime = Date.now();

    try {
      // Pool summaries are not per-file eligibility decisions. The server
      // validates and selects the real policy when it creates the session.
      if (this.task.extServerAuto) {
        this.assertAutomaticOwner();
      } else {
        validate(this.task.file, this.task.policy);
      }
    } catch (e) {
      this.logger.error("File validate failed with error:", e);
      this.setError(e as Error);
      return;
    }

    this.logger.info("Enqueued in manager pool");
    this.transit(Status.queued);
    this.manager.pool.enqueue(this).catch((e) => {
      this.logger.info("Upload task failed with error:", e);
      this.setError(e);
    });
  };

  public run = async () => {
    this.logger.info("Start upload task, create upload session...");
    this.transit(Status.preparing);
    if (this.task.extServerAuto) this.assertAutomaticOwner();
    const local = this.task.directLocalResume;
    const expectedLocalUri = local ? new CrUri(this.task.dst).join(this.task.name).toString() : undefined;
    let cachedInfo = this.task.extServerAuto
      ? utils.getServerAutoResumeCtx(this.task, this.logger)
      : utils.getResumeCtx(this.task, this.logger);
    if (local) {
      const owner = this.manager.automaticOwnerId();
      if (this.task.file !== this.retainedLocalFile || !matchesDirectLocalSource(this.task, this.task.file, owner) || local.uncertain || local.pendingFirst || local.pendingFinal) {
        throw new LocalUploadRecoveryError("check-destination");
      }
      if (browserOffline()) throw new LocalUploadRecoveryError("resume");
      // If localStorage is unavailable, an exact in-memory session can still
      // resume in this tab. Missing/invalid proof must never create a new PUT.
      cachedInfo = this.task.session ? this.task : cachedInfo;
      if (cachedInfo) {
        if (!matchesDirectLocalSource(cachedInfo, this.task.file, owner) || !validDirectLocalSession(cachedInfo, owner) || cachedInfo.session?.uri !== expectedLocalUri ||
            (cachedInfo.directLocalResume?.sameFileOnly && cachedInfo !== this.task) || cachedInfo.directLocalResume?.pendingFirst || cachedInfo.directLocalResume?.pendingFinal || cachedInfo.directLocalResume?.uncertain) {
          throw new LocalUploadRecoveryError("check-destination");
        }
        try {
          if (!await ownsPendingLocalUpload(cachedInfo.session!)) throw new LocalUploadRecoveryError("check-destination");
        } catch (e) {
          // This was a read, never treat it as an upload acknowledgement or
          // automatically delete the session. The shared API still handles auth.
          if (axios.isCancel(e)) throw e;
          throw new LocalUploadRecoveryError(axios.isAxiosError(e) && !e.response && e.code === "ERR_NETWORK" ? "resume" : "check-destination");
        }
        this.cancelToken.token.throwIfRequested();
        if (owner !== this.manager.automaticOwnerId()) throw new LocalUploadRecoveryError("check-destination");
      }
    }
    if (cachedInfo == null) {
      const crUri = new CrUri(this.task.dst);
      crUri.join(this.task.name);
      try {
        this.task.session = await createUploadSession(
          {
            uri: crUri.toString(),
            size: this.task.file.size,
            policy_id: this.task.policy.ext_server_auto ? "" : this.task.policy.id,
            last_modified: this.task.file.lastModified,
            mime_type: this.task.file.type,
            entity_type: this.task.overwrite ? "version" : undefined,
          },
          this.cancelToken.token,
          !!local,
        );
      } catch (e) {
        if (local && unconfirmedLocalUpload(e, "put", "/file/upload")) {
          local.uncertain = true;
          throw new LocalUploadRecoveryError("check-destination");
        }
        throw e;
      }
      if (local && (!validDirectLocalCredential(this.task, this.task.session) || this.task.session.uri !== expectedLocalUri)) {
        local.uncertain = true;
        throw new LocalUploadRecoveryError("check-destination");
      }
      if (local && this.cancelToken.token.reason) {
        if (local.ownerId === this.manager.automaticOwnerId()) await this.cancelUploadSession();
        this.cancelToken.token.throwIfRequested();
      }
      this.logger.info(
        "Upload session created:",
        this.task.extServerAuto || this.task.policy.type === PolicyType.oss
          ? { policy: this.task.session.storage_policy?.type }
          : this.task.session,
      );
    } else {
      this.task.session = cachedInfo.session;
      this.task.resumed = true;
      this.task.chunkProgress = cachedInfo.chunkProgress;
      this.logger.info(
        "Resume upload from cached ctx:",
        this.task.extServerAuto || this.task.policy.type === PolicyType.oss
          ? { policy: this.task.policy.type }
          : cachedInfo,
      );
    }

    let driver: Base = this;
    if (this.task.extServerAuto) {
      // The session request can finish after the user cancels: its API helper
      // does not currently forward cancellation. Do not start a late transfer
      // or leave a newly allocated reservation behind in this automatic path.
      if (this.cancelToken.token.reason) {
        await this.cancelUploadSession();
        this.cancelToken.token.throwIfRequested();
      }
      // A session allocated while switching accounts must never be handed to
      // a different logged-in user's uploader. Keep its credentials private.
      if (this.task.extOwnerId !== this.manager.automaticOwnerId()) {
        await this.cancelUploadSession();
        this.assertAutomaticOwner();
      }
      const selected = this.task.session?.storage_policy;
      if (!selected?.id || selected.ext_server_auto) {
        throw new UnknownPolicyError("Upload session has no concrete selected policy.", this.task.policy);
      }
      // Keep the chosen policy on the shared task. Cache keys, error handling,
      // cancellation and a later retry now all refer to this same actual ID.
      this.task.policy = { ...selected, ext_server_auto: false };
      driver = this.manager.dispatchUploader(this.task);
      driver.cancelToken = this.cancelToken;
      driver.subscribe({
        onTransition: (status) => this.transit(status),
        onError: (error) => this.setError(error),
        onProgress: (progress) => {
          this.progress = progress;
          this.subscriber.onProgress(progress);
        },
        onMsg: (message, color) => this.subscriber.onMsg(message, color),
      });
    }

    this.transit(Status.processing);
    await driver.upload();
    await driver.afterUpload();
    utils.removeResumeCtx(this.task, this.logger);
    this.transit(Status.finished);
    this.logger.info("Upload task completed");
  };

  public abstract upload(): Promise<any>;
  protected async afterUpload(): Promise<any> {
    return;
  }

  public cancel = async () => {
    if (this.status === Status.finished) {
      return;
    }

    this.cancelToken.cancel();
    if (this.error instanceof LocalUploadRecoveryError && this.error.disposition === "check-destination") {
      // Dismiss an unresolved task without guessing which server-side write ran.
      utils.removeResumeCtx(this.task, this.logger);
    } else if (this.task.directLocalResume?.pendingFinal) {
      // Cancellation cannot prove a final handler did not complete. Keep the
      // persisted uncertainty for inspection; do not send a DELETE.
      this.task.directLocalResume.uncertain = true;
    } else if (this.task.directLocalResume ? this.task.directLocalResume.ownerId === this.manager.automaticOwnerId() :
        !this.task.extServerAuto || this.task.extOwnerId === this.manager.automaticOwnerId()) {
      await this.cancelUploadSession();
    }
    this.transit(Status.canceled);
  };

  public canRetryLocal = (): boolean => {
    return !this.task.directLocalResume || (this.status === Status.error && !browserOffline() &&
      this.task.directLocalResume.ownerId === this.manager.automaticOwnerId() &&
      !(this.error instanceof LocalUploadRecoveryError && !this.error.Retryable()));
  };

  public destinationCheckOwner(): string | undefined {
    return this.status === Status.error && this.error instanceof LocalUploadRecoveryError &&
      this.error.disposition === "check-destination" ? this.task.directLocalResume?.ownerId : undefined;
  }

  public retry = (opt?: RetryOption) => {
    if (!this.canRetryLocal()) return;
    this.reset();
    if (opt?.overwrite) {
      this.task.overwrite = true;
      delete this.task.directLocalResume;
    } else if (opt?.new_prefix) {
      this.task.name = opt.new_prefix + this.task.name;
    }
    this.start();
  };

  protected reset = () => {
    this.cancelToken = axios.CancelToken.source();
    if (this.task.directLocalResume) this.error = undefined;
    this.progress = {
      total: {
        size: 0,
        loaded: 0,
        percent: 0,
      },
    };
  };

  protected setError(e: Error) {
    if (e instanceof CanceledError || (this.task.directLocalResume && (axios.isCancel(e) || this.cancelToken.token.reason))) {
      return;
    }

    const foreignAutomaticTask = this.task.extServerAuto && this.task.extOwnerId !== this.manager.automaticOwnerId();
    if (
      !foreignAutomaticTask &&
      (!this.task.directLocalResume || this.task.directLocalResume.ownerId === this.manager.automaticOwnerId()) &&
      !(e instanceof LocalUploadRecoveryError) &&
      (!(e instanceof UploaderError && e.Retryable()) || !resumePolicy.includes(this.task.policy.type))
    ) {
      this.logger.warn("Non-resume error occurs, clean resume ctx cache");
      this.cancelUploadSession();
    }

    this.status = Status.error;
    this.error = e;
    this.subscriber.onError(e);
  }

  protected cancelUploadSession = (): Promise<void> => {
    return new Promise<void>((resolve) => {
      utils.removeResumeCtx(this.task, this.logger);
      if (this.task.session) {
        const session = this.task.session, localOwner = this.task.directLocalResume?.ownerId;
        if (localOwner) {
          this.task.session = undefined;
          this.task.resumed = false;
          this.task.chunkProgress = [];
        }
        setTimeout(async () => {
          try {
            if (localOwner && (localOwner !== this.manager.automaticOwnerId() ||
                !await ownsPendingLocalUpload(session) || localOwner !== this.manager.automaticOwnerId())) return;
            await deleteUploadSession(session.session_id, session.uri);
          } catch (e) {
            this.logger.warn("Failed to cancel upload session: ", e);
          } finally {
            resolve();
          }
        }, deleteUploadSessionDelay);
      } else {
        resolve();
      }
    });
  };

  private assertAutomaticOwner() {
    if (!this.task.extOwnerId || this.task.extOwnerId !== this.manager.automaticOwnerId()) {
      throw new Error("Upload account changed; select the file again in the current account.");
    }
  }

  protected transit(status: Status) {
    this.status = status;
    this.subscriber.onTransition(status);
  }

  public getProgressInfoItem(loaded: number, size: number, fromCache?: boolean): ProgressCompose {
    return {
      size,
      loaded,
      percent: (loaded / size) * 100,
      ...(fromCache == null ? {} : { fromCache }),
    };
  }

  public key(): string {
    return utils.getResumeCtxKey(this.task);
  }
}
