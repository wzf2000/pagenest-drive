import { BoxProps, useMediaQuery, useTheme } from "@mui/material";
import { RadiusFrame } from "../Frame/RadiusFrame.tsx";

const PageContainer = ({ sx, ...rest }: BoxProps) => {
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  return (
    <RadiusFrame
      {...rest}
      sx={[
        {
          flexGrow: 1,
          mb: isMobile ? 0 : 1,
          py: 4,
          overflow: "auto",
        },
        ...(Array.isArray(sx) ? sx : sx ? [sx] : []),
      ]}
      square={isMobile}
      withBorder={!isMobile}
    />
  );
};

export default PageContainer;
