import {
  Box,
  Button,
  Chip,
  DialogContent,
  Divider,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useTheme,
} from "@mui/material";
import React, { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { getPageNestTokens, PAGENEST_MONO_FONT_FAMILY } from "../../../theme/pagenestTheme.ts";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import Download from "../../Icons/Download.tsx";
import ShieldFilled from "../../Icons/ShieldFilled.tsx";
import { DecryptedVaultItem, parseSafeMarkdownBlocks, VaultPreviewKind } from "./vaultLogic.ts";

export interface VaultPreviewPayload {
  item: DecryptedVaultItem;
  kind: VaultPreviewKind;
  blobUrl: string | null;
  textContent: string | null;
}

interface VaultPreviewDialogProps {
  preview: VaultPreviewPayload | null;
  onClose: () => void;
  onDownload: (item: DecryptedVaultItem) => void;
}

const VaultPreviewDialog: React.FC<VaultPreviewDialogProps> = ({ preview, onClose, onDownload }) => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const [mdMode, setMdMode] = useState<"rendered" | "raw">("rendered");

  const blocks = useMemo(() => {
    if (!preview || preview.kind !== "markdown" || preview.textContent === null) {
      return [];
    }
    return parseSafeMarkdownBlocks(preview.textContent);
  }, [preview]);

  return (
    <DraggableDialog
      title={
        preview ? (
          <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
            <Typography variant="subtitle1" fontWeight={600} noWrap>
              {preview.item.name}
            </Typography>
            <Chip
              size="small"
              icon={<ShieldFilled sx={{ fontSize: "14px !important" }} />}
              label={t("vault.previewTitlePrefix")}
              sx={{ height: 22, fontSize: "0.7rem", flexShrink: 0 }}
            />
          </Stack>
        ) : (
          ""
        )
      }
      showActions
      showCancel
      hideOk
      cancelText="common:close"
      secondaryAction={
        preview ? (
          <Stack direction="row" spacing={1} alignItems="center">
            <Button
              size="small"
              variant="outlined"
              startIcon={<Download fontSize="small" />}
              onClick={() => onDownload(preview.item)}
            >
              {t("vault.previewDownloadPlain")}
            </Button>
            {preview.kind === "markdown" && (
              <ToggleButtonGroup
                size="small"
                exclusive
                value={mdMode}
                onChange={(_e, next) => {
                  if (next) setMdMode(next);
                }}
              >
                <ToggleButton value="rendered" sx={{ py: 0.35, px: 1.25, fontSize: "0.75rem" }}>
                  {t("vault.previewRenderedToggle")}
                </ToggleButton>
                <ToggleButton value="raw" sx={{ py: 0.35, px: 1.25, fontSize: "0.75rem" }}>
                  {t("vault.previewRawToggle")}
                </ToggleButton>
              </ToggleButtonGroup>
            )}
          </Stack>
        ) : undefined
      }
      dialogProps={{
        open: Boolean(preview),
        onClose,
        fullWidth: true,
        maxWidth: "md",
      }}
    >
      <DialogContent>
        {preview?.kind === "image" && preview.blobUrl && (
          <Box sx={{ textAlign: "center", py: 1 }}>
            <Box
              component="img"
              src={preview.blobUrl}
              alt={preview.item.name}
              sx={{
                maxWidth: "100%",
                maxHeight: "70vh",
                borderRadius: "8px",
                border: `1px solid ${tokens.border}`,
              }}
            />
          </Box>
        )}

        {preview?.kind === "pdf" && preview.blobUrl && (
          <Box
            component="iframe"
            title={preview.item.name}
            src={preview.blobUrl}
            sx={{
              width: "100%",
              height: "70vh",
              border: `1px solid ${tokens.border}`,
              borderRadius: "8px",
              bgcolor: tokens.surface,
            }}
          />
        )}

        {preview?.kind === "video" && preview.blobUrl && (
          <Box sx={{ textAlign: "center" }}>
            <Box
              component="video"
              controls
              src={preview.blobUrl}
              sx={{ width: "100%", maxHeight: "68vh", borderRadius: "8px", bgcolor: "#000" }}
            />
          </Box>
        )}

        {preview?.kind === "audio" && preview.blobUrl && (
          <Box sx={{ py: 3 }}>
            <Box component="audio" controls src={preview.blobUrl} sx={{ width: "100%" }} />
          </Box>
        )}

        {preview?.kind === "markdown" && preview.textContent !== null && mdMode === "rendered" && (
          <Box
            sx={{
              p: 2.5,
              maxHeight: "65vh",
              overflow: "auto",
              bgcolor: tokens.canvas,
              border: `1px solid ${tokens.border}`,
              borderRadius: "8px",
            }}
          >
            <Stack spacing={1.5}>
              {blocks.map((blk, idx) => {
                if (blk.kind === "heading") {
                  const variant = blk.level === 1 ? "h5" : blk.level === 2 ? "h6" : "subtitle1";
                  return (
                    <Typography key={idx} variant={variant} fontWeight={700}>
                      {blk.text}
                    </Typography>
                  );
                }
                if (blk.kind === "code") {
                  return (
                    <Box
                      key={idx}
                      component="pre"
                      sx={{
                        p: 1.5,
                        m: 0,
                        overflow: "auto",
                        bgcolor: tokens.surfaceSubtle,
                        border: `1px solid ${tokens.border}`,
                        borderRadius: "6px",
                        fontFamily: PAGENEST_MONO_FONT_FAMILY,
                        fontSize: "0.82rem",
                      }}
                    >
                      {blk.text}
                    </Box>
                  );
                }
                if (blk.kind === "quote") {
                  return (
                    <Box
                      key={idx}
                      sx={{
                        pl: 1.75,
                        py: 0.25,
                        borderLeft: `3px solid ${tokens.primary}`,
                        color: tokens.textSecondary,
                      }}
                    >
                      <Typography variant="body2" sx={{ whiteSpace: "pre-wrap" }}>
                        {blk.text}
                      </Typography>
                    </Box>
                  );
                }
                if (blk.kind === "list") {
                  return (
                    <Box key={idx} component="ul" sx={{ m: 0, pl: 2.75 }}>
                      {blk.items.map((li, j) => (
                        <Typography key={j} component="li" variant="body2" sx={{ mb: 0.4 }}>
                          {li}
                        </Typography>
                      ))}
                    </Box>
                  );
                }
                if (blk.kind === "hr") {
                  return <Divider key={idx} />;
                }
                return (
                  <Typography key={idx} variant="body2" sx={{ lineHeight: 1.7 }}>
                    {blk.text}
                  </Typography>
                );
              })}
            </Stack>
          </Box>
        )}

        {((preview?.kind === "markdown" && mdMode === "raw") || preview?.kind === "text") &&
          preview.textContent !== null && (
            <Box
              component="pre"
              sx={{
                p: 2,
                m: 0,
                maxHeight: "65vh",
                overflow: "auto",
                bgcolor: tokens.canvas,
                border: `1px solid ${tokens.border}`,
                borderRadius: "8px",
                fontFamily: PAGENEST_MONO_FONT_FAMILY,
                fontSize: "0.84rem",
                whiteSpace: "pre-wrap",
                wordBreak: "break-word",
              }}
            >
              {preview.textContent}
            </Box>
          )}

        {preview?.kind === "unsupported" && (
          <Box sx={{ py: 4, textAlign: "center" }}>
            <Typography variant="body2" color="text.secondary">
              {t("vault.previewUnsupported")}
            </Typography>
          </Box>
        )}
      </DialogContent>
    </DraggableDialog>
  );
};

export default VaultPreviewDialog;
