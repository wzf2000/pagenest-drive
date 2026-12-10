import dayjs from "dayjs";
import { useSnackbar } from "notistack";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router-dom";
import { ContextMenuTypes } from "../../redux/fileManagerSlice.ts";
import { closeUploadTaskList, openUploadTaskList, setUploadProgress, bumpFileMutationVersion } from "../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../redux/hooks.ts";
import { pasteFromClipboard } from "../../redux/thunks/file.ts";
import { refreshFileList, updateUserCapacity } from "../../redux/thunks/filemanager.ts";
import SessionManager, { UserSettings } from "../../session";
import { hasDriveClipboardItems, resolveGlobalPasteAction } from "../FileManager/clipboardLogic.ts";
import useActionDisplayOpt from "../FileManager/ContextMenu/useActionDisplayOpt.ts";
import { FileManagerIndex } from "../FileManager/FileManager.tsx";
import { isEditableTarget } from "../FileManager/Search/commandPaletteLogic.ts";
import {
  canHandleGlobalPaste,
  extractClipboardFiles,
  hasActiveBlockingOverlay,
  isGenericClipboardImageName,
  resolveClipboardImageExtension,
} from "./clipboardPaste.ts";
import UploadManager, { SelectType } from "./core";
import { UploaderError } from "./core/errors";
import Base, { Status } from "./core/uploader/base.ts";
import { DropFileBackground } from "./DropFile.tsx";
import PasteUploadDialog from "./PasteUploadDialog.tsx";
import TaskList from "./Popup/TaskList.tsx";
import { currentUploadReviewOwnerId } from "./TaskListIconButton.tsx";

let dragCounter = 0;

