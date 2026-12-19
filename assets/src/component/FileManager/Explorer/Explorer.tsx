import { Box, useMediaQuery, useTheme } from "@mui/material";
import React, { RefCallback, useCallback, useContext, useEffect, useMemo } from "react";
import { CSSTransition, SwitchTransition } from "react-transition-group";
import { useAreaSelection } from "../../../hooks/areaSelection.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { ConfigLoadState } from "../../../redux/siteConfigSlice.ts";
import { openEmptyContextMenu } from "../../../redux/thunks/filemanager.ts";
import { loadSiteConfig } from "../../../redux/thunks/site.ts";
import CircularProgress from "../../Common/CircularProgress.tsx";
import "../../Common/FadeTransition.css";
import { RadiusFrame } from "../../Frame/RadiusFrame.tsx";
import ExplorerError from "./ExplorerError.tsx";
import GridView, { FmFile } from "./GridView/GridView.tsx";

import { Layouts } from "../../../redux/fileManagerSlice.ts";
import { SearchParam } from "../../../util/uri.ts";
import { FileManagerIndex } from "../FileManager.tsx";
import { FmIndexContext } from "../FmIndexContext.tsx";
import EmptyFileList, { SearchLimitReached } from "./EmptyFileList.tsx";
import FileClipboardPill from "../FileClipboardPill.tsx";
import BookshelfView from "./BookshelfView.tsx";
import ColumnsView from "./ColumnsView/ColumnsView.tsx";
import FolderBanner from "./FolderBanner.tsx";
import GalleryView from "./GalleryView/GalleryView.tsx";
import { ListViewColumn } from "./ListView/Column.tsx";
import ListView from "./ListView/ListView.tsx";
import PhotoTimelineScrubber from "./PhotoTimelineScrubber.tsx";
import SingleFileView from "./SingleFileView.tsx";
import ShareGalleryDelivery from "../ShareDelivery/ShareGalleryDelivery.tsx";
import ShareReadingDelivery from "../ShareDelivery/ShareReadingDelivery.tsx";
import { useActiveShareDelivery } from "../ShareDelivery/useActiveShareDelivery.ts";
import WatermarkOverlay from "../ShareDelivery/WatermarkOverlay.tsx";

export const ExplorerPage = {
  Error: 1,
  Loading: 2,
  GridView: 0,
  SingleFileView: 3,
  Empty: 4,
  ListView: 5,
  GalleryView: 6,
  BookshelfView: 7,
  ColumnsView: 8,
};

export interface FileBlockProps {
  showThumb?: boolean;
  file: FmFile;
  isDragging?: boolean;
  isDropOver?: boolean;
  dragRef?: RefCallback<any>;
  index?: number;
  search?: SearchParam;
  columns?: ListViewColumn[];
  boxHeight?: number;
}

