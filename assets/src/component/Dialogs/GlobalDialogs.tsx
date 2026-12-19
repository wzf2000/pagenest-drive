import { useAppSelector } from "../../redux/hooks.ts";
import PinToSidebar from "../FileManager/Dialogs/PinToSidebar.tsx";
import CreateFileRequestDialog from "../FileManager/Dialogs/FileRequests/CreateFileRequestDialog.tsx";
import FilingRulesDialog from "../FileManager/Dialogs/FilingRulesDialog.tsx";
import FolderPresetDialog from "../FileManager/Dialogs/FolderPresetDialog.tsx";
import BatchDownloadLog from "./BatchDownloadLog.tsx";
import Confirmation from "./Confirmation.tsx";
import SelectOption from "./SelectOption.tsx";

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
      {createFileRequestOpen != undefined && <CreateFileRequestDialog />}
      {filingRulesOpen != undefined && <FilingRulesDialog />}
      {folderPresetOpen != undefined && <FolderPresetDialog />}
    </>
  );
};

export default GlobalDialogs;
