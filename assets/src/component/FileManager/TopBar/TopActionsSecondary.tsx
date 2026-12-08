import { alpha, styled, Tooltip } from "@mui/material";
import { bindMenu, bindTrigger, usePopupState } from "material-ui-popup-state/hooks";
import { useContext, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { closeSidebar, setSidebar } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { refreshFileList } from "../../../redux/thunks/filemanager.ts";
import ArrowSync from "../../Icons/ArrowSync.tsx";
import Info from "../../Icons/Info.tsx";
import MoreHorizontal from "../../Icons/MoreHorizontal.tsx";
import { FileManagerIndex } from "../FileManager.tsx";
import { FmIndexContext } from "../FmIndexContext.tsx";
import MoreActionMenu from "./MoreActionMenu.tsx";
import { ActionButton, ActionButtonGroup } from "./TopActions.tsx";

const SpinArrowSync = styled(ArrowSync)(() => ({
  "@keyframes spin": {
    from: {
      transform: "rotate(0deg)",
    },
    to: {
      transform: "rotate(360deg)",
    },
  },
}));

const TopActionsSecondary = () => {
  const { t } = useTranslation();
  const fmIndex = useContext(FmIndexContext);
  const dispatch = useAppDispatch();
  const [loading, setLoading] = useState(false);
  const sidebarOpen = useAppSelector((state) => state.globalState.sidebarOpen);
  const selected = useAppSelector((state) => state.fileManager[fmIndex]?.selected);
  const parent = useAppSelector((state) => state.fileManager[fmIndex]?.list?.parent);

  const inspectorTarget = useMemo(() => {
    const selectedFiles = selected ? Object.values(selected) : [];
    return selectedFiles[0] ?? parent;
  }, [selected, parent]);

  const toggleInspector = () => {
    if (sidebarOpen) {
      dispatch(closeSidebar());
      return;
    }
    if (inspectorTarget) {
      dispatch(setSidebar({ open: true, target: inspectorTarget }));
    }
  };

  const morePopupState = usePopupState({
    variant: "popover",
    popupId: "moreActions",
  });
  const refresh = async () => {
    setLoading(true);
    await dispatch(refreshFileList(fmIndex));
    setLoading(false);
  };
  return (
    <>
      <ActionButtonGroup variant="outlined">
        <Tooltip enterDelay={200} title={t("application:fileManager.refresh")}>
          <ActionButton onClick={() => refresh()}>
            <SpinArrowSync
              sx={[
                loading && {
                  animation: "spin 1s linear 0.2s infinite",
                },
              ]}
              fontSize={"small"}
            />
          </ActionButton>
        </Tooltip>
        {fmIndex == FileManagerIndex.main && (
          <Tooltip
            enterDelay={200}
            title={
              sidebarOpen
                ? t("application:fileManager.closeInspector")
                : t("application:fileManager.openInspector")
            }
          >
            <ActionButton
              onClick={toggleInspector}
              aria-pressed={!!sidebarOpen}
              sx={
                sidebarOpen
                  ? {
                      color: "primary.main",
                      backgroundColor: (theme) => alpha(theme.palette.primary.main, 0.1),
                    }
                  : undefined
              }
            >
              <Info fontSize={"small"} />
            </ActionButton>
          </Tooltip>
        )}
        {fmIndex == FileManagerIndex.main && (
          <ActionButton {...bindTrigger(morePopupState)}>
            <MoreHorizontal fontSize={"small"} />
          </ActionButton>
        )}
      </ActionButtonGroup>
      <MoreActionMenu {...bindMenu(morePopupState)} />
    </>
  );
};

export default TopActionsSecondary;
