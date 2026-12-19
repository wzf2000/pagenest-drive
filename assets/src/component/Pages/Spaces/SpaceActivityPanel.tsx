import {
  alpha,
  Box,
  Chip,
  CircularProgress,
  Divider,
  IconButton,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import React, { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { sendListSpaceActivities, SpaceActivityDTO } from "../../../api/extCollaboration.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import TimeBadge from "../../Common/TimeBadge.tsx";
import ArrowClockwise from "../../Icons/ArrowClockwise.tsx";
import CloudArrowIUp from "../../Icons/CloudArrowIUp.tsx";
import CommentMultiple from "../../Icons/CommentMultiple.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Edit from "../../Icons/Edit.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import HistoryOutlined from "../../Icons/HistoryOutlined.tsx";
import PeopleTeam from "../../Icons/PeopleTeam.tsx";
import SettingsOutlined from "../../Icons/SettingsOutlined.tsx";
import {
  activityToneColor,
  formatActivityDetail,
  SPACE_ACTIVITY_FILTERS,
  SpaceActivityFilter,
} from "./spaceActivityLogic.ts";

export interface SpaceActivityPanelProps {
  spaceId: string;
  refreshKey?: number;
}

function renderActionIcon(action: string) {
  switch (action) {
    case "upload":
      return <CloudArrowIUp sx={{ fontSize: 15 }} />;
    case "folder_create":
      return <FolderOutlined sx={{ fontSize: 15 }} />;
    case "rename":
    case "edit":
      return <Edit sx={{ fontSize: 15 }} />;
    case "delete":
      return <DeleteOutlined sx={{ fontSize: 15 }} />;
    case "member_change":
      return <PeopleTeam sx={{ fontSize: 15 }} />;
    case "comment":
      return <CommentMultiple sx={{ fontSize: 15 }} />;
    case "space_update":
      return <SettingsOutlined sx={{ fontSize: 15 }} />;
    default:
      return <HistoryOutlined sx={{ fontSize: 15 }} />;
  }
}

const SpaceActivityPanel = ({ spaceId, refreshKey = 0 }: SpaceActivityPanelProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const [filter, setFilter] = useState<SpaceActivityFilter>("all");
  const [items, setItems] = useState<SpaceActivityDTO[]>([]);
  const [loading, setLoading] = useState(false);

  const loadActivities = useCallback(async () => {
    if (!spaceId) return;
    setLoading(true);
    try {
      const res = await dispatch(sendListSpaceActivities(spaceId, filter, 1, 50));
      setItems(res?.items ?? []);
    } catch {
      setItems([]);
    } finally {
      setLoading(false);
    }
  }, [dispatch, filter, spaceId]);

  useEffect(() => {
    void loadActivities();
  }, [loadActivities, refreshKey]);

  return (
    <Box
      data-pagenest-panel="space-activity"
      sx={{ width: { xs: 320, sm: 340 }, p: 2, height: "100%", overflowY: "auto" }}
    >
      <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 1.5 }}>
        <Stack direction="row" spacing={0.75} alignItems="center">
          <HistoryOutlined fontSize="small" color="action" />
          <Typography variant="subtitle1" fontWeight={600}>
            {t("application:spaceActivities.title")}
          </Typography>
        </Stack>
        <Tooltip title={t("application:spaceActivities.refresh")}>
          <IconButton size="small" onClick={() => void loadActivities()} disabled={loading}>
            <ArrowClockwise fontSize="small" />
          </IconButton>
        </Tooltip>
      </Stack>

      <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap sx={{ mb: 1.5 }}>
        {SPACE_ACTIVITY_FILTERS.map((key) => {
          const active = filter === key;
          return (
            <Chip
              key={key}
              size="small"
              clickable
              variant={active ? "filled" : "outlined"}
              color={active ? "primary" : "default"}
              label={t(`application:spaceActivities.actions.${key}`)}
              onClick={() => setFilter(key)}
              sx={{ height: 22, fontSize: "0.7rem" }}
            />
          );
        })}
      </Stack>

      <Divider sx={{ mb: 1.5 }} />

      {loading && items.length === 0 ? (
        <Box sx={{ py: 5, textAlign: "center" }}>
          <CircularProgress size={22} />
        </Box>
      ) : items.length === 0 ? (
        <Typography variant="body2" color="text.secondary" sx={{ py: 3, textAlign: "center" }}>
          {t("application:spaceActivities.empty")}
        </Typography>
      ) : (
        <Stack spacing={1.25}>
          {items.map((act) => {
            const tone = activityToneColor(act.action);
            const paletteColor =
              tone === "default" ? tokens.textSecondary : theme.palette[tone].main;
            const detail = (() => {
              const meta = act.metadata;
              if (!meta) return "";
              if (act.action === "member_change" && meta.operation) {
                const opLabel = t(`application:spaceActivities.ops.${meta.operation}`, {
                  defaultValue: String(meta.operation),
                });
                if (meta.role) {
                  const roleLabel = t(`application:spaceActivities.roles.${meta.role}`, {
                    defaultValue: String(meta.role),
                  });
                  return `${opLabel} · ${roleLabel}`;
                }
                return opLabel;
              }
              if (act.action === "comment" && meta.is_reply) {
                return t("application:spaceActivities.ops.reply");
              }
              return formatActivityDetail(act.action, meta);
            })();
            return (
              <Box
                key={act.id}
                sx={{
                  p: 1.25,
                  borderRadius: "8px",
                  border: `1px solid ${tokens.border}`,
                  bgcolor: tokens.surfaceSubtle,
                }}
              >
                <Stack direction="row" spacing={1} alignItems="flex-start">
                  <Box
                    sx={{
                      width: 26,
                      height: 26,
                      borderRadius: "50%",
                      display: "flex",
                      alignItems: "center",
                      justifyContent: "center",
                      flexShrink: 0,
                      bgcolor: alpha(paletteColor, 0.14),
                      color: paletteColor,
                    }}
                  >
                    {renderActionIcon(act.action)}
                  </Box>
                  <Box sx={{ minWidth: 0, flexGrow: 1 }}>
                    <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={0.5}>
                      <Typography variant="caption" fontWeight={600} noWrap>
                        {act.actor_name}
                      </Typography>
                      <TimeBadge variant="caption" color="text.secondary" datetime={act.created_at} />
                    </Stack>
                    <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 0.25 }}>
                      {t(`application:spaceActivities.actions.${act.action}`, {
                        defaultValue: act.action,
                      })}
                      {act.target_name ? ` · ${act.target_name}` : ""}
                    </Typography>
                    {detail && (
                      <Typography
                        variant="caption"
                        sx={{
                          display: "block",
                          mt: 0.25,
                          color: tokens.textPrimary,
                          fontVariantNumeric: "tabular-nums",
                        }}
                      >
                        {detail}
                      </Typography>
                    )}
                    {act.target_path && act.target_path !== "/" && (
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        noWrap
                        sx={{ display: "block", mt: 0.25, fontSize: "0.68rem" }}
                      >
                        {act.target_path}
                      </Typography>
                    )}
                  </Box>
                </Stack>
              </Box>
            );
          })}
        </Stack>
      )}
    </Box>
  );
};

export default SpaceActivityPanel;
