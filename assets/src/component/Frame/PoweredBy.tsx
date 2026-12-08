import { Box, BoxProps, Typography } from "@mui/material";
import { brandMark, brandName } from "../../brand.ts";

const PoweredBy = (props: BoxProps) => (
  <Box {...props}>
    <Box
      component="a"
      href="/"
      sx={{
        alignItems: "center",
        color: "text.secondary",
        display: "inline-flex",
        gap: 1,
        mr: 2,
        mb: 2,
        textDecoration: "none",
        "&:hover": { color: "text.primary" },
      }}
    >
      <Box component="img" src={brandMark} alt="" width={22} height={22} />
      <Typography component="span" variant="body2" fontWeight={600}>
        {brandName}
      </Typography>
    </Box>
  </Box>
);

export default PoweredBy;
