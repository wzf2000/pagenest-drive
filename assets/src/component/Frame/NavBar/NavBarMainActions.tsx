import { Box } from "@mui/material";
import SearchBar from "./SearchBar.tsx";

const NavBarMainActions = () => {
  return (
    <Box sx={{ height: "100%", display: "flex", alignItems: "center" }}>
      <SearchBar />
    </Box>
  );
};

export default NavBarMainActions;
