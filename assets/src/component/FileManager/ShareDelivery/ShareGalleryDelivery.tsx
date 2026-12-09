import { alpha, Box, Chip, IconButton, Paper, Stack, Tooltip, Typography, useTheme } from "@mui/material";
import { useCallback, useContext, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileResponse, FileType } from "../../../api/explorer.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { downloadSingleFile } from "../../../redux/thunks/download.ts";
import { loadFileThumb } from "../../../redux/thunks/file.ts";
import { navigateToPath } from "../../../redux/thunks/filemanager.ts";
import { openViewers } from "../../../redux/thunks/viewer.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { fileExtension, sizeToString } from "../../../util";
import Download from "../../Icons/Download.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import ImageOutlined from "../../Icons/ImageOutlined.tsx";
import { FileManagerIndex } from "../FileManager.tsx";
import { FmIndexContext } from "../FmIndexContext.tsx";
import { isImageFilename } from "../Dialogs/Share/shareDeliveryLogic.ts";

const GalleryCard = ({
  file,
  fmIndex,
  onOpen,
  onDownload,
}: {
  file: FileResponse;
  fmIndex: number;
  onOpen: (f: FileResponse) => void;
  onDownload: (f: FileResponse) => void;
}) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const [thumbSrc, setThumbSrc] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    dispatch(loadFileThumb(fmIndex, file))
      .then((src) => {
        if (!cancelled && src) {
          setThumbSrc(src);
        }
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [dispatch, fmIndex, file]);

  return (
    <Paper
      elevation={0}
      onClick={() => onOpen(file)}
      sx={{
        cursor: "pointer",
        overflow: "hidden",
        borderRadius: "10px",
        border: `1px solid ${tokens.border}`,
        bgcolor: tokens.surface,
        transition: "transform 0.15s ease, border-color 0.15s ease",
        "&:hover": {
          borderColor: tokens.primary,
          "& .gallery-caption": {
            bgcolor: tokens.sageHover,
          },
        },
      }}
    >
      <Box
        sx={{
          aspectRatio: "4 / 3",
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
          bgcolor: tokens.surfaceSubtle,
          overflow: "hidden",
          position: "relative",
        }}
      >
        {thumbSrc ? (
          <Box
            component="img"
            src={thumbSrc}
            alt={file.name}
            loading="lazy"
            sx={{ width: "100%", height: "100%", objectFit: "cover" }}
          />
        ) : (
          <ImageOutlined sx={{ fontSize: 36, color: "text.secondary" }} />
        )}
      </Box>
      <Stack
        className="gallery-caption"
        direction="row"
        alignItems="center"
        justifyContent="space-between"
        spacing={1}
        sx={{ px: 1.5, py: 1, borderTop: `1px solid ${tokens.border}` }}
      >
        <Box sx={{ minWidth: 0 }}>
          <Typography variant="body2" fontWeight={500} noWrap>
            {file.name}
          </Typography>
          <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
            {sizeToString(file.size)}
          </Typography>
        </Box>
        <Tooltip title={t("application:fileManager.download")}>
          <IconButton
            size="small"
            onClick={(e) => {
              e.stopPropagation();
              onDownload(file);
            }}
          >
            <Download fontSize="small" />
          </IconButton>
        </Tooltip>
      </Stack>
    </Paper>
  );
};

const ShareGalleryDelivery = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const fmIndex = useContext(FmIndexContext);
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const files = useAppSelector((state) => state.fileManager[fmIndex]?.list?.files ?? []);

  const { folders, images, others } = useMemo(() => {
    const f: FileResponse[] = [];
    const img: FileResponse[] = [];
    const oth: FileResponse[] = [];
    for (const item of files) {
      if (item.type === FileType.folder) {
        f.push(item);
      } else if (isImageFilename(item.name)) {
        img.push(item);
      } else {
        oth.push(item);
      }
    }
    return { folders: f, images: img, others: oth };
  }, [files]);

  const handleOpenFile = useCallback(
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
    <Box data-pagenest-delivery-mode="gallery" sx={{ p: { xs: 1.5, sm: 2.5 }, minHeight: "100%" }}>
      <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 2 }}>
        <Stack direction="row" spacing={1} alignItems="center">
          <Chip
            size="small"
            label={t("application:shareDelivery.modes.gallery")}
            sx={{
              bgcolor: alpha(tokens.primary, 0.12),
              color: tokens.primary,
              fontWeight: 600,
            }}
          />
          <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
            {t("application:shareDelivery.galleryCount", { count: images.length })}
          </Typography>
        </Stack>
      </Stack>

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

      {images.length > 0 && (
        <Box
          sx={{
            display: "grid",
            gridTemplateColumns: {
              xs: "repeat(1, minmax(0, 1fr))",
              sm: "repeat(2, minmax(0, 1fr))",
              md: "repeat(3, minmax(0, 1fr))",
              lg: "repeat(4, minmax(0, 1fr))",
            },
            gap: 2,
          }}
        >
          {images.map((img) => (
            <GalleryCard
              key={img.id}
              file={img}
              fmIndex={fmIndex}
              onOpen={handleOpenFile}
              onDownload={handleDownload}
            />
          ))}
        </Box>
      )}

      {others.length > 0 && (
        <Box sx={{ mt: images.length > 0 ? 3 : 0 }}>
          <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 1, fontWeight: 600 }}>
            {t("application:shareDelivery.otherFiles")}
          </Typography>
          <Stack spacing={1}>
            {others.map((file) => (
              <Paper
                key={file.id}
                elevation={0}
                onClick={() => handleOpenFile(file)}
                sx={{
                  p: 1.25,
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  cursor: "pointer",
                  border: `1px solid ${tokens.border}`,
                  borderRadius: "8px",
                  "&:hover": { bgcolor: tokens.sageHover },
                }}
              >
                <Typography variant="body2" noWrap>
                  {file.name}
                </Typography>
                <Stack direction="row" spacing={1} alignItems="center">
                  <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {sizeToString(file.size)}
                  </Typography>
                  <IconButton
                    size="small"
                    onClick={(e) => {
                      e.stopPropagation();
                      handleDownload(file);
                    }}
                  >
                    <Download fontSize="small" />
                  </IconButton>
                </Stack>
              </Paper>
            ))}
          </Stack>
        </Box>
      )}
    </Box>
  );
};

export default ShareGalleryDelivery;
