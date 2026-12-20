import { lazy, Suspense } from "react";
import DeleteConfirmation from "./DeleteConfirmation.tsx";
import AggregatedErrorDetail from "../../Dialogs/AggregatedErrorDetail.tsx";
import LockConflictDetails from "./LockConflictDetails.tsx";
import Rename from "./Rename.tsx";
import PathSelection from "./PathSelection.tsx";
import Tags from "./Tags.tsx";
import ChangeIcon from "./ChangeIcon.tsx";
import ShareDialog from "./Share/ShareDialog.tsx";
import VersionControl from "./VersionControl.tsx";
import ManageShares from "./Share/ManageShares.tsx";
import StaleVersionConfirm from "./StaleVersionConfirm.tsx";
import SaveAs from "./SaveAs.tsx";
import OpenWith from "./OpenWith.tsx";
import CreateNew from "./CreateNew.tsx";
import { useAppSelector } from "../../../redux/hooks.ts";

const Photopea = lazy(() => import("../../Viewers/Photopea/Photopea.tsx"));
const Wopi = lazy(() => import("../../Viewers/Wopi.tsx"));
const CodeViewer = lazy(() => import("../../Viewers/CodeViewer/CodeViewer.tsx"));
const DrawIOViewer = lazy(() => import("../../Viewers/DrawIO/DrawIOViewer.tsx"));
const MarkdownViewer = lazy(() => import("../../Viewers/MarkdownEditor/MarkdownViewer.tsx"));
const VideoViewer = lazy(() => import("../../Viewers/Video/VideoViewer.tsx"));
const PdfViewer = lazy(() => import("../../Viewers/PdfViewer.tsx"));
const CustomViewer = lazy(() => import("../../Viewers/CustomViewer.tsx"));
const EpubViewer = lazy(() => import("../../Viewers/EpubViewer/EpubViewer.tsx"));
const ExcalidrawViewer = lazy(() => import("../../Viewers/Excalidraw/ExcalidrawViewer.tsx"));
const CreateArchive = lazy(() => import("./CreateArchive.tsx"));
const ExtractArchive = lazy(() => import("./ExtractArchive.tsx"));
const CreateRemoteDownload = lazy(() => import("./CreateRemoteDownload.tsx"));
const AdvanceSearch = lazy(() => import("../Search/AdvanceSearch/AdvanceSearch.tsx"));
const ColumnSetting = lazy(() => import("../Explorer/ListView/ColumnSetting.tsx"));
const DirectLinks = lazy(() => import("./DirectLinks.tsx"));
const DirectLinksControl = lazy(() => import("./DirectLinksControl.tsx"));
const BatchRenameDialog = lazy(() => import("./BatchRenameDialog.tsx"));
const BatchImageOptimizeDialog = lazy(() => import("./BatchImageOptimizeDialog.tsx"));

const Dialogs = () => {
  const showCreateArchive = useAppSelector((state) => state.globalState.createArchiveDialogOpen);
  const showExtractArchive = useAppSelector((state) => state.globalState.extractArchiveDialogOpen);
  const showRemoteDownload = useAppSelector((state) => state.globalState.remoteDownloadDialogOpen);
  const showAdvancedSearch = useAppSelector((state) => state.globalState.advanceSearchOpen);
  const showListViewColumnSetting = useAppSelector((state) => state.globalState.listViewColumnSettingDialogOpen);
  const directLink = useAppSelector((state) => state.globalState.directLinkDialogOpen);
  const directLinkManagement = useAppSelector((state) => state.globalState.directLinkManagementDialogOpen);
  const batchRenameOpen = useAppSelector((state) => state.globalState.batchRenameDialogOpen);
  const batchImageOptimizeOpen = useAppSelector((state) => state.globalState.batchImageOptimizeDialogOpen);

  const photopeaViewer = useAppSelector((state) => state.globalState.photopeaViewer);
  const wopiViewer = useAppSelector((state) => state.globalState.wopiViewer);
  const codeViewer = useAppSelector((state) => state.globalState.codeViewer);
  const drawIOViewer = useAppSelector((state) => state.globalState.drawIOViewer);
  const markdownViewer = useAppSelector((state) => state.globalState.markdownViewer);
  const videoViewer = useAppSelector((state) => state.globalState.videoViewer);
  const pdfViewer = useAppSelector((state) => state.globalState.pdfViewer);
  const customViewer = useAppSelector((state) => state.globalState.customViewer);
  const epubViewer = useAppSelector((state) => state.globalState.epubViewer);
  const excalidrawViewer = useAppSelector((state) => state.globalState.excalidrawViewer);

  return (
    <>
      <CreateNew />
      <DeleteConfirmation />
      <AggregatedErrorDetail />
      <LockConflictDetails />
      <Rename />
      <PathSelection />
      <Tags />
      <ChangeIcon />
      <ShareDialog />
      <VersionControl />
      <ManageShares />
      <StaleVersionConfirm />
      <SaveAs />
      <OpenWith />
      <Suspense fallback={null}>
        {photopeaViewer != undefined && <Photopea />}
        {wopiViewer != undefined && <Wopi />}
        {codeViewer != undefined && <CodeViewer />}
        {drawIOViewer != undefined && <DrawIOViewer />}
        {markdownViewer != undefined && <MarkdownViewer />}
        {videoViewer != undefined && <VideoViewer />}
        {pdfViewer != undefined && <PdfViewer />}
        {customViewer != undefined && <CustomViewer />}
        {epubViewer != undefined && <EpubViewer />}
        {showCreateArchive != undefined && <CreateArchive />}
        {showExtractArchive != undefined && <ExtractArchive />}
        {showRemoteDownload != undefined && <CreateRemoteDownload />}
        {showAdvancedSearch != undefined && <AdvanceSearch />}
        {showListViewColumnSetting != undefined && <ColumnSetting />}
        {directLink != undefined && <DirectLinks />}
        {excalidrawViewer != undefined && <ExcalidrawViewer />}
        {directLinkManagement != undefined && <DirectLinksControl />}
        {batchRenameOpen != undefined && <BatchRenameDialog />}
        {batchImageOptimizeOpen != undefined && <BatchImageOptimizeDialog />}
      </Suspense>
    </>
  );
};

export default Dialogs;
