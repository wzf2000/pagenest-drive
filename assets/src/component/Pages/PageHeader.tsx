import { Box, IconButton, Tooltip, Typography } from "@mui/material";
import ArrowClockwiseFilled from "../Icons/ArrowClockwiseFilled.tsx";
import { useTranslation } from "react-i18next";
import PageTitle from "../../router/PageTitle.tsx";

export const PageTabQuery = "tab";

export interface PageHeaderProps {
  title: string;
  loading?: boolean;
  onRefresh?: () => void;
  skipChangingDocumentTitle?: boolean;
  secondaryAction?: React.ReactNode;
}

const PageHeader = ({ title, secondaryAction, onRefresh, loading, skipChangingDocumentTitle }: PageHeaderProps) => {
  const { t } = useTranslation();
  return (
    <Box sx={{ mb: 4 }}>
      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          flexWrap: "wrap",
          columnGap: 2,
          rowGap: 1.5,
        }}
      >
        <Box
          sx={{
            display: "flex",
            alignItems: "center",
            flex: "1 0 auto",
            maxWidth: "100%",
            minWidth: 0,
          }}
        >
          <Typography
            variant={"h4"}
            fontWeight={600}
            sx={{ fontSize: { xs: "1.625rem", sm: "2.125rem" }, lineHeight: 1.25 }}
          >
            {title}
          </Typography>
          {!skipChangingDocumentTitle && <PageTitle title={title} />}
          {onRefresh && (
            <Tooltip title={t("application:fileManager.refresh")}>
              <IconButton onClick={onRefresh} disabled={loading} sx={{ ml: 0.75, flexShrink: 0 }}>
                <ArrowClockwiseFilled />
              </IconButton>
            </Tooltip>
          )}
        </Box>
        {secondaryAction && (
          <Box
            sx={{
              flexShrink: 0,
              maxWidth: "100%",
              "& .MuiButton-root": { whiteSpace: "nowrap" },
            }}
          >
            {secondaryAction}
          </Box>
        )}
      </Box>
    </Box>
  );
};

export default PageHeader;
