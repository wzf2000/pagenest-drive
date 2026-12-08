import { Box, LinearProgress } from "@mui/material";
import { FileResponse } from "../../../api/explorer.ts";
import useActionDisplayOpt from "../ContextMenu/useActionDisplayOpt.ts";
import Details from "./Details.tsx";
import Header from "./Header.tsx";

export interface SidebarContentProps {
  target: FileResponse | undefined | null;
  inPhotoViewer?: boolean;
  extendedLoading?: boolean;
  setTarget: (target: FileResponse | undefined | null) => void;
}

interface TabPanelProps {
  children?: React.ReactNode;
  index: number;
  value: number;
}

function TabPanel(props: TabPanelProps) {
  const { children, value, index, ...other } = props;

  return (
    <div
      role="tabpanel"
      hidden={value !== index}
      id={`full-width-tabpanel-${index}`}
      aria-labelledby={`full-width-tab-${index}`}
      {...other}
    >
      {value === index && <Box sx={{ px: 2, py: 1 }}>{children}</Box>}
    </div>
  );
}

const SidebarContent = ({ target, inPhotoViewer, extendedLoading, setTarget }: SidebarContentProps) => {
  const targetDisplayOptions = useActionDisplayOpt(target ? [target] : []);
  return (
    <Box sx={{ display: "flex", flexDirection: "column", height: "100%", minHeight: 0 }}>
      <Header target={target} inPhotoViewer={inPhotoViewer} displayOptions={targetDisplayOptions} />
      {extendedLoading && (
        <LinearProgress
          sx={{
            height: 2,
            flexShrink: 0,
            opacity: 0.7,
          }}
        />
      )}
      {target != null && (
        <Box
          sx={{
            flexGrow: 1,
            minHeight: 0,
            overflowY: "auto",
            overflowX: "hidden",
            scrollbarGutter: "stable",
          }}
        >
          <TabPanel value={0} index={0}>
            <Details
              inPhotoViewer={inPhotoViewer}
              target={target}
              setTarget={setTarget}
              targetDisplayOptions={targetDisplayOptions}
            />
          </TabPanel>
        </Box>
      )}
    </Box>
  );
};

export default SidebarContent;
