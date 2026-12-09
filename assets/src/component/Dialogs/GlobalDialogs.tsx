import { useAppSelector } from "../../redux/hooks.ts";
import PinToSidebar from "../FileManager/Dialogs/PinToSidebar.tsx";
import CreateFileRequestDialog from "../FileManager/Dialogs/FileRequests/CreateFileRequestDialog.tsx";
import FilingRulesDialog from "../FileManager/Dialogs/FilingRulesDialog.tsx";
import BatchDownloadLog from "./BatchDownloadLog.tsx";
import Confirmation from "./Confirmation.tsx";
import SelectOption from "./SelectOption.tsx";

const GlobalDialogs = () => {
  const selectOptionOpen = useAppSelector((state) => state.globalState.selectOptionDialogOpen);
  const batchDownloadLogOpen = useAppSelector((state) => state.globalState.batchDownloadLogDialogOpen);
  const createFileRequestOpen = useAppSelector((state) => state.globalState.createFileRequestDialogOpen);
  const filingRulesOpen = useAppSelector((state) => state.globalState.filingRulesDialogOpen);
  return (
    <>
      <Confirmation />
      <PinToSidebar />
      {batchDownloadLogOpen != undefined && <BatchDownloadLog />}
      {selectOptionOpen != undefined && <SelectOption />}
      {createFileRequestOpen != undefined && <CreateFileRequestDialog />}
      {filingRulesOpen != undefined && <FilingRulesDialog />}
    </>
  );
};

export default GlobalDialogs;
