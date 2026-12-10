import { BoxProps, useMediaQuery, useTheme } from "@mui/material";
import { RadiusFrame } from "../Frame/RadiusFrame.tsx";

export const PAGE_CONTAINER_PADDING_X = { xs: 2, sm: 3 } as const;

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
          px: PAGE_CONTAINER_PADDING_X,
          py: 4,
          overflow: "auto",
          "& > .MuiContainer-root": {
            px: 0,
          },
        },
        ...(Array.isArray(sx) ? sx : sx ? [sx] : []),
      ]}
      square={isMobile}
      withBorder={!isMobile}
    />
  );
};

export default PageContainer;
