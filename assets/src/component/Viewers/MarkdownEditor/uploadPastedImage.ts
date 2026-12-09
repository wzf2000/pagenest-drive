import { getFileEntityUrl, getFileList, sendCreateFile } from "../../../api/api.ts";
import { FileResponse, ListResponse } from "../../../api/explorer.ts";
import { AppDispatch } from "../../../redux/store.ts";
import { getFileLinkedUri } from "../../../util";
import CrUri from "../../../util/uri.ts";
import UploadManager from "../../Uploader/core";
import Base, { Status } from "../../Uploader/core/uploader/base.ts";
import { buildImageMarkdownSyntax, buildPastedImageFileName, resolveRelativeAssetUri } from "./markdownLinks.ts";

export interface UploadedMarkdownImageResult {
  fileName: string;
  relativePath: string;
  targetFolderUri: string;
  markdownSyntax: string;
}

async function resolveUploadTarget(
  dispatch: AppDispatch,
  docFile: FileResponse,
): Promise<{
  targetFolderUri: string;
  relativePrefix: string;
  listRes: ListResponse;
}> {
  const linkedDocUri = new CrUri(getFileLinkedUri(docFile));
  const parentUriStr = linkedDocUri.parent().toString();
  const attachmentsUriStr = new CrUri(parentUriStr).join("attachments").toString();

  // Prefer <docParent>/attachments/ to keep pasted images neatly organized.
  try {
    let attList: ListResponse | undefined;
    try {
      attList = await dispatch(getFileList({ uri: attachmentsUriStr, page: 0, page_size: 1 }, true));
    } catch {
      attList = undefined;
    }
    if (!attList?.storage_policy) {
      await dispatch(sendCreateFile({ uri: attachmentsUriStr, type: "folder", err_on_conflict: false }));
      attList = await dispatch(getFileList({ uri: attachmentsUriStr, page: 0, page_size: 1 }, true));
    }
    if (attList?.storage_policy) {
      return {
        targetFolderUri: attachmentsUriStr,
        relativePrefix: "attachments/",
        listRes: attList,
      };
    }
  } catch {
    // Fall back to the document's parent folder if subfolder creation is restricted.
  }

  const parentList = await dispatch(getFileList({ uri: parentUriStr, page: 0, page_size: 1 }, true));
  return {
    targetFolderUri: parentUriStr,
    relativePrefix: "./",
    listRes: parentList,
  };
}

export async function uploadMarkdownPastedImage(
  dispatch: AppDispatch,
  imageFile: File,
  docFile: FileResponse,
  indexHint = 0,
): Promise<UploadedMarkdownImageResult> {
  const { targetFolderUri, relativePrefix, listRes } = await resolveUploadTarget(dispatch, docFile);
  if (!listRes.storage_policy) {
    throw new Error("Storage policy unavailable for image archive");
  }

  const generatedName = buildPastedImageFileName(
    imageFile.name || docFile.name,
    imageFile.type || "image/png",
    new Date(),
    String(indexHint),
  );
  const uploadFile = new File([imageFile], generatedName, {
    type: imageFile.type || "image/png",
  });
  const relativePath = `${relativePrefix}${generatedName}`;

  await new Promise<void>((resolve, reject) => {
    let settled = false;
    const finishOk = () => {
      if (!settled) {
        settled = true;
        resolve();
      }
    };
    const finishErr = (err: Error) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    };

    const manager = new UploadManager({
      logLevel: "WARN",
      concurrentLimit: 1,
      overwrite: false,
      dropZone: null,
      onToast: () => {},
      onProactiveFileAdded: (uploaders: Base[]) => {
        if (!uploaders || uploaders.length === 0) {
          finishErr(new Error("No upload task initialized"));
          return;
        }
        const uploader = uploaders[0];
        uploader.subscribe({
          onTransition: (status: Status) => {
            if (status === Status.finished) {
              finishOk();
            } else if (status === Status.canceled) {
              finishErr(new Error("Image upload canceled"));
            }
          },
          onError: (err: Error) => {
            finishErr(err || new Error("Image upload failed"));
          },
          onProgress: () => {},
          onMsg: () => {},
        });
        uploader.start().catch((err: unknown) => {
          finishErr(err instanceof Error ? err : new Error(String(err)));
        });
      },
    });

    manager.setPolicy(listRes.storage_policy, targetFolderUri);
    manager.addRawFiles([uploadFile], () => generatedName).catch((err: unknown) => {
      finishErr(err instanceof Error ? err : new Error(String(err)));
    });
  });

  return {
    fileName: generatedName,
    relativePath,
    targetFolderUri,
    markdownSyntax: buildImageMarkdownSyntax(generatedName, relativePath),
  };
}

export function createMarkdownImagePreviewHandler(
  dispatch: AppDispatch,
  currentDocUri: string,
): (imageSource: string) => Promise<string> {
  const urlCache = new Map<string, string>();

  return async (imageSource: string): Promise<string> => {
    const trimmed = (imageSource || "").trim();
    if (!trimmed) {
      return imageSource;
    }
    if (/^(https?:|data:|blob:|\/)/i.test(trimmed)) {
      return imageSource;
    }
    const cached = urlCache.get(trimmed);
    if (cached) {
      return cached;
    }
    const targetUri = resolveRelativeAssetUri(trimmed, currentDocUri);
    if (!targetUri) {
      return imageSource;
    }
    try {
      const res = await dispatch(getFileEntityUrl({ uris: [targetUri] }));
      const resolvedUrl = res?.urls?.[0]?.url;
      if (resolvedUrl) {
        urlCache.set(trimmed, resolvedUrl);
        return resolvedUrl;
      }
    } catch {
      // Ignore transient preview fetch errors and keep original src.
    }
    return imageSource;
  };
}
