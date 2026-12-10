import { Box, Button, Chip, Collapse, Dialog, DialogProps, Divider, IconButton, useMediaQuery, useTheme } from "@mui/material";
import React, { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileResponse, Metadata } from "../../api/explorer.ts";
import FacebookCircularProgress from "../Common/CircularProgress.tsx";
import { NoWrapTypography } from "../Common/StyledComponents.tsx";
import { StyledDialogTitle } from "../Dialogs/DraggableDialog.tsx";
import FileIcon from "../FileManager/Explorer/FileIcon.tsx";
import Dismiss from "../Icons/Dismiss.tsx";
import FullScreenMaximize from "../Icons/FullScreenMaximize.tsx";
import FullScreenMinimize from "../Icons/FullScreenMinimize.tsx";
import { useAppSelector } from "../../redux/hooks.ts";
import { findLoadedShareInfoForUri } from "../FileManager/Dialogs/Share/shareDeliveryLogic.ts";
import WatermarkOverlay from "../FileManager/ShareDelivery/WatermarkOverlay.tsx";

export interface ViewerDialogProps {
  file?: FileResponse;
  readOnly?: boolean;
  fullScreen?: boolean;
  actions?: React.ReactNode;
  fullScreenToggle?: boolean;
  dialogProps: DialogProps;
  loading?: boolean;
  children?: React.ReactNode;
  toggleFullScreen?: () => void;
  immersiveMobile?: boolean;
  chromeHidden?: boolean;
  onChromeHiddenChange?: (hidden: boolean) => void;
}

export const ViewerLoading = ({ minHeight = "calc(100vh - 200px)" }: { minHeight?: string }) => (
  <Box
    sx={{
      width: "100%",
      height: "100%",
      border: "none",
      minHeight,
      display: "flex",
      justifyContent: "center",
      alignItems: "center",
    }}
  >
    <FacebookCircularProgress />
  </Box>
);

const ViewerDialog = (props: ViewerDialogProps) => {
  const { t } = useTranslation();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const [fullScreen, setFullScreen] = useState(props.fullScreen || isMobile);
  const [internalChromeHidden, setInternalChromeHidden] = useState(false);
  const chromeHidden = props.chromeHidden ?? internalChromeHidden;
  const setChromeHidden = useCallback(
    (next: boolean) => {
      if (props.onChromeHiddenChange) {
        props.onChromeHiddenChange(next);
      } else {
        setInternalChromeHidden(next);
      }
    },
    [props.onChromeHiddenChange],
  );
  useEffect(() => {
    if (!props.dialogProps.open) {
      setChromeHidden(false);
    }
  }, [props.dialogProps.open, setChromeHidden]);
  const showImmersiveHidden = Boolean(props.immersiveMobile && isMobile && chromeHidden);
  const shareInfoMap = useAppSelector((state) => state.globalState.shareInfo);
  const watermarkText = React.useMemo(() => {
    const share = findLoadedShareInfoForUri(shareInfoMap, props.file?.path);
    if (share?.delivery?.watermark_enabled && share.delivery.rendered_watermark) {
      return share.delivery.rendered_watermark;
    }
    return undefined;
  }, [shareInfoMap, props.file?.path]);
  const onClose = useCallback(() => {
    props.dialogProps.onClose && props.dialogProps.onClose({}, "backdropClick");
  }, [props.dialogProps.onClose]);
  return (
    <Dialog
      fullScreen={fullScreen}
      {...props.dialogProps}
      onClose={props.loading ? undefined : props.dialogProps.onClose}
    >
      <Collapse in={!showImmersiveHidden} unmountOnExit={false}>
        <Box>
          <StyledDialogTitle sx={{ py: "8px", px: "14px", flexWrap: isMobile ? "wrap" : "nowrap", gap: isMobile ? 0.75 : 0 }} id="draggable-dialog-title">
            {props.actions && props.actions}
            <Box sx={{ display: "flex", alignItems: "center", minWidth: 0 }}>
              <FileIcon
                variant={"default"}
                file={props.file}
                hideShareBadge={Boolean(props.file?.shared && !props.file?.metadata?.[Metadata.share_redirect])}
                sx={{ px: 0, py: 0, pt: 0.5, mr: 1 }}
                fontSize={"small"}
              />
              <NoWrapTypography variant={"subtitle2"}>{props.file?.name}</NoWrapTypography>
              {props.readOnly && <Chip size="small" sx={{ ml: 1 }} label={t("fileManager.readOnly")} />}
            </Box>
            <Box sx={{ display: "flex" }}>
              {props.immersiveMobile && isMobile && (
                <Button
                  size="small"
                  variant="text"
                  onClick={() => setChromeHidden(true)}
                  sx={{ minWidth: 0, px: 0.75, fontSize: "0.72rem", textTransform: "none" }}
                >
                  {t("reading.immersiveHide", { defaultValue: "Focus" })}
                </Button>
              )}
              {props.fullScreenToggle && !isMobile && (
                <IconButton
                  onClick={() => {
                    props.toggleFullScreen ? props.toggleFullScreen() : setFullScreen((s) => !s);
                  }}
                >
                  {fullScreen ? <FullScreenMinimize fontSize={"small"} /> : <FullScreenMaximize fontSize={"small"} />}
                </IconButton>
              )}
              <IconButton disabled={props.loading} onClick={onClose}>
                <Dismiss fontSize={"small"} />
              </IconButton>
            </Box>
          </StyledDialogTitle>
          <Divider />
        </Box>
      </Collapse>
      {showImmersiveHidden && (
        <Box
          sx={{
            position: "fixed",
            top: 10,
            right: 12,
            zIndex: 40,
            display: "flex",
            gap: 0.75,
          }}
        >
          <Button
            size="small"
            variant="contained"
            disableElevation
            onClick={() => setChromeHidden(false)}
            sx={{
              borderRadius: 99,
              px: 1.5,
              py: 0.4,
              fontSize: "0.75rem",
              textTransform: "none",
              opacity: 0.9,
            }}
          >
            {t("reading.immersiveShow", { defaultValue: "Controls" })}
          </Button>
        </Box>
      )}
      {props.children}
      {watermarkText && <WatermarkOverlay text={watermarkText} zIndex={25} />}
    </Dialog>
  );
};

export default ViewerDialog;
