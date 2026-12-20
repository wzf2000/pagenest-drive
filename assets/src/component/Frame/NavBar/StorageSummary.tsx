import { LinearProgress, linearProgressClasses, Skeleton, styled, Tooltip, Typography } from "@mui/material";
import { memo, useEffect } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { updateUserCapacity } from "../../../redux/thunks/filemanager.ts";
import { sizeToString } from "../../../util";
import { RadiusFrame } from "../RadiusFrame.tsx";

const StyledBox = styled(RadiusFrame)(({ theme }) => ({
  padding: theme.spacing(1, 2, 1, 2),
  margin: theme.spacing(0, 2, 0, 2),
  cursor: "pointer",
  transition: theme.transitions.create(["background-color", "border-color"], {
    duration: theme.transitions.duration.shortest,
  }),
  "&:hover": {
    backgroundColor: theme.palette.action.hover,
  },
}));

const StorageHeaderContainer = styled("div")(() => ({
  display: "flex",
  justifyContent: "space-between",
  alignItems: "center",
}));

const BorderLinearProgress = styled(LinearProgress, {
  shouldForwardProp: (prop) => prop !== "warning",
})<{ warning: boolean }>(({ theme, warning }) => ({
  height: 6,
  borderRadius: 4,
  [`&.${linearProgressClasses.colorPrimary}`]: {
    backgroundColor: theme.palette.divider,
  },
  [`& .${linearProgressClasses.bar}`]: {
    borderRadius: 4,
    backgroundColor: warning ? theme.palette.warning.main : theme.palette.primary.main,
  },
  marginTop: theme.spacing(1),
}));

const StorageSummary = memo(() => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const navigate = useNavigate();
  const capacity = useAppSelector((state) => state.fileManager[0].capacity);
  useEffect(() => {
    if (!capacity) {
      dispatch(updateUserCapacity(0));
      return;
    }
  }, [capacity]);
  return (
    <Tooltip title={t("application:storageInsights.openTooltip", { defaultValue: "Open Storage Insights" })}>
      <StyledBox
        withBorder
        role="button"
        tabIndex={0}
        aria-label={t("application:navbar.storageInsights", { defaultValue: "Storage Insights" })}
        onClick={() => navigate("/storage-insights")}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            navigate("/storage-insights");
          }
        }}
      >
        <StorageHeaderContainer>
          <Typography variant={"subtitle2"}>{t("application:navbar.storage")}</Typography>
          <Typography variant={"caption"} color={"primary.main"} sx={{ fontSize: "0.7rem", fontWeight: 600 }}>
            {t("application:storageInsights.shortCta", { defaultValue: "Insights" })}
          </Typography>
        </StorageHeaderContainer>
        {capacity && (
          <BorderLinearProgress
            warning={capacity.used > capacity.total}
            variant="determinate"
            value={Math.min(100, (capacity.used / capacity.total) * 100)}
          />
        )}
        {!capacity && <Skeleton sx={{ mt: 1, height: 8 }} variant="rounded" />}
        <Typography variant={"caption"} color={"text.secondary"} sx={{ fontVariantNumeric: "tabular-nums" }}>
          {capacity ? (
            `${sizeToString(capacity.used)} / ${sizeToString(capacity.total)}`
          ) : (
            <Skeleton sx={{ width: "50%" }} variant="text" />
          )}
        </Typography>
      </StyledBox>
    </Tooltip>
  );
});

export default StorageSummary;
