import { lazy, Suspense } from "react";
import { useAppSelector } from "../../redux/hooks.ts";
import PinToSidebar from "../FileManager/Dialogs/PinToSidebar.tsx";
import BatchDownloadLog from "./BatchDownloadLog.tsx";
import Confirmation from "./Confirmation.tsx";
import SelectOption from "./SelectOption.tsx";

const CreateFileRequestDialog = lazy(() => import("../FileManager/Dialogs/FileRequests/CreateFileRequestDialog.tsx"));
const FilingRulesDialog = lazy(() => import("../FileManager/Dialogs/FilingRulesDialog.tsx"));
const FolderPresetDialog = lazy(() => import("../FileManager/Dialogs/FolderPresetDialog.tsx"));

const GlobalDialogs = () => {
  const selectOptionOpen = useAppSelector((state) => state.globalState.selectOptionDialogOpen);
  const batchDownloadLogOpen = useAppSelector((state) => state.globalState.batchDownloadLogDialogOpen);
  const createFileRequestOpen = useAppSelector((state) => state.globalState.createFileRequestDialogOpen);
  const filingRulesOpen = useAppSelector((state) => state.globalState.filingRulesDialogOpen);
  const folderPresetOpen = useAppSelector((state) => state.globalState.folderPresetDialogOpen);
  return (
    <>
      <Confirmation />
      <PinToSidebar />
      {batchDownloadLogOpen != undefined && <BatchDownloadLog />}
      {selectOptionOpen != undefined && <SelectOption />}
      {createFileRequestOpen != undefined && (
        <Suspense fallback={null}>
          <CreateFileRequestDialog />
        </Suspense>
      )}
      {filingRulesOpen != undefined && (
        <Suspense fallback={null}>
          <FilingRulesDialog />
        </Suspense>
      )}
      {folderPresetOpen != undefined && (
        <Suspense fallback={null}>
          <FolderPresetDialog />
        </Suspense>
      )}
    </>
  );
};

export default GlobalDialogs;
