import {
  alpha,
  Box,
  Button,
  Chip,
  CircularProgress,
  Divider,
  Paper,
  Stack,
  Typography,
  useTheme,
} from "@mui/material";
import { useCallback, useContext, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileEntityUrl } from "../../../api/api.ts";
import { FileResponse, FileType } from "../../../api/explorer.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { downloadSingleFile } from "../../../redux/thunks/download.ts";
import { navigateToPath } from "../../../redux/thunks/filemanager.ts";
import { openViewers } from "../../../redux/thunks/viewer.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { fileExtension, sizeToString } from "../../../util";
import Book from "../../Icons/Book.tsx";
import Download from "../../Icons/Download.tsx";
import Eye from "../../Icons/Eye.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import { FileManagerIndex } from "../FileManager.tsx";
import { FmIndexContext } from "../FmIndexContext.tsx";
import { fileExtensionLower, isReadingDocumentFilename } from "../Dialogs/Share/shareDeliveryLogic.ts";

const INLINE_TEXT_EXTS = new Set(["md", "markdown", "txt", "log", "json", "yaml", "yml", "csv"]);
const MAX_INLINE_BYTES = 512 * 1024;

const ShareReadingDelivery = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const fmIndex = useContext(FmIndexContext);
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const files = useAppSelector((state) => state.fileManager[fmIndex]?.list?.files ?? []);

  const { folders, docs } = useMemo(() => {
    const f: FileResponse[] = [];
    const d: FileResponse[] = [];
    for (const item of files) {
      if (item.type === FileType.folder) {
        f.push(item);
      } else {
        d.push(item);
      }
    }
    d.sort((a, b) => {
      const ar = isReadingDocumentFilename(a.name) ? 0 : 1;
      const br = isReadingDocumentFilename(b.name) ? 0 : 1;
      return ar - br;
    });
    return { folders: f, docs: d };
  }, [files]);

  const [selectedDocId, setSelectedDocId] = useState<string | null>(null);
  const activeDoc = useMemo(
    () => docs.find((d) => d.id === selectedDocId) ?? docs[0] ?? null,
    [docs, selectedDocId],
  );

  const [content, setContent] = useState<string | null>(null);
  const [loadingText, setLoadingText] = useState(false);

  const activeExt = fileExtensionLower(activeDoc?.name);
  const canRenderInline = Boolean(
    activeDoc && INLINE_TEXT_EXTS.has(activeExt) && (activeDoc.size ?? 0) <= MAX_INLINE_BYTES,
  );

  useEffect(() => {
    if (!activeDoc || !canRenderInline) {
      setContent(null);
      return;
    }
    let cancelled = false;
    setLoadingText(true);
    dispatch(getFileEntityUrl({ uris: [activeDoc.path], download: false }))
      .then(async (urlRes) => {
        const url = urlRes.urls?.[0]?.url;
        if (!url || cancelled) return;
        const resp = await fetch(url);
        if (!resp.ok || cancelled) return;
        const txt = await resp.text();
        if (!cancelled) {
          setContent(txt);
        }
      })
      .catch(() => {
        if (!cancelled) setContent(null);
      })
      .finally(() => {
        if (!cancelled) setLoadingText(false);
      });
    return () => {
      cancelled = true;
    };
  }, [dispatch, activeDoc?.id, activeDoc?.path, canRenderInline]);

  const handleOpenViewer = useCallback(
    (file: FileResponse) => {
      const ext = fileExtension(file.name) ?? "";
      dispatch(openViewers(FileManagerIndex.main, file, file.size, ext));
    },
    [dispatch],
  );

  const handleDownload = useCallback(
    (file: FileResponse) => {
      dispatch(downloadSingleFile(file));
    },
    [dispatch],
  );

  return (
    <Box
      data-pagenest-delivery-mode="reading"
      sx={{
        p: { xs: 1.5, sm: 3 },
        minHeight: "100%",
        bgcolor: tokens.canvas,
      }}
    >
      <Box sx={{ maxWidth: 780, mx: "auto" }}>
        {folders.length > 0 && (
          <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap sx={{ mb: 2 }}>
            {folders.map((folder) => (
              <Chip
                key={folder.id}
                icon={<FolderOutlined fontSize="small" />}
                label={folder.name}
                clickable
                variant="outlined"
                onClick={() => dispatch(navigateToPath(fmIndex, folder.path))}
              />
            ))}
          </Stack>
        )}

        {docs.length > 1 && (
          <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap sx={{ mb: 2 }}>
            {docs.map((doc) => {
              const selected = activeDoc?.id === doc.id;
              return (
                <Chip
                  key={doc.id}
                  label={doc.name}
                  clickable
                  variant={selected ? "filled" : "outlined"}
                  color={selected ? "primary" : "default"}
                  onClick={() => setSelectedDocId(doc.id)}
                />
              );
            })}
          </Stack>
        )}

        {activeDoc && (
          <Paper
            elevation={0}
            sx={{
              p: { xs: 2.5, sm: 4 },
              borderRadius: "12px",
              border: `1px solid ${tokens.border}`,
              bgcolor: tokens.surface,
            }}
          >
            <Stack
              direction={{ xs: "column", sm: "row" }}
              spacing={1.5}
              alignItems={{ xs: "flex-start", sm: "center" }}
              justifyContent="space-between"
              sx={{ mb: 2.5 }}
            >
              <Box sx={{ minWidth: 0 }}>
                <Chip
                  size="small"
                  icon={<Book fontSize="small" />}
                  label={t("application:shareDelivery.modes.reading")}
                  sx={{
                    mb: 1,
                    bgcolor: alpha(tokens.primary, 0.12),
                    color: tokens.primary,
                    fontWeight: 600,
                  }}
                />
                <Typography variant="h5" fontWeight={700} sx={{ wordBreak: "break-word" }}>
                  {activeDoc.name}
                </Typography>
                <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                  {sizeToString(activeDoc.size)}
                </Typography>
              </Box>

              <Stack direction="row" spacing={1} flexShrink={0}>
                <Button
                  size="small"
                  variant="outlined"
                  startIcon={<Eye fontSize="small" />}
                  onClick={() => handleOpenViewer(activeDoc)}
                >
                  {t("application:shareDelivery.openFullReader")}
                </Button>
                <Button
                  size="small"
                  variant="contained"
                  disableElevation
                  startIcon={<Download fontSize="small" />}
                  onClick={() => handleDownload(activeDoc)}
                >
                  {t("application:fileManager.download")}
                </Button>
              </Stack>
            </Stack>

            <Divider sx={{ mb: 3 }} />

            {loadingText ? (
              <Box sx={{ py: 6, textAlign: "center" }}>
                <CircularProgress size={28} />
              </Box>
            ) : content !== null ? (
              <Box
                sx={{
                  maxWidth: "68ch",
                  mx: "auto",
                  fontFamily:
                    activeExt === "md" || activeExt === "markdown"
                      ? '"Newsreader", "Noto Serif SC", Georgia, serif'
                      : "inherit",
                  fontSize: "1.03rem",
                  lineHeight: 1.78,
                  color: tokens.textPrimary,
                  whiteSpace: "pre-wrap",
                  wordBreak: "break-word",
                }}
              >
                {content}
              </Box>
            ) : (
              <Box sx={{ py: 4, textAlign: "center" }}>
                <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
                  {t("application:shareDelivery.readingPreviewPrompt")}
                </Typography>
                <Button
                  variant="contained"
                  disableElevation
                  startIcon={<Eye fontSize="small" />}
                  onClick={() => handleOpenViewer(activeDoc)}
                >
                  {t("application:shareDelivery.openFullReader")}
                </Button>
              </Box>
            )}
          </Paper>
        )}
      </Box>
    </Box>
  );
};

export default ShareReadingDelivery;
