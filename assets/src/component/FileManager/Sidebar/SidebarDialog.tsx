import { Dialog, Slide } from "@mui/material";
import { TransitionProps } from "@mui/material/transitions";
import { forwardRef } from "react";
import { closeSidebar } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { SideBarProps } from "./Sidebar.tsx";
import SidebarContent from "./SidebarContent.tsx";
import { useSidebarTarget } from "./useSidebarTarget.ts";

const Transition = forwardRef(function Transition(
  props: TransitionProps & {
    children: React.ReactElement<unknown>;
  },
  ref: React.Ref<unknown>,
) {
  return <Slide direction="up" ref={ref} {...props} />;
});

const SidebarDialog = ({ inPhotoViewer }: SideBarProps) => {
  const dispatch = useAppDispatch();
  const sidebarOpen = useAppSelector((state) => state.globalState.sidebarOpen);
  const { target, setTarget, extendedLoading } = useSidebarTarget();

  return (
    <Dialog
      fullScreen
      TransitionComponent={Transition}
      open={!!sidebarOpen}
      onClose={() => {
        dispatch(closeSidebar());
      }}
    >
      <SidebarContent
        inPhotoViewer={inPhotoViewer}
        target={target}
        setTarget={setTarget}
        extendedLoading={extendedLoading}
      />
    </Dialog>
  );
};

export default SidebarDialog;
