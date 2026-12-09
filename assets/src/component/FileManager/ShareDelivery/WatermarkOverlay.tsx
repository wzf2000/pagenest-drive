import { Box, useTheme } from "@mui/material";
import { useMemo } from "react";
import { buildTiledWatermarkSvgDataUri } from "../Dialogs/Share/shareDeliveryLogic.ts";

export interface WatermarkOverlayProps {
  text?: string;
  zIndex?: number;
}

const WatermarkOverlay = ({ text, zIndex = 8 }: WatermarkOverlayProps) => {
  const theme = useTheme();
  const backgroundImage = useMemo(
    () => (text ? buildTiledWatermarkSvgDataUri(text, theme.palette.mode === "dark") : ""),
    [text, theme.palette.mode],
  );

  if (!backgroundImage) {
    return null;
  }

  return (
    <Box
      aria-hidden="true"
      data-pagenest-watermark="true"
      sx={{
        position: "absolute",
        inset: 0,
        zIndex,
        pointerEvents: "none",
        userSelect: "none",
        WebkitUserSelect: "none",
        backgroundImage,
        backgroundRepeat: "repeat",
        backgroundSize: "320px 200px",
      }}
    />
  );
};

export default WatermarkOverlay;
