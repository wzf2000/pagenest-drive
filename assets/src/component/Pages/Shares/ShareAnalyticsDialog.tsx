import {
  Box,
  Chip,
  DialogContent,
  Grid,
  LinearProgress,
  Paper,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Typography,
  useTheme,
} from "@mui/material";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Bar, BarChart, CartesianGrid, ResponsiveContainer, Tooltip as RechartsTooltip, XAxis, YAxis } from "recharts";
import { Share } from "../../../api/explorer.ts";
import { sendGetShareAnalytics, ShareAnalyticsResponse } from "../../../api/extShareDelivery.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import TimeBadge from "../../Common/TimeBadge.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";

export interface ShareAnalyticsDialogProps {
  share: Share | null;
  onClose: () => void;
}

const ShareAnalyticsDialog = ({ share, onClose }: ShareAnalyticsDialogProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const [loading, setLoading] = useState(false);
  const [analytics, setAnalytics] = useState<ShareAnalyticsResponse | null>(null);

  useEffect(() => {
    if (!share) {
      setAnalytics(null);
      return;
    }
    setLoading(true);
    dispatch(sendGetShareAnalytics(share.id, 14, 50))
      .then((res) => setAnalytics(res))
      .finally(() => setLoading(false));
  }, [dispatch, share?.id]);

  const metrics = useMemo(
    () => [
      {
        label: t("application:shareAnalytics.totalViews"),
        value: analytics?.total_views ?? 0,
      },
      {
        label: t("application:shareAnalytics.totalDownloads"),
        value: analytics?.total_downloads ?? 0,
      },
      {
        label: t("application:shareAnalytics.uniqueVisitors"),
        value: analytics?.unique_ips ?? 0,
      },
      {
        label: t("application:shareAnalytics.totalPreviews"),
        value: analytics?.total_previews ?? 0,
      },
    ],
    [analytics, t],
  );

  return (
    <DraggableDialog
      title={t("application:shareAnalytics.dialogTitle", { name: share?.name ?? "" })}
      showCancel
      cancelText="common:close"
      dialogProps={{
        open: Boolean(share),
        onClose,
        fullWidth: true,
        maxWidth: "md",
      }}
    >
      {loading && <LinearProgress />}
      <DialogContent>
        <Stack spacing={2.5} sx={{ pt: 0.5 }}>
          <Grid container spacing={1.5}>
            {metrics.map((m) => (
              <Grid item xs={6} sm={3} key={m.label}>
                <Paper
                  elevation={0}
                  sx={{
                    p: 1.5,
                    border: `1px solid ${tokens.border}`,
                    borderRadius: "8px",
                    bgcolor: tokens.surfaceSubtle,
                  }}
                >
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                    {m.label}
                  </Typography>
                  <Typography
                    variant="h5"
                    fontWeight={700}
                    sx={{ mt: 0.5, fontVariantNumeric: "tabular-nums", color: tokens.primary }}
                  >
                    {m.value}
                  </Typography>
                </Paper>
              </Grid>
            ))}
          </Grid>

          {analytics?.expired && (
            <Chip
              color="warning"
              size="small"
              variant="outlined"
              label={
                analytics.total_burns > 0
                  ? t("application:shareAnalytics.burnedStatus")
                  : t("application:share.expired")
              }
              sx={{ alignSelf: "flex-start" }}
            />
          )}

          <Paper
            elevation={0}
            sx={{
              p: 2,
              border: `1px solid ${tokens.border}`,
              borderRadius: "8px",
              bgcolor: tokens.surface,
            }}
          >
            <Typography variant="subtitle2" fontWeight={600} sx={{ mb: 1.5 }}>
              {t("application:shareAnalytics.trendTitle")}
            </Typography>
            <Box sx={{ width: "100%", height: 220 }}>
              <ResponsiveContainer width="100%" height="100%">
                <BarChart data={analytics?.daily_trend ?? []}>
                  <CartesianGrid strokeDasharray="3 3" stroke={tokens.border} />
                  <XAxis dataKey="date" tick={{ fontSize: 11, fill: tokens.textSecondary }} />
                  <YAxis allowDecimals={false} tick={{ fontSize: 11, fill: tokens.textSecondary }} />
                  <RechartsTooltip />
                  <Bar
                    dataKey="views"
                    name={t("application:shareAnalytics.events.view")}
                    fill={tokens.primary}
                    radius={[3, 3, 0, 0]}
                  />
                  <Bar
                    dataKey="downloads"
                    name={t("application:shareAnalytics.events.download")}
                    fill={tokens.secondary}
                    radius={[3, 3, 0, 0]}
                  />
                </BarChart>
              </ResponsiveContainer>
            </Box>
          </Paper>

          <Paper
            elevation={0}
            sx={{
              border: `1px solid ${tokens.border}`,
              borderRadius: "8px",
              bgcolor: tokens.surface,
              overflow: "hidden",
            }}
          >
            <Box sx={{ px: 2, py: 1.25, borderBottom: `1px solid ${tokens.border}` }}>
              <Typography variant="subtitle2" fontWeight={600}>
                {t("application:shareAnalytics.recentLogsTitle")}
              </Typography>
            </Box>
            <TableContainer sx={{ maxHeight: 280 }}>
              <Table size="small" stickyHeader>
                <TableHead>
                  <TableRow>
                    <TableCell>{t("application:shareAnalytics.colTime")}</TableCell>
                    <TableCell>{t("application:shareAnalytics.colEvent")}</TableCell>
                    <TableCell>{t("application:shareAnalytics.colIP")}</TableCell>
                    <TableCell>{t("application:shareAnalytics.colFile")}</TableCell>
                    <TableCell>{t("application:shareAnalytics.colUserAgent")}</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {(analytics?.recent_logs ?? []).length === 0 ? (
                    <TableRow>
                      <TableCell colSpan={5} align="center" sx={{ py: 3, color: "text.secondary" }}>
                        {t("application:shareAnalytics.emptyLogs")}
                      </TableCell>
                    </TableRow>
                  ) : (
                    analytics!.recent_logs.map((row) => (
                      <TableRow key={row.id} hover>
                        <TableCell sx={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" }}>
                          <TimeBadge variant="caption" datetime={row.created_at} />
                        </TableCell>
                        <TableCell>
                          <Chip
                            size="small"
                            label={t(`application:shareAnalytics.events.${row.event_type}`, {
                              defaultValue: row.event_type,
                            })}
                            color={row.event_type === "burn" ? "warning" : "default"}
                            variant="outlined"
                            sx={{ height: 20 }}
                          />
                        </TableCell>
                        <TableCell sx={{ fontVariantNumeric: "tabular-nums" }}>
                          <Typography variant="caption">{row.visitor_ip || "-"}</Typography>
                        </TableCell>
                        <TableCell>
                          <Typography variant="caption" noWrap sx={{ maxWidth: 180, display: "block" }}>
                            {row.file_name || "-"}
                          </Typography>
                        </TableCell>
                        <TableCell>
                          <Typography variant="caption" color="text.secondary" noWrap sx={{ maxWidth: 220, display: "block" }}>
                            {row.user_agent || "-"}
                          </Typography>
                        </TableCell>
                      </TableRow>
                    ))
                  )}
                </TableBody>
              </Table>
            </TableContainer>
          </Paper>
        </Stack>
      </DialogContent>
    </DraggableDialog>
  );
};

export default ShareAnalyticsDialog;
