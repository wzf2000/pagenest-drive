import { Box, Fade, Slide, useMediaQuery, useTheme } from "@mui/material";
import { useMemo } from "react";
import { useAppSelector } from "../../redux/hooks.ts";
import FileSelectedActions from "../Frame/NavBar/FileSelectedActions.tsx";
import { FileManagerIndex } from "./FileManager.tsx";

const FloatingActionDock = () => {
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const selected = useAppSelector((state) => state.fileManager[FileManagerIndex.main].selected);

  const targets = useMemo(() => Object.values(selected), [selected]);
  const open = targets.length > 0;

  return (
    <Box
      sx={{
        position: "absolute",
        left: 0,
        right: 0,
        bottom: isMobile ? 16 : 22,
        display: "flex",
        justifyContent: "center",
        pointerEvents: "none",
        zIndex: (t) => t.zIndex.appBar - 1,
        px: 1.5,
      }}
    >
      <Slide direction="up" in={open} mountOnEnter unmountOnExit timeout={{ enter: 180, exit: 140 }}>
        <Box sx={{ pointerEvents: "auto" }}>
          <Fade in={open} timeout={{ enter: 180, exit: 120 }}>
            <Box>
              {open && <FileSelectedActions targets={targets} />}
            </Box>
          </Fade>
        </Box>
      </Slide>
    </Box>
  );
};

export default FloatingActionDock;