const Explorer = () => {
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isTouch = useMediaQuery("(pointer: coarse)");
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const fmIndex = useContext(FmIndexContext);
  const loading = useAppSelector((state) => state.fileManager[fmIndex].loading);
  const error = useAppSelector((state) => state.fileManager[fmIndex].error);
  const showError = useAppSelector((state) => state.fileManager[fmIndex].showError);
  const singleFileView = useAppSelector((state) => state.fileManager[fmIndex].list?.single_file_view);
  const explorerConfigLoading = useAppSelector((state) => state.siteConfig.explorer.loaded);
  const files = useAppSelector((state) => state.fileManager[fmIndex].list?.files);
  const purePath = useAppSelector((state) => state.fileManager[fmIndex].pure_path);
  const recursion_limit_reached = useAppSelector((state) => state.fileManager[fmIndex].list?.recursion_limit_reached);
  const layout = useAppSelector((state) => state.fileManager[fmIndex].layout);
  const { isShare, delivery } = useActiveShareDelivery(fmIndex);

  const selectContainerRef = React.useRef<HTMLElement | null>(null);

  useEffect(() => {
    dispatch(loadSiteConfig("explorer"));
  }, []);

  const index = useMemo(() => {
    if (showError) {
      return ExplorerPage.Error;
    } else if (
      explorerConfigLoading == ConfigLoadState.NotLoaded ||
      (loading && !(layout === Layouts.columns && Boolean(purePath)))
    ) {
      return ExplorerPage.Loading;
    } else {
      if (files?.length === 0 && layout !== Layouts.columns) {
        return ExplorerPage.Empty;
      }

      if (singleFileView && fmIndex == FileManagerIndex.main) {
        return ExplorerPage.SingleFileView;
      }

      switch (layout) {
        case Layouts.grid:
          return ExplorerPage.GridView;
        case Layouts.list:
          return ExplorerPage.ListView;
        case Layouts.gallery:
          return ExplorerPage.GalleryView;
        case Layouts.bookshelf:
          return ExplorerPage.BookshelfView;
        case Layouts.columns:
          return ExplorerPage.ColumnsView;
        default:
          return ExplorerPage.GridView;
      }
    }
  }, [loading, showError, explorerConfigLoading, singleFileView, fmIndex, files?.length, layout, purePath]);

  const enableAreaSelection = index == ExplorerPage.GridView;

  const [handleMouseDown, handleMouseUp, handleMouseMove] = useAreaSelection(
    selectContainerRef,
    fmIndex,
    enableAreaSelection,
  );

  const onContextMenu = useCallback(
    (e: React.MouseEvent<HTMLElement>) => {
      if (index == ExplorerPage.Error || index == ExplorerPage.Loading) return;
      dispatch(openEmptyContextMenu(fmIndex, e));
    },
    [dispatch, index],
  );

  return (
    <Box sx={{ position: "relative", display: "flex", flexGrow: 1, minWidth: 0, minHeight: 0 }}>
      <RadiusFrame
        withBorder={!isMobile}
        square={isMobile}
        sx={{ flexGrow: 1, minWidth: 0, overflow: "auto", scrollbarGutter: "stable", position: "relative" }}
        ref={selectContainerRef}
        onContextMenu={onContextMenu}
        onMouseDown={isMobile || isTouch ? undefined : handleMouseDown}
        onMouseUp={isMobile || isTouch ? undefined : handleMouseUp}
        onMouseMove={isMobile || isTouch ? undefined : handleMouseMove}
      >
      {index !== ExplorerPage.Error && index !== ExplorerPage.Loading && fmIndex == FileManagerIndex.main && !isShare && (
        <FolderBanner />
      )}
      <SwitchTransition>
        <CSSTransition
          timeout={500}
          addEndListener={(node, done) => node.addEventListener("transitionend", done, false)}
          classNames="fade"
          key={`${index}-${isShare ? delivery?.delivery_mode || "default" : "normal"}`}
        >
          <Box sx={{ height: "100%" }}>
            {index == ExplorerPage.Error && <ExplorerError error={error} />}
            {index == ExplorerPage.Loading && (
              <Box
                sx={{
                  height: "100%",
                  display: "flex",
                  justifyContent: "center",
                  alignItems: "center",
                }}
              >
                <CircularProgress />
              </Box>
            )}
            {index !== ExplorerPage.Error &&
              index !== ExplorerPage.Loading &&
              index !== ExplorerPage.Empty &&
              fmIndex == FileManagerIndex.main &&
              isShare &&
              delivery?.delivery_mode === "gallery" && <ShareGalleryDelivery />}
            {index !== ExplorerPage.Error &&
              index !== ExplorerPage.Loading &&
              index !== ExplorerPage.Empty &&
              fmIndex == FileManagerIndex.main &&
              isShare &&
              delivery?.delivery_mode === "reading" && <ShareReadingDelivery />}
            {!(
              index !== ExplorerPage.Error &&
              index !== ExplorerPage.Loading &&
              index !== ExplorerPage.Empty &&
              fmIndex == FileManagerIndex.main &&
              isShare &&
              (delivery?.delivery_mode === "gallery" || delivery?.delivery_mode === "reading")
            ) && (
              <>
                {index == ExplorerPage.GridView && <GridView />}
                {index == ExplorerPage.SingleFileView && <SingleFileView />}
                {index == ExplorerPage.Empty && <EmptyFileList />}
                {index == ExplorerPage.ListView && <ListView />}
                {index == ExplorerPage.GalleryView && <GalleryView />}
                {index == ExplorerPage.BookshelfView && <BookshelfView />}
                {index == ExplorerPage.ColumnsView && <ColumnsView />}
              </>
            )}
            {recursion_limit_reached &&
              (index == ExplorerPage.GridView ||
                index == ExplorerPage.GalleryView ||
                index == ExplorerPage.BookshelfView) && (
              <Box sx={{ px: 2, pb: 1 }}>
                <SearchLimitReached />
              </Box>
            )}
          </Box>
        </CSSTransition>
      </SwitchTransition>
      {fmIndex == FileManagerIndex.main &&
        isShare &&
        delivery?.watermark_enabled &&
        delivery.rendered_watermark && <WatermarkOverlay text={delivery.rendered_watermark} />}
      </RadiusFrame>
      {fmIndex === FileManagerIndex.main && <FileClipboardPill />}
      {index !== ExplorerPage.Error &&
        index !== ExplorerPage.Loading &&
        index !== ExplorerPage.Empty &&
        index !== ExplorerPage.ColumnsView &&
        fmIndex === FileManagerIndex.main &&
        !isShare && (
          <PhotoTimelineScrubber fmIndex={fmIndex} scrollContainerRef={selectContainerRef} />
        )}
    </Box>
  );
};

export default Explorer;
