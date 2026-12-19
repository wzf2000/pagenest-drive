import { Box, Chip, IconButton, Skeleton, Tooltip, Typography } from "@mui/material";
import { useTranslation } from "react-i18next";
import { FileResponse, FileType, Metadata } from "../../../api/explorer.ts";
import { closeShareReadme, closeSidebar, setQuickLook } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { canToggleStar, openFile, toggleStarredFiles } from "../../../redux/thunks/file.ts";
import { fileExtension, sizeToString } from "../../../util";
import Dismiss from "../../Icons/Dismiss.tsx";
import Eye from "../../Icons/Eye.tsx";
import Open from "../../Icons/Open.tsx";
import StarFilled from "../../Icons/StarFilled.tsx";
import StarOutlined from "../../Icons/StarOutlined.tsx";
import { isFileStarred } from "../../Pages/Knowledge/knowledgeLogic.ts";
import { DisplayOption } from "../ContextMenu/useActionDisplayOpt.ts";
import { FileManagerIndex } from "../FileManager.tsx";
import FileIcon from "../Explorer/FileIcon.tsx";

export interface HeaderProps {
  target: FileResponse | undefined | null;
  variant?: "readme";
  inPhotoViewer?: boolean;
  displayOptions?: DisplayOption;
}
const Header = ({ target, variant, inPhotoViewer, displayOptions }: HeaderProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();

  const kindLabel =
    target?.type === FileType.folder
      ? t("application:fileManager.folder")
      : (target ? fileExtension(target.name) : "")?.toUpperCase() || t("application:fileManager.file");

  return (
    <Box
      sx={{
        display: "flex",
        alignItems: "flex-start",
        p: 2,
        pb: 1.5,
        borderBottom: "1px solid",
        borderColor: "divider",
        flexShrink: 0,
      }}
    >
      {target !== null && (
        <FileIcon
          sx={{ p: 0 }}
          loading={target == undefined}
          file={target}
          type={target?.type}
          hideShareBadge={Boolean(target?.shared && !target?.metadata?.[Metadata.share_redirect])}
        />
      )}
      {target !== null && (
        <Box sx={{ flexGrow: 1, minWidth: 0, ml: 1.5 }}>
          <Typography
            color="textPrimary"
            sx={{ overflowWrap: "anywhere", wordBreak: "normal", fontWeight: 600 }}
            variant={"subtitle2"}
          >
            {target && target.name}
            {!target && <Skeleton variant={"text"} width={96} />}
          </Typography>
          {target && variant !== "readme" && (
            <Box sx={{ display: "flex", alignItems: "center", gap: 0.75, mt: 0.5, flexWrap: "wrap" }}>
              <Chip
                size="small"
                label={kindLabel}
                sx={{
                  height: 20,
                  fontSize: "0.6875rem",
                  fontWeight: 600,
                  letterSpacing: "0.03em",
                  bgcolor: "action.hover",
                }}
              />
              {target.type === FileType.file && (
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{ fontVariantNumeric: "tabular-nums" }}
                >
                  {sizeToString(target.size)}
                </Typography>
              )}
            </Box>
          )}
        </Box>
      )}
      <Box sx={{ display: "flex", alignItems: "center", gap: 0.25, ml: 0.5, flexShrink: 0 }}>
        {target && variant !== "readme" && !inPhotoViewer && canToggleStar([target]) && (
          <Tooltip
            title={`${
              isFileStarred(target)
                ? t("application:knowledge.unstarAction", { defaultValue: "Remove Star" })
                : t("application:knowledge.starAction", { defaultValue: "Star" })
            } (S)`}
          >
            <IconButton
              size="small"
              aria-label={
                isFileStarred(target)
                  ? t("application:knowledge.unstarAction", { defaultValue: "Remove Star" })
                  : t("application:knowledge.starAction", { defaultValue: "Star" })
              }
              onClick={() => dispatch(toggleStarredFiles(FileManagerIndex.main, [target]))}
            >
              {isFileStarred(target) ? (
                <StarFilled fontSize="small" sx={{ color: "warning.main" }} />
              ) : (
                <StarOutlined fontSize="small" />
              )}
            </IconButton>
          </Tooltip>
        )}
        {target && variant !== "readme" && !inPhotoViewer && target.type === FileType.file && (
          <Tooltip title={`${t("application:fileManager.quickLook")} (Space)`}>
            <IconButton
              size="small"
              aria-label={t("application:fileManager.quickLook")}
              onClick={() => dispatch(setQuickLook({ open: true, file: target }))}
            >
              <Eye fontSize="small" />
            </IconButton>
          </Tooltip>
        )}
        {target &&
          variant !== "readme" &&
          !inPhotoViewer &&
          (target.type === FileType.folder || displayOptions?.showOpen) && (
            <Tooltip title={t("application:fileManager.open")}>
              <IconButton
                size="small"
                aria-label={t("application:fileManager.open")}
                onClick={() => dispatch(openFile(FileManagerIndex.main, target))}
              >
                <Open fontSize="small" />
              </IconButton>
            </Tooltip>
          )}
        <Tooltip title={t("application:fileManager.closeInspector")}>
          <IconButton
            onClick={() => {
              dispatch(variant == "readme" ? closeShareReadme() : closeSidebar());
            }}
            aria-label={t("application:fileManager.closeInspector")}
            size={"small"}
          >
            <Dismiss fontSize={"small"} />
          </IconButton>
        </Tooltip>
      </Box>
    </Box>
  );
};

export default Header;
