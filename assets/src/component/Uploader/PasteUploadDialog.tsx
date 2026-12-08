import { Box, DialogContent, styled, Typography } from "@mui/material";
import { useCallback, useEffect } from "react";
import { useTranslation } from "react-i18next";
import { setUploadFromClipboardDialog } from "../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../redux/hooks.ts";
import DraggableDialog from "../Dialogs/DraggableDialog.tsx";
import Clipboard from "../Icons/Clipboard.tsx";
import { extractClipboardFiles } from "./clipboardPaste.ts";

export interface PasteUploadDialogProps {
  onFilePasted: (files: File[]) => void;
}

export interface PasteTargetProps extends PasteUploadDialogProps {
  onClose: () => void;
}

const PasteTargetContainer = styled(Box)(({ theme }) => ({
  borderRadius: theme.shape.borderRadius,
  backgroundColor: theme.palette.mode === "light" ? theme.palette.grey[100] : theme.palette.grey[800],
  border: `1px dashed ${theme.palette.divider}`,
  display: "flex",
  justifyContent: "center",
  alignItems: "center",
  flexDirection: "column",
  padding: theme.spacing(2),
  color: theme.palette.text.secondary,
  textAlign: "center",
}));

const PasteTarget = ({ onFilePasted, onClose }: PasteTargetProps) => {
  const { t } = useTranslation();

  useEffect(() => {
    const pasteHandler = (e: ClipboardEvent) => {
      const files = extractClipboardFiles(e.clipboardData);
      if (files.length === 0) {
        return;
      }
      e.preventDefault();
      onFilePasted(files);
      onClose();
    };

    window.addEventListener("paste", pasteHandler);
    return () => {
      window.removeEventListener("paste", pasteHandler);
    };
  }, [onFilePasted, onClose]);

  return (
    <PasteTargetContainer sx={{ py: 5, mt: 0.5 }}>
      <Clipboard sx={{ fontSize: 56, color: "primary.main", opacity: 0.85 }} />
      <Typography variant="subtitle2" color="text.primary" sx={{ pt: 1.5 }}>
        {t("uploader.pasteFilesHere")}
      </Typography>
      <Typography variant="caption" color="text.secondary" sx={{ pt: 0.5 }}>
        {t("uploader.clipboardPasteHint")}
      </Typography>
    </PasteTargetContainer>
  );
};

export default function PasteUploadDialog({ onFilePasted }: PasteUploadDialogProps) {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const open = useAppSelector((state) => state.globalState.uploadFromClipboardDialogOpen);

  const onClose = useCallback(() => {
    dispatch(setUploadFromClipboardDialog(false));
  }, [dispatch]);

  return (
    <DraggableDialog
      title={t("uploader.uploadFromClipboard")}
      dialogProps={{
        fullWidth: true,
        maxWidth: "xs",
        open: !!open,
        onClose,
      }}
    >
      <DialogContent>
        <PasteTarget onClose={onClose} onFilePasted={onFilePasted} />
      </DialogContent>
    </DraggableDialog>
  );
}
