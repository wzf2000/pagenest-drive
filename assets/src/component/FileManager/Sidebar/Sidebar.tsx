import { Box, Collapse } from "@mui/material";
import { useCallback, useRef, useState } from "react";
import { setInspectorWidth } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import SessionManager, { UserSettings } from "../../../session";
import { RadiusFrame } from "../../Frame/RadiusFrame.tsx";
import { clampInspectorWidth } from "../inspectorNavigation.ts";
import SidebarContent from "./SidebarContent.tsx";
import { useSidebarTarget } from "./useSidebarTarget.ts";

export interface SideBarProps {
  inPhotoViewer?: boolean;
}

const Sidebar = ({ inPhotoViewer }: SideBarProps) => {
  const dispatch = useAppDispatch();
  const sidebarOpen = useAppSelector((state) => state.globalState.sidebarOpen);
  const inspectorWidth = useAppSelector((state) => state.globalState.inspectorWidth);
  const { target, setTarget, extendedLoading } = useSidebarTarget();

  const [dragWidth, setDragWidth] = useState<number | null>(null);
  const latestWidthRef = useRef<number>(inspectorWidth);

  const effectiveWidth = inPhotoViewer
    ? 300
    : clampInspectorWidth(dragWidth ?? inspectorWidth, typeof window !== "undefined" ? window.innerWidth : 1440);

  const startResize = useCallback(
    (e: React.MouseEvent<HTMLDivElement>) => {
      if (inPhotoViewer) {
        return;
      }
      e.preventDefault();
      e.stopPropagation();

      const startX = e.clientX;
      const startWidth = clampInspectorWidth(
        inspectorWidth,
        typeof window !== "undefined" ? window.innerWidth : 1440,
      );
      latestWidthRef.current = startWidth;
      setDragWidth(startWidth);
      document.body.style.userSelect = "none";

      const onMouseMove = (moveEvent: MouseEvent) => {
        const nextWidth = clampInspectorWidth(
          startWidth + (startX - moveEvent.clientX),
          window.innerWidth,
        );
        latestWidthRef.current = nextWidth;
        setDragWidth(nextWidth);
      };

      const onMouseUp = () => {
        window.removeEventListener("mousemove", onMouseMove);
        document.body.style.userSelect = "";
        const committed = latestWidthRef.current;
        setDragWidth(null);
        dispatch(setInspectorWidth(committed));
        SessionManager.set(UserSettings.InspectorWidth, committed);
      };

      window.addEventListener("mousemove", onMouseMove);
      window.addEventListener("mouseup", onMouseUp, { once: true });
    },
    [dispatch, inPhotoViewer, inspectorWidth],
  );

  return (
    <Box
      sx={
        inPhotoViewer
          ? {
              position: "absolute",
              height: "100%",
              right: 0,
              top: 0,
              zIndex: 2,
            }
          : {
              position: "relative",
              height: "100%",
              flexShrink: 0,
              display: "flex",
            }
      }
    >
      <Collapse
        in={sidebarOpen}
        sx={{ height: "100%" }}
        orientation={"horizontal"}
        unmountOnExit
        timeout={inPhotoViewer || dragWidth !== null ? 0 : "auto"}
      >
        <Box
          sx={{
            position: "relative",
            height: "100%",
            display: "flex",
            alignItems: "stretch",
          }}
        >
          {!inPhotoViewer && (
            <Box
              onMouseDown={startResize}
              role="separator"
              aria-orientation="vertical"
              sx={{
                position: "absolute",
                left: 0,
                top: 8,
                bottom: 8,
                width: 8,
                cursor: "ew-resize",
                zIndex: 4,
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                "&:hover > span, &:active > span": {
                  opacity: 1,
                  bgcolor: "primary.main",
                },
              }}
            >
              <Box
                component="span"
                sx={{
                  width: "2px",
                  height: "36px",
                  borderRadius: "2px",
                  bgcolor: "divider",
                  opacity: dragWidth !== null ? 1 : 0,
                  transition: "opacity 150ms ease, background-color 150ms ease",
                }}
              />
            </Box>
          )}
          <RadiusFrame
            sx={{
              width: `${effectiveWidth}px`,
              height: "100%",
              ml: inPhotoViewer ? 0 : 1,
              borderRadius: (theme) => (inPhotoViewer ? 0 : theme.shape.borderRadius / 8),
              display: "flex",
              flexDirection: "column",
              overflow: "hidden",
              transition: dragWidth !== null ? "none" : "width 120ms ease-out",
            }}
            withBorder={!inPhotoViewer}
          >
            <SidebarContent
              inPhotoViewer={inPhotoViewer}
              target={target}
              setTarget={setTarget}
              extendedLoading={extendedLoading}
            />
          </RadiusFrame>
        </Box>
      </Collapse>
    </Box>
  );
};

export default Sidebar;