const Uploader = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const location = useLocation();
  const { enqueueSnackbar } = useSnackbar();
  const [uploaders, setUploaders] = useState<Base[]>([]);
  const committedUploaders = useRef(uploaders);
  const [dropBgOpen, setDropBgOpen] = useState(false);

  const uploadEnabled = useRef<boolean>(false);

  const globalState = useAppSelector((state) => state.globalState);
  const fmMain = useAppSelector((state) => state.fileManager[FileManagerIndex.main]);
  const totalProgress = globalState.uploadProgress;
  const taskListOpen = globalState.uploadTaskListOpen;
  const uploadFromClipboardDialogOpen = !!globalState.uploadFromClipboardDialogOpen;
  const parent = fmMain.list?.parent;
  const path = fmMain.pure_path;
  const policy = fmMain.list?.storage_policy;
  const selectFileSignal = globalState.uploadFileSignal;
  const selectFolderSignal = globalState.uploadFolderSignal;

  const pasteGuardStateRef = useRef({
    globalState,
    fmMain,
    isHomeRoute: location.pathname === "/home",
    uploadFromClipboardDialogOpen,
  });
  pasteGuardStateRef.current = {
    globalState,
    fmMain,
    isHomeRoute: location.pathname === "/home",
    uploadFromClipboardDialogOpen,
  };

  const displayOpt = useActionDisplayOpt([], ContextMenuTypes.empty, parent, FileManagerIndex.main);

  useEffect(() => {
    if (!parent) {
      uploadEnabled.current = false;
      return;
    }
    uploadEnabled.current = displayOpt.showUpload ?? false;
  }, [parent, displayOpt.showUpload]);

  const taskAdded = useCallback(
    (original?: Base) => (tasks: Base[]) => {
      if (original !== undefined) {
        if (tasks.length !== 1 || tasks[0].key() !== original.key()) {
          enqueueSnackbar(t("uploader.fileNotMatchError"), {
            variant: "warning",
          });
          return;
        }
      }

      tasks.forEach((t) => t.start());

      dispatch(openUploadTaskList());
      setUploaders((uploaders) => {
        if (original !== undefined) {
          uploaders = uploaders.filter((u) => u.key() !== original.key());
        }

        return [...uploaders, ...tasks];
      });
    },
    [enqueueSnackbar, dispatch, setUploaders],
  );

  const uploadManager = useMemo(() => {
    return new UploadManager({
      logLevel: "INFO",
      concurrentLimit: parseInt(SessionManager.getWithFallback(UserSettings.ConcurrentLimit)),
      overwrite: SessionManager.getWithFallback(UserSettings.UploadOverwrite),
      dropZone: document.querySelector("body"),
      onToast: (type, msg) => {
        enqueueSnackbar(msg, { variant: type });
      },
      onDropOver: (_e) => {
        if (!uploadEnabled.current) {
          return;
        }
        dragCounter++;
        setDropBgOpen((value) => !value);
      },
      onDropLeave: (_e) => {
        if (!uploadEnabled.current) {
          return;
        }
        dragCounter--;
        setDropBgOpen((value) => !value);
      },
      onProactiveFileAdded: taskAdded(),
      onPoolEmpty: () => {
        setTimeout(() => {
          dispatch(refreshFileList(0));
          dispatch(updateUserCapacity(0));
          dispatch(bumpFileMutationVersion());
        }, 1000);
      },
    });
  }, [enqueueSnackbar, taskAdded, dispatch]);

  useEffect(() => {
    uploadManager.setPolicy(policy, path);
  }, [policy, path]);

  const handleUploaderError = useCallback(
    (e: any) => {
      if (e instanceof UploaderError) {
        enqueueSnackbar(e.Message(), { variant: "warning" });
      } else {
        enqueueSnackbar(t("uploader:unknownError", { msg: e.message }), {
          variant: "error",
        });
      }
    },
    [enqueueSnackbar, t],
  );

  const selectFile = useCallback(
    (path: string, type = SelectType.File, original?: Base) => {
      dispatch(openUploadTaskList());

      // eslint-disable-next-line no-unreachable
      uploadManager
        .select(path, type, original?.task)
        .then(taskAdded(original))
        .catch((e) => {
          handleUploaderError(e);
        });
    },
    [uploadManager, taskAdded, handleUploaderError, dispatch],
  );

  const getClipboardFileName = useCallback(
    (f: File) => {
      if (isGenericClipboardImageName(f.name, f.type)) {
        const defaultName = t("uploader.clipboardDefaultFileName", {
          date: dayjs().valueOf(),
        });
        const ext = resolveClipboardImageExtension(f.type);
        if (ext !== "png" && defaultName.toLowerCase().endsWith(".png")) {
          return `${defaultName.slice(0, -4)}.${ext}`;
        }
        return defaultName;
      }
      return f.name;
    },
    [t],
  );

  const addRawFiles = useCallback(
    (files: File[]) => {
      uploadManager.addRawFiles(files, getClipboardFileName).catch((e) => {
        handleUploaderError(e);
      });
    },
    [uploadManager, taskAdded, handleUploaderError, dispatch, getClipboardFileName],
  );

  useEffect(() => {
    const handleGlobalPaste = (e: ClipboardEvent) => {
      const guard = pasteGuardStateRef.current;
      const hasBlockingOverlay = hasActiveBlockingOverlay({
        globalState: guard.globalState,
        fileManagerMain: guard.fmMain,
      });

      const hasDriveClipboard = hasDriveClipboardItems(guard.globalState.fileClipboard);
      const baseAllowed = canHandleGlobalPaste({
        uploadEnabled: uploadEnabled.current || hasDriveClipboard,
        isHomeRoute: guard.isHomeRoute,
        uploadFromClipboardDialogOpen: guard.uploadFromClipboardDialogOpen,
        hasBlockingOverlay,
        defaultPrevented: e.defaultPrevented,
        target: e.target,
        activeElement: document.activeElement,
      });

      if (!baseAllowed || isEditableTarget(e.target) || isEditableTarget(document.activeElement)) {
        return;
      }

      const action = resolveGlobalPasteAction({
        uploadEnabled: uploadEnabled.current,
        clipboardData: e.clipboardData,
        fileClipboard: guard.globalState.fileClipboard,
      });

      if (action === "drive_paste") {
        e.preventDefault();
        dispatch(pasteFromClipboard(FileManagerIndex.main));
        return;
      }

      if (action === "upload_external" || action === "upload_text") {
        const files = extractClipboardFiles(e.clipboardData);
        if (files.length === 0) {
          return;
        }

        e.preventDefault();
        addRawFiles(files);
        enqueueSnackbar(t("uploader.clipboardPastedNotification", { num: files.length }), {
          variant: "info",
        });
      }
    };

    window.addEventListener("paste", handleGlobalPaste);
    return () => {
      window.removeEventListener("paste", handleGlobalPaste);
    };
  }, [addRawFiles, dispatch, enqueueSnackbar, t]);

  useEffect(() => {
    committedUploaders.current = uploaders;
  }, [uploaders]);

  useEffect(() => {
    const unfinished = uploadManager.resumeTasks();
    setUploaders((uploaders) => [
      ...uploaders,
      ...unfinished.filter((u) => uploaders.find((v) => v.key() === u.key()) === undefined),
    ]);
    let lastProgressStart = -1;
    const totalProgressCollector = setInterval(() => {
      const progress = {
        totalSize: 0,
        processedSize: 0,
        total: 0,
        processed: 0,
      };
      const tasks = committedUploaders.current;
      const ownerId = currentUploadReviewOwnerId();
      let count = 0;
      let reviewCount = 0;
      for (const u of tasks) {
        const reviewOwner = u.destinationCheckOwner();
        if (reviewOwner !== undefined) {
          if (reviewOwner !== ownerId) continue;
          // Unconfirmed writes stay discoverable after their transfer progress
          // leaves the active window, without changing that window's progress.
          reviewCount += 1;
        }
        if (u.id <= lastProgressStart) continue;
        if (reviewOwner === undefined) count += 1;
        progress.totalSize += u.task.size;
        progress.total += 1;

        if (u.status === Status.finished || u.status === Status.canceled || u.status === Status.error) {
          progress.processedSize += u.task.size;
          progress.processed += 1;
        }

        if (
          u.status === Status.added ||
          u.status === Status.initialized ||
          u.status === Status.queued ||
          u.status === Status.preparing ||
          u.status === Status.processing ||
          u.status === Status.finishing
        ) {
          progress.processedSize += u.progress ? u.progress.total.loaded : 0;
        }
      }
      if (progress.total > 0 && progress.processed === progress.total) {
        lastProgressStart = tasks[tasks.length - 1].id;
      }
      dispatch(
        setUploadProgress({
          progress,
          count,
          reviewTasks: ownerId !== undefined && reviewCount > 0 ? { ownerId, count: reviewCount } : undefined,
        }),
      );
    }, 2000);
    return () => clearInterval(totalProgressCollector);
  }, []);

  useEffect(() => {
    if (selectFileSignal && selectFileSignal > 0 && path) {
      selectFile(path);
    }
  }, [selectFileSignal]);

  useEffect(() => {
    if (selectFolderSignal && selectFolderSignal > 0 && path) {
      selectFile(path, SelectType.Directory);
    }
  }, [selectFolderSignal]);

  const deleteTask = useCallback((filter: (b: Base) => boolean) => {
    setUploaders((uploaders) => uploaders.filter(filter));
  }, []);

  return (
    <>
      <PasteUploadDialog onFilePasted={addRawFiles} />
      <DropFileBackground open={dropBgOpen} />
      <TaskList
        progress={totalProgress}
        uploadManager={uploadManager}
        taskList={uploaders}
        open={!!taskListOpen}
        onCancel={deleteTask}
        selectFile={selectFile}
        onClose={() => dispatch(closeUploadTaskList())}
        setUploaders={setUploaders}
      />
    </>
  );
};

export default Uploader;
