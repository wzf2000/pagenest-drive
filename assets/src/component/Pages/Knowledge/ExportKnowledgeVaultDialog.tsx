import {
  alpha,
  Box,
  Button,
  Checkbox,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormControlLabel,
  FormLabel,
  IconButton,
  Radio,
  RadioGroup,
  Stack,
  TextField,
  Typography,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { downloadKnowledgeVaultZip } from "../../../api/extKnowledgeExport.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { sizeToString } from "../../../util";
import Archive from "../../Icons/Archive.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import {
  buildExportVaultPayload,
  isInvalidExportFolderPrefix,
  KnowledgeExportScope,
} from "./knowledgeExportLogic.ts";

export interface ExportKnowledgeVaultDialogProps {
  open: boolean;
  onClose: () => void;
}

const ExportKnowledgeVaultDialog: React.FC<ExportKnowledgeVaultDialogProps> = ({ open, onClose }) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const [scope, setScope] = useState<KnowledgeExportScope>("all");
  const [pathPrefix, setPathPrefix] = useState("/Research");
  const [includeHighlights, setIncludeHighlights] = useState(true);
  const [includeMOC, setIncludeMOC] = useState(true);
  const [includeGraph, setIncludeGraph] = useState(true);
  const [exporting, setExporting] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setErrorMsg(null);
    }
  }, [open]);

  const folderInvalid = scope === "folder" && isInvalidExportFolderPrefix(pathPrefix);

  const handleExport = async () => {
    if (exporting || folderInvalid) {
      return;
    }
    setErrorMsg(null);
    setExporting(true);
    try {
      const payload = buildExportVaultPayload({
        scope,
        pathPrefix,
        includeHighlights,
        includeMOC,
        includeGraph,
      });
      const res = await dispatch(downloadKnowledgeVaultZip(payload));
      enqueueSnackbar({
        message: t("knowledgeExport.successToast", {
          defaultValue: "Exported {{notes}} notes ({{size}}) to {{filename}}",
          notes: res.notesCount,
          size: sizeToString(res.sizeBytes),
          filename: res.filename,
        }),
        variant: "success",
      });
      onClose();
    } catch (err) {
      const msg =
        err instanceof Error && err.message
          ? err.message
          : t("knowledgeExport.failedToast", { defaultValue: "Failed to export knowledge vault" });
      setErrorMsg(msg);
      enqueueSnackbar({ message: msg, variant: "error" });
    } finally {
      setExporting(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={() => {
        if (!exporting) onClose();
      }}
      maxWidth="sm"
      fullWidth
      aria-labelledby="export-knowledge-vault-title"
    >
      <DialogTitle
        id="export-knowledge-vault-title"
        sx={{
          pb: 1.5,
          borderBottom: `1px solid ${tokens.border}`,
          display: "flex",
          alignItems: "center",
          gap: 1.25,
        }}
      >
        <Box
          sx={{
            width: 34,
            height: 34,
            borderRadius: 1.75,
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            bgcolor: alpha(tokens.primary, 0.12),
            color: tokens.primary,
            flexShrink: 0,
          }}
        >
          <Archive fontSize="small" />
        </Box>
        <Box sx={{ minWidth: 0, flex: 1 }}>
          <Typography variant="subtitle1" fontWeight={600} lineHeight={1.25}>
            {t("knowledgeExport.dialogTitle", { defaultValue: "Export Portable Knowledge Vault (.zip)" })}
          </Typography>
          <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 0.25 }}>
            {t("knowledgeExport.dialogSubtitle", {
              defaultValue: "Zero-lock-in Obsidian & Markdown archive. Zero-knowledge /vault and trash are always excluded.",
            })}
          </Typography>
        </Box>
        <IconButton
          size="small"
          aria-label={t("common:close", { defaultValue: "Close" })}
          disabled={exporting}
          onClick={onClose}
          sx={{ alignSelf: "flex-start", color: "text.secondary" }}
        >
          <Dismiss fontSize="small" />
        </IconButton>
      </DialogTitle>

      <DialogContent sx={{ pt: "20px !important" }}>
        <Stack spacing={2.5}>
          <FormControl component="fieldset">
            <FormLabel
              component="legend"
              sx={{ fontSize: "0.78rem", fontWeight: 600, mb: 0.5, color: "text.secondary" }}
            >
              {t("knowledgeExport.scopeLabel", { defaultValue: "Export Scope" })}
            </FormLabel>
            <RadioGroup
              value={scope}
              onChange={(e) => {
                setScope(e.target.value as KnowledgeExportScope);
                setErrorMsg(null);
              }}
            >
              <FormControlLabel
                value="all"
                control={<Radio size="small" />}
                label={
                  <Box>
                    <Typography variant="body2" fontWeight={500}>
                      {t("knowledgeExport.scopeAll", { defaultValue: "All Markdown notes" })}
                    </Typography>
                    <Typography variant="caption" color="text.secondary">
                      {t("knowledgeExport.scopeAllDesc", {
                        defaultValue: "Preserve original folder hierarchy across your Drive.",
                      })}
                    </Typography>
                  </Box>
                }
                sx={{ alignItems: "flex-start", mb: 0.75 }}
              />
              <FormControlLabel
                value="starred"
                control={<Radio size="small" />}
                label={
                  <Box>
                    <Typography variant="body2" fontWeight={500}>
                      {t("knowledgeExport.scopeStarred", { defaultValue: "Starred notes only" })}
                    </Typography>
                    <Typography variant="caption" color="text.secondary">
                      {t("knowledgeExport.scopeStarredDesc", {
                        defaultValue: "Export only notes marked with a star (ext:starred).",
                      })}
                    </Typography>
                  </Box>
                }
                sx={{ alignItems: "flex-start", mb: 0.75 }}
              />
              <FormControlLabel
                value="folder"
                control={<Radio size="small" />}
                label={
                  <Box>
                    <Typography variant="body2" fontWeight={500}>
                      {t("knowledgeExport.scopeFolder", { defaultValue: "Specific folder prefix" })}
                    </Typography>
                    <Typography variant="caption" color="text.secondary">
                      {t("knowledgeExport.scopeFolderDesc", {
                        defaultValue: "Limit the archive to notes and highlights inside one folder.",
                      })}
                    </Typography>
                  </Box>
                }
                sx={{ alignItems: "flex-start" }}
              />
            </RadioGroup>
          </FormControl>

          {scope === "folder" && (
            <TextField
              size="small"
              fullWidth
              label={t("knowledgeExport.folderPrefixLabel", { defaultValue: "Folder path prefix" })}
              placeholder="/Research"
              value={pathPrefix}
              onChange={(e) => {
                setPathPrefix(e.target.value);
                setErrorMsg(null);
              }}
              error={folderInvalid}
              helperText={
                folderInvalid
                  ? t("knowledgeExport.folderPrefixInvalid", {
                      defaultValue: "Enter a valid folder path (cannot be empty, contain '..', or target /vault).",
                    })
                  : t("knowledgeExport.folderPrefixHint", {
                      defaultValue: "Example: /Research or /Books/2026",
                    })
              }
              InputProps={{ sx: { fontFamily: "monospace", fontSize: "0.85rem" } }}
            />
          )}

          <Box
            sx={{
              p: 1.75,
              borderRadius: 2,
              border: `1px solid ${tokens.border}`,
              bgcolor: tokens.surfaceSubtle,
            }}
          >
            <Typography variant="caption" fontWeight={600} color="text.secondary" sx={{ display: "block", mb: 0.75 }}>
              {t("knowledgeExport.extrasLabel", { defaultValue: "Include Companion Artifacts" })}
            </Typography>
            <Stack spacing={0.25}>
              <FormControlLabel
                control={
                  <Checkbox
                    size="small"
                    checked={includeHighlights}
                    onChange={(e) => setIncludeHighlights(e.target.checked)}
                  />
                }
                label={
                  <Typography variant="body2">
                    {t("knowledgeExport.includeHighlights", {
                      defaultValue: "Reading highlights & notes (Reading-Highlights/ with YAML Frontmatter)",
                    })}
                  </Typography>
                }
              />
              <FormControlLabel
                control={
                  <Checkbox size="small" checked={includeMOC} onChange={(e) => setIncludeMOC(e.target.checked)} />
                }
                label={
                  <Typography variant="body2">
                    {t("knowledgeExport.includeMOC", {
                      defaultValue: "README-MOC.md index (stats, starred, continue reading, orphans)",
                    })}
                  </Typography>
                }
              />
              <FormControlLabel
                control={
                  <Checkbox size="small" checked={includeGraph} onChange={(e) => setIncludeGraph(e.target.checked)} />
                }
                label={
                  <Typography variant="body2">
                    {t("knowledgeExport.includeGraph", {
                      defaultValue: "knowledge-graph.json (bi-directional link topology)",
                    })}
                  </Typography>
                }
              />
            </Stack>
          </Box>

          <Typography variant="caption" color="text.secondary">
            {t("knowledgeExport.limitsNote", {
              defaultValue: "Safety limits: up to 1,000 Markdown files and 200 MiB uncompressed data per export.",
            })}
          </Typography>

          {errorMsg && (
            <Typography variant="body2" color="error" role="alert">
              {errorMsg}
            </Typography>
          )}
        </Stack>
      </DialogContent>

      <DialogActions sx={{ px: 3, py: 2, borderTop: `1px solid ${tokens.border}` }}>
        <Button onClick={onClose} disabled={exporting} color="inherit" size="small">
          {t("common:cancel", { defaultValue: "Cancel" })}
        </Button>
        <Button
          variant="contained"
          disableElevation
          size="small"
          disabled={exporting || folderInvalid}
          onClick={() => void handleExport()}
          startIcon={exporting ? <CircularProgress size={14} color="inherit" /> : <Archive fontSize="small" />}
          data-testid="confirm-export-vault"
        >
          {exporting
            ? t("knowledgeExport.exportingBtn", { defaultValue: "Streaming ZIP…" })
            : t("knowledgeExport.confirmBtn", { defaultValue: "Download .zip" })}
        </Button>
      </DialogActions>
    </Dialog>
  );
};

export default ExportKnowledgeVaultDialog;
