import {
  Alert,
  Box,
  Button,
  Checkbox,
  Chip,
  CircularProgress,
  Container,
  DialogContent,
  Divider,
  FormControlLabel,
  Grid,
  Pagination,
  Paper,
  Stack,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import {
  DuplicateFileGroup,
  DuplicateFilesResponse,
  sendCleanDuplicates,
  sendListDuplicates,
} from "../../../api/extSearch.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { sizeToString } from "../../../util";
import CrUri from "../../../util/uri.ts";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import Broom from "../../Icons/Broom.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import PageContainer from "../PageContainer.tsx";
import PageHeader from "../PageHeader.tsx";
import {
  computeDuplicateSelectionStats,
  selectAllExceptInGroup,
  selectKeepNewest,
  selectKeepOldest,
  toggleDuplicateSelection,
} from "./duplicateSelectionLogic.ts";

const DuplicateCleanerPage = () => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const dispatch = useAppDispatch();
  const navigate = useNavigate();

  const [loading, setLoading] = useState(true);
  const [data, setData] = useState<DuplicateFilesResponse | null>(null);
  const [page, setPage] = useState(1);
  const pageSize = 20;

  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [skipSoftDelete, setSkipSoftDelete] = useState(false);
  const [confirmDeleteAll, setConfirmDeleteAll] = useState(false);
  const [cleaning, setCleaning] = useState(false);

  const loadDuplicates = useCallback(
    async (targetPage: number) => {
      setLoading(true);
      try {
        const res = await dispatch(sendListDuplicates(targetPage, pageSize));
        setData(res);
        setSelectedIds(new Set());
      } finally {
        setLoading(false);
      }
    },
    [dispatch],
  );

  useEffect(() => {
    loadDuplicates(page);
  }, [page, loadDuplicates]);

  const groups: DuplicateFileGroup[] = data?.groups ?? [];
  const totalGroups = data?.total_groups ?? 0;
  const totalDuplicateFiles = data?.total_duplicate_files ?? 0;
  const redundantCopies = Math.max(0, totalDuplicateFiles - totalGroups);
  const totalReclaimableBytes = data?.total_reclaimable_bytes ?? 0;

  const selectionStats = useMemo(
    () => computeDuplicateSelectionStats(groups, selectedIds),
    [groups, selectedIds],
  );

  const formatVirtualParentPath = (rawUri: string) => {
    try {
      const parent = new CrUri(rawUri).parent();
      return {
        label: parent.path() || "/",
        uri: parent.toString(),
      };
    } catch {
      return {
        label: rawUri,
        uri: rawUri,
      };
    }
  };

  const handleConfirmClean = async () => {
    if (selectionStats.selectedCount === 0) return;
    const hasAllCopies = selectionStats.allCopiesSelectedHashes.length > 0;
    if (hasAllCopies && !confirmDeleteAll) {
      return;
    }

    setCleaning(true);
    try {
      const res = await dispatch(
        sendCleanDuplicates({
          file_ids: Array.from(selectedIds),
          allow_delete_all: hasAllCopies && confirmDeleteAll,
          skip_soft_delete: skipSoftDelete,
        }),
      );
      enqueueSnackbar(
        t("duplicates.cleanedSuccess", {
          count: res.deleted_count,
          bytes: sizeToString(res.reclaimed_bytes),
        }),
        { variant: "success", action: DefaultCloseAction },
      );
      setConfirmOpen(false);
      setConfirmDeleteAll(false);
      await loadDuplicates(page);
    } finally {
      setCleaning(false);
    }
  };

  const totalPages = Math.max(1, Math.ceil(totalGroups / pageSize));
  const hasAllCopiesSelected = selectionStats.allCopiesSelectedHashes.length > 0;

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("duplicates.pageTitle")}
          loading={loading}
          onRefresh={() => loadDuplicates(page)}
          secondaryAction={
            <Button size="small" variant="outlined" onClick={() => navigate("/smart-views")}>
              {t("navbar.smartViews")}
            </Button>
          }
        />

      {/* Editorial KPI Summary Cards */}
      <Grid container spacing={2} sx={{ mb: 2.5 }}>
        <Grid item xs={12} sm={4}>
          <Paper
            elevation={0}
            sx={{
              p: 2,
              border: `1px solid ${theme.palette.divider}`,
              borderRadius: 2,
              bgcolor: theme.palette.background.paper,
            }}
          >
            <Typography variant="caption" color="text.secondary" sx={{ textTransform: "uppercase", letterSpacing: "0.05em" }}>
              {t("duplicates.summaryGroups")}
            </Typography>
            <Typography variant="h5" fontWeight={700} sx={{ mt: 0.5, fontVariantNumeric: "tabular-nums" }}>
              {totalGroups}
            </Typography>
          </Paper>
        </Grid>
        <Grid item xs={12} sm={4}>
          <Paper
            elevation={0}
            sx={{
              p: 2,
              border: `1px solid ${theme.palette.divider}`,
              borderRadius: 2,
              bgcolor: theme.palette.background.paper,
            }}
          >
            <Typography variant="caption" color="text.secondary" sx={{ textTransform: "uppercase", letterSpacing: "0.05em" }}>
              {t("duplicates.summaryRedundant")}
            </Typography>
            <Typography variant="h5" fontWeight={700} sx={{ mt: 0.5, fontVariantNumeric: "tabular-nums" }}>
              {redundantCopies}
            </Typography>
          </Paper>
        </Grid>
        <Grid item xs={12} sm={4}>
          <Paper
            elevation={0}
            sx={{
              p: 2,
              border: `1px solid ${theme.palette.divider}`,
              borderRadius: 2,
              bgcolor: theme.palette.background.paper,
            }}
          >
            <Typography variant="caption" color="text.secondary" sx={{ textTransform: "uppercase", letterSpacing: "0.05em" }}>
              {t("duplicates.summaryReclaimable")}
            </Typography>
            <Typography variant="h5" fontWeight={700} color="primary.main" sx={{ mt: 0.5, fontVariantNumeric: "tabular-nums" }}>
              {sizeToString(totalReclaimableBytes)}
            </Typography>
          </Paper>
        </Grid>
      </Grid>

      {/* Action Bar */}
      <Paper
        elevation={0}
        sx={{
          px: 2,
          py: 1.5,
          mb: 2,
          border: `1px solid ${theme.palette.divider}`,
          borderRadius: 2,
          bgcolor: theme.palette.background.paper,
          display: "flex",
          flexWrap: "wrap",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 1.5,
        }}
      >
        <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
          <Button
            size="small"
            variant="outlined"
            disabled={groups.length === 0}
            onClick={() => setSelectedIds(selectKeepNewest(groups))}
          >
            {t("duplicates.keepNewest")}
          </Button>
          <Button
            size="small"
            variant="outlined"
            disabled={groups.length === 0}
            onClick={() => setSelectedIds(selectKeepOldest(groups))}
          >
            {t("duplicates.keepOldest")}
          </Button>
          <Button
            size="small"
            variant="text"
            disabled={selectionStats.selectedCount === 0}
            onClick={() => setSelectedIds(new Set())}
          >
            {t("duplicates.clearSelection")}
          </Button>
        </Stack>

        <Stack direction="row" spacing={1.5} alignItems="center">
          <Typography variant="body2" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
            {t("duplicates.selectedSummary", {
              count: selectionStats.selectedCount,
              bytes: sizeToString(selectionStats.selectedBytes),
            })}
          </Typography>
          <Button
            size="small"
            variant="contained"
            color="error"
            disabled={selectionStats.selectedCount === 0}
            startIcon={<DeleteOutlined fontSize="small" />}
            onClick={() => {
              setConfirmDeleteAll(false);
              setConfirmOpen(true);
            }}
          >
            {t("duplicates.cleanSelected", { count: selectionStats.selectedCount })}
          </Button>
        </Stack>
      </Paper>

      {loading ? (
        <Box sx={{ py: 6, textAlign: "center" }}>
          <CircularProgress size={26} />
        </Box>
      ) : groups.length === 0 ? (
        <Paper
          elevation={0}
          sx={{
            py: 7,
            px: 3,
            textAlign: "center",
            border: `1px solid ${theme.palette.divider}`,
            borderRadius: 2,
          }}
        >
          <Broom sx={{ fontSize: 36, color: "primary.main", opacity: 0.7, mb: 1 }} />
          <Typography variant="subtitle1" fontWeight={600}>
            {t("duplicates.emptyTitle")}
          </Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
            {t("duplicates.emptySubtitle")}
          </Typography>
        </Paper>
      ) : (
        <Stack spacing={2}>
          {groups.map((group) => {
            const groupWarning = selectionStats.allCopiesSelectedHashes.includes(group.content_sha256);
            return (
              <Paper
                key={`${group.content_sha256}:${group.storage_policy_id}`}
                elevation={0}
                sx={{
                  border: `1px solid ${groupWarning ? theme.palette.warning.main : theme.palette.divider}`,
                  borderRadius: 2,
                  overflow: "hidden",
                }}
              >
                <Box
                  sx={{
                    px: 2,
                    py: 1.25,
                    borderBottom: `1px solid ${theme.palette.divider}`,
                    display: "flex",
                    flexWrap: "wrap",
                    alignItems: "center",
                    justifyContent: "space-between",
                    gap: 1,
                    bgcolor: theme.palette.mode === "light" ? "#FAF9F5" : undefined,
                  }}
                >
                  <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                    <Typography variant="caption" sx={{ fontFamily: "monospace", fontWeight: 600 }}>
                      SHA-256: {group.content_sha256.slice(0, 14)}…
                    </Typography>
                    <Chip
                      size="small"
                      label={t("duplicates.copyCountBadge", { count: group.file_count })}
                      sx={{ fontVariantNumeric: "tabular-nums" }}
                    />
                    <Chip
                      size="small"
                      variant="outlined"
                      label={`${t("duplicates.perFileSize")}: ${sizeToString(group.size)}`}
                      sx={{ fontVariantNumeric: "tabular-nums" }}
                    />
                  </Stack>
                  <Stack direction="row" spacing={1} alignItems="center">
                    {groupWarning && (
                      <Chip
                        size="small"
                        color="warning"
                        label={t("duplicates.allCopiesSelectedWarning")}
                      />
                    )}
                    <Typography variant="caption" color="primary.main" fontWeight={600} sx={{ fontVariantNumeric: "tabular-nums" }}>
                      {t("duplicates.reclaimableLabel")}: {sizeToString(group.reclaimable_bytes)}
                    </Typography>
                  </Stack>
                </Box>

                {isMobile ? (
                  <Stack divider={<Divider />}>
                    {group.files.map((item) => {
                      const checked = selectedIds.has(item.id);
                      const parent = formatVirtualParentPath(item.path);
                      return (
                        <Box
                          key={item.id}
                          sx={{
                            p: 1.5,
                            bgcolor: checked ? theme.palette.action.selected : undefined,
                          }}
                        >
                          <Stack direction="row" spacing={1} alignItems="flex-start">
                            <Checkbox
                              size="small"
                              checked={checked}
                              onChange={() => setSelectedIds((prev) => toggleDuplicateSelection(prev, item.id))}
                              sx={{ p: 0.25, mt: 0.15 }}
                            />
                            <Box sx={{ minWidth: 0, flexGrow: 1 }}>
                              <Typography
                                variant="body2"
                                fontWeight={checked ? 400 : 600}
                                sx={{ textDecoration: checked ? "line-through" : "none", wordBreak: "break-word" }}
                              >
                                {item.name}
                              </Typography>
                              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap sx={{ mt: 0.75 }}>
                                <Chip
                                  size="small"
                                  variant="outlined"
                                  icon={<FolderOutlined sx={{ fontSize: 14 }} />}
                                  label={parent.label}
                                  onClick={() => navigate(`/home?path=${encodeURIComponent(parent.uri)}`)}
                                  sx={{ maxWidth: 180 }}
                                />
                                <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                                  <TimeBadge datetime={item.updated_at} variant="caption" />
                                </Typography>
                              </Stack>
                              <Box sx={{ mt: 0.75 }}>
                                <Button
                                  size="small"
                                  variant="text"
                                  sx={{ px: 0.5, minWidth: 0 }}
                                  onClick={() => setSelectedIds((prev) => selectAllExceptInGroup(prev, group, item.id))}
                                >
                                  {t("duplicates.keepThisOnly")}
                                </Button>
                              </Box>
                            </Box>
                          </Stack>
                        </Box>
                      );
                    })}
                  </Stack>
                ) : (
                  <TableContainer>
                  <Table size="small">
                    <TableHead>
                      <TableRow>
                        <TableCell padding="checkbox" />
                        <TableCell>{t("smartViews.colName")}</TableCell>
                        <TableCell>{t("smartViews.colPath")}</TableCell>
                        <TableCell align="right">{t("smartViews.colCreated")}</TableCell>
                        <TableCell align="right">{t("smartViews.colUpdated")}</TableCell>
                        <TableCell align="right">{t("smartViews.colActions")}</TableCell>
                      </TableRow>
                    </TableHead>
                    <TableBody>
                      {group.files.map((item) => {
                        const checked = selectedIds.has(item.id);
                        const parent = formatVirtualParentPath(item.path);
                        return (
                          <TableRow key={item.id} hover selected={checked}>
                            <TableCell padding="checkbox">
                              <Checkbox
                                size="small"
                                checked={checked}
                                onChange={() => setSelectedIds((prev) => toggleDuplicateSelection(prev, item.id))}
                              />
                            </TableCell>
                            <TableCell>
                              <Typography variant="body2" fontWeight={checked ? 400 : 600} sx={{ textDecoration: checked ? "line-through" : "none" }}>
                                {item.name}
                              </Typography>
                            </TableCell>
                            <TableCell>
                              <Tooltip title={t("navbar.openParentFolder")}>
                                <Chip
                                  size="small"
                                  variant="outlined"
                                  icon={<FolderOutlined sx={{ fontSize: 14 }} />}
                                  label={parent.label}
                                  onClick={() => navigate(`/home?path=${encodeURIComponent(parent.uri)}`)}
                                  sx={{ maxWidth: 260 }}
                                />
                              </Tooltip>
                            </TableCell>
                            <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" }}>
                              <TimeBadge datetime={item.created_at} variant="caption" />
                            </TableCell>
                            <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" }}>
                              <TimeBadge datetime={item.updated_at} variant="caption" />
                            </TableCell>
                            <TableCell align="right">
                              <Button
                                size="small"
                                variant="text"
                                onClick={() => setSelectedIds((prev) => selectAllExceptInGroup(prev, group, item.id))}
                              >
                                {t("duplicates.keepThisOnly")}
                              </Button>
                            </TableCell>
                          </TableRow>
                        );
                      })}
                    </TableBody>
                  </Table>
                </TableContainer>
                )}
              </Paper>
            );
          })}

          {totalPages > 1 && (
            <Box sx={{ display: "flex", justifyContent: "flex-end", pt: 1 }}>
              <Pagination
                size="small"
                count={totalPages}
                page={page}
                onChange={(_, nextPage) => setPage(nextPage)}
              />
            </Box>
          )}
        </Stack>
      )}

      </Container>

      {/* Secondary Confirmation Dialog */}
      <DraggableDialog
        title={t("duplicates.confirmTitle")}
        showActions
        showCancel
        loading={cleaning}
        disabled={hasAllCopiesSelected && !confirmDeleteAll}
        okText={t("duplicates.confirmCleanButton")}
        onAccept={handleConfirmClean}
        dialogProps={{
          open: confirmOpen,
          onClose: () => !cleaning && setConfirmOpen(false),
          fullWidth: true,
          maxWidth: "xs",
        }}
      >
        <DialogContent sx={{ pt: 1 }}>
          <Stack spacing={1.5}>
            <Typography variant="body2">
              {t("duplicates.confirmSummary", {
                count: selectionStats.selectedCount,
                bytes: sizeToString(selectionStats.selectedBytes),
              })}
            </Typography>
            <Divider />
            <FormControlLabel
              control={
                <Switch
                  size="small"
                  checked={skipSoftDelete}
                  onChange={(e) => setSkipSoftDelete(e.target.checked)}
                />
              }
              label={<Typography variant="body2">{t("duplicates.skipSoftDeleteOption")}</Typography>}
            />
            {hasAllCopiesSelected && (
              <Alert severity="warning" variant="outlined">
                <Typography variant="caption" display="block" sx={{ mb: 1 }}>
                  {t("duplicates.allCopiesSelectedAlert", {
                    groups: selectionStats.allCopiesSelectedHashes.length,
                  })}
                </Typography>
                <FormControlLabel
                  control={
                    <Checkbox
                      size="small"
                      checked={confirmDeleteAll}
                      onChange={(e) => setConfirmDeleteAll(e.target.checked)}
                    />
                  }
                  label={
                    <Typography variant="caption" fontWeight={600}>
                      {t("duplicates.confirmDeleteAllCheck")}
                    </Typography>
                  }
                />
              </Alert>
            )}
          </Stack>
        </DialogContent>
      </DraggableDialog>
    </PageContainer>
  );
};

export default DuplicateCleanerPage;
