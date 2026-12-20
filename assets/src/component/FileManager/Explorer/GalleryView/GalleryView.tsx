import { Box, Chip, ImageList, Typography } from "@mui/material";
import React, { useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useAppSelector } from "../../../../redux/hooks.ts";
import { mergeRefs } from "../../../../util";
import DndWrappedFile from "../../Dnd/DndWrappedFile.tsx";
import { FmIndexContext } from "../../FmIndexContext.tsx";
import { FmFile, loadingPlaceHolderNumb } from "../GridView/GridView.tsx";
import {
  buildGalleryExifFacets,
  EMPTY_GALLERY_EXIF_FILTER,
  filterGalleryFilesByExif,
  hasActiveGalleryExifFilter,
  type GalleryExifFilter,
} from "../photoExifFilter.ts";
import { useKeyboardScrollIntoView } from "../useKeyboardScrollIntoView.ts";
import GalleryImage from "./GalleryImage.tsx";

const GalleryView = React.forwardRef(
  (
    {
      ...rest
    }: {
      [key: string]: any;
    },
    ref,
  ) => {
    const { t } = useTranslation("application");
    const containerRef = useRef<HTMLElement>();
    const fmIndex = useContext(FmIndexContext);
    const [boxHeight, setBoxHeight] = useState(0);
    const [col, setCol] = useState(0);
    const [exifFilter, setExifFilter] = useState<GalleryExifFilter>(EMPTY_GALLERY_EXIF_FILTER);

    const files = useAppSelector((state) => state.fileManager[fmIndex].list?.files);
    const pagination = useAppSelector((state) => state.fileManager[fmIndex].list?.pagination);
    const search_params = useAppSelector((state) => state.fileManager[fmIndex]?.search_params);
    const galleryWidth = useAppSelector((state) => state.fileManager[fmIndex].galleryWidth);

    const mergedRef = useCallback(
      (val: any) => {
        mergeRefs(containerRef, ref)(val);
      },
      [containerRef, ref],
    );
    useKeyboardScrollIntoView(containerRef, fmIndex);

    const facets = useMemo(() => buildGalleryExifFacets(files), [files]);
    const filterActive = hasActiveGalleryExifFilter(exifFilter);

    useEffect(() => {
      if (!facets.hasExif && filterActive) {
        setExifFilter(EMPTY_GALLERY_EXIF_FILTER);
      }
    }, [facets.hasExif, filterActive]);

    const list = useMemo(() => {
      const list: FmFile[] = [];
      if (!files) {
        return list;
      }

      const sourceFiles = filterActive ? filterGalleryFilesByExif(files, exifFilter) : files;
      sourceFiles.forEach((file) => {
        list.push(file);
      });

      // Add loading placeholder if there is next page and no local filter hides items
      if (!filterActive && pagination && pagination.next_token && files.length > 0) {
        for (let i = 0; i < loadingPlaceHolderNumb; i++) {
          const id = `loadingPlaceholder-${pagination.next_token}-${i}`;
          list.push({
            ...files[0],
            path: files[0].path + "/" + id,
            id: `loadingPlaceholder-${pagination.next_token}-${i}`,
            first: i == 0,
            placeholder: true,
          });
        }
      }
      return list;
    }, [files, pagination, search_params, filterActive, exifFilter]);

    const resizeGallery = useCallback(
      (containerWidth: number, boxSize: number) => {
        const boxCount = Math.floor(containerWidth / boxSize);
        const newCols = Math.max(1, boxCount);
        const boxHeight = containerWidth / newCols;
        setBoxHeight(boxHeight);
        setCol(newCols);
      },
      [setBoxHeight, setCol],
    );

    useEffect(() => {
      if (!containerRef.current) return;
      const resizeObserver = new ResizeObserver(() => {
        const containerWidth = containerRef.current?.clientWidth ?? 100;
        resizeGallery(containerWidth, galleryWidth);
      });
      resizeObserver.observe(containerRef.current);
      return () => resizeObserver.disconnect(); // clean up
    }, [galleryWidth]);

    return (
      <Box ref={mergedRef} component={"div"} {...rest}>
        {facets.hasExif && (
          <Box
            data-pagenest-exif-filter-bar="true"
            sx={{
              display: "flex",
              alignItems: "center",
              flexWrap: "wrap",
              gap: 0.75,
              px: 1.5,
              py: 1,
              mb: 0.5,
              borderBottom: "1px solid",
              borderColor: "divider",
              bgcolor: "background.paper",
            }}
          >
            {facets.cameras.length > 0 && (
              <Box sx={{ display: "inline-flex", alignItems: "center", gap: 0.5, flexWrap: "wrap" }}>
                <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 600 }}>
                  {t("photoPro.filterCamera", { defaultValue: "Camera" })}
                </Typography>
                {facets.cameras.map((cam) => {
                  const selected = exifFilter.camera === cam.value;
                  return (
                    <Chip
                      key={`cam-${cam.value}`}
                      size="small"
                      clickable
                      variant={selected ? "filled" : "outlined"}
                      color={selected ? "primary" : "default"}
                      label={`${cam.label} (${cam.count})`}
                      onClick={() =>
                        setExifFilter((prev) => ({ ...prev, camera: selected ? "" : cam.value }))
                      }
                      sx={{ height: 24, fontSize: "0.72rem", fontVariantNumeric: "tabular-nums" }}
                    />
                  );
                })}
              </Box>
            )}

            {facets.cameras.length > 0 && facets.years.length > 0 && (
              <Box
                sx={{
                  width: "1px",
                  height: 18,
                  bgcolor: "divider",
                  flexShrink: 0,
                  display: { xs: "none", sm: "block" },
                }}
              />
            )}

            {facets.years.length > 0 && (
              <Box sx={{ display: "inline-flex", alignItems: "center", gap: 0.5, flexWrap: "nowrap", flexShrink: 0 }}>
                <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 600 }}>
                  {t("photoPro.filterYear", { defaultValue: "Year" })}
                </Typography>
                {facets.years.map((yr) => {
                  const selected = exifFilter.year === yr.value;
                  return (
                    <Chip
                      key={`yr-${yr.value}`}
                      size="small"
                      clickable
                      variant={selected ? "filled" : "outlined"}
                      color={selected ? "primary" : "default"}
                      label={`${yr.label}`}
                      onClick={() =>
                        setExifFilter((prev) => ({ ...prev, year: selected ? "" : yr.value }))
                      }
                      sx={{ height: 24, fontSize: "0.72rem", fontVariantNumeric: "tabular-nums" }}
                    />
                  );
                })}
              </Box>
            )}

            {(facets.cameras.length > 0 || facets.years.length > 0) && facets.focalRanges.length > 0 && (
              <Box
                sx={{
                  width: "1px",
                  height: 18,
                  bgcolor: "divider",
                  flexShrink: 0,
                  display: { xs: "none", sm: "block" },
                }}
              />
            )}

            {facets.focalRanges.length > 0 && (
              <Box sx={{ display: "inline-flex", alignItems: "center", gap: 0.5, flexWrap: "wrap" }}>
                <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 600 }}>
                  {t("photoPro.filterFocal", { defaultValue: "Focal" })}
                </Typography>
                {facets.focalRanges.map((fr) => {
                  const selected = exifFilter.focalRange === fr.value;
                  return (
                    <Chip
                      key={`fr-${fr.value}`}
                      size="small"
                      clickable
                      variant={selected ? "filled" : "outlined"}
                      color={selected ? "primary" : "default"}
                      label={fr.label}
                      onClick={() =>
                        setExifFilter((prev) => ({ ...prev, focalRange: selected ? "" : fr.value }))
                      }
                      sx={{ height: 24, fontSize: "0.72rem", fontVariantNumeric: "tabular-nums" }}
                    />
                  );
                })}
              </Box>
            )}

            <Box sx={{ ml: "auto", display: "flex", alignItems: "center", gap: 0.75 }}>
              <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                {t("photoPro.filterCount", {
                  matched: filterActive ? list.length : facets.totalImages,
                  total: facets.totalImages,
                  defaultValue: "{{matched}} / {{total}}",
                })}
              </Typography>
              {filterActive && (
                <Chip
                  size="small"
                  clickable
                  variant="outlined"
                  label={t("photoPro.filterReset", { defaultValue: "Reset" })}
                  onClick={() => setExifFilter(EMPTY_GALLERY_EXIF_FILTER)}
                  sx={{ height: 22, fontSize: "0.7rem" }}
                />
              )}
            </Box>
          </Box>
        )}
        <ImageList
          gap={2}
          cols={col}
          rowHeight={boxHeight}
          sx={{
            overflow: "hidden",
            margin: 0,
          }}
        >
          {boxHeight > 0 &&
            list.map((file, index) => (
              <DndWrappedFile
                key={file.id}
                boxHeight={boxHeight}
                component={GalleryImage}
                search={search_params}
                index={index}
                showThumb={true}
                file={file}
              />
            ))}
        </ImageList>
      </Box>
    );
  },
);

export default GalleryView;
