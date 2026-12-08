import { useAppDispatch, useAppSelector } from "../../redux/hooks.ts";
import { Badge, Box, IconButton, Tooltip } from "@mui/material";
import { useTranslation } from "react-i18next";
import UploadFilled from "../Icons/UploadFilled.tsx";
import { useCallback, useSyncExternalStore } from "react";
import { openUploadTaskList } from "../../redux/globalStateSlice.ts";
import SessionManager from "../../session";

export const currentUploadReviewOwnerId = (): string | undefined => {
  const login = SessionManager.currentLoginOrNull();
  return login?.signedOut ? undefined : login?.user.id;
};
const subscribeUploadReviewOwner = (listener: () => void) => SessionManager.subscribeReloadIdentity(listener);
export const useUploadReviewOwnerId = () => useSyncExternalStore(subscribeUploadReviewOwner, currentUploadReviewOwnerId);

export const TaskListIconButton = ({ reviewOnly = false }: { reviewOnly?: boolean }) => {
  const dispatch = useAppDispatch();
  const { t } = useTranslation();
  const regularCount = useAppSelector((state) => state.globalState.uploadTaskCount) ?? 0;
  const reviewTasks = useAppSelector((state) => state.globalState.uploadReviewTasks);
  const ownerId = useUploadReviewOwnerId();
  const reviewCount = reviewTasks && reviewTasks.ownerId === ownerId ? reviewTasks.count : 0;
  const queued = (reviewOnly ? 0 : regularCount) + reviewCount;

  const openList = useCallback(() => {
    dispatch(openUploadTaskList());
  }, [dispatch]);

  if (!queued) {
    return null;
  }

  return (
    <Box sx={{ position: "relative" }}>
      <Tooltip title={t("uploader.uploadList")} enterDelay={0}>
        <IconButton onClick={openList} size="large">
          <Badge
            sx={{ fontSize: (theme) => theme.typography.body2.fontSize }}
            badgeContent={queued}
            color={"secondary"}
          >
            <UploadFilled />
          </Badge>
        </IconButton>
      </Tooltip>
    </Box>
  );
};
