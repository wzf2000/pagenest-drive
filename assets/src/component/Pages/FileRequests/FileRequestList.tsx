import {
  Box,
  Button,
  Chip,
  Container,
  DialogContent,
  Divider,
  Grid,
  IconButton,
  Pagination,
  Paper,
  Skeleton,
  Stack,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
  Tooltip,
  Typography,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileType } from "../../../api/explorer.ts";
import {
  FileRequestDTO,
  FileRequestSubmissionDTO,
  sendDeleteFileRequest,
  sendListFileRequests,
  sendListFileRequestSubmissions,
  sendUpdateFileRequest,
} from "../../../api/extFileRequests.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { confirmOperation } from "../../../redux/thunks/dialog.ts";
import { copyToClipboard, sizeToString } from "../../../util";
import Nothing from "../../Common/Nothing.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import { NoWrapTypography, SecondaryButton } from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import FileBadge from "../../FileManager/FileBadge.tsx";
import { FileRequestFormDialog } from "../../FileManager/Dialogs/FileRequests/CreateFileRequestDialog.tsx";
import Add from "../../Icons/Add.tsx";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Edit from "../../Icons/Edit.tsx";
import FolderArrowUp from "../../Icons/FolderArrowUp.tsx";
import HistoryOutlined from "../../Icons/HistoryOutlined.tsx";
import LockClosed from "../../Icons/LockClosed.tsx";
import Open from "../../Icons/Open.tsx";
import PageContainer from "../PageContainer.tsx";
import PageHeader from "../PageHeader.tsx";
import { buildCollectUrl } from "../Collect/collectValidation.ts";

const PAGE_SIZE = 12;
const SUBMISSION_PAGE_SIZE = 15;

const FileRequestList = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const generation = useAppSelector((state) => state.globalState.fileRequestGeneration);

  const [items, setItems] = useState<FileRequestDTO[]>([]);
  const [loading, setLoading] = useState(true);
  const [page, setPage] = useState(1);
  const [totalItems, setTotalItems] = useState(0);

  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<FileRequestDTO | null>(null);

  const [submissionsTarget, setSubmissionsTarget] = useState<FileRequestDTO | null>(null);
  const [submissions, setSubmissions] = useState<FileRequestSubmissionDTO[]>([]);
  const [submissionsLoading, setSubmissionsLoading] = useState(false);
  const [submissionsPage, setSubmissionsPage] = useState(1);
  const [submissionsTotal, setSubmissionsTotal] = useState(0);

  const loadList = useCallback(
    async (targetPage = page) => {
      setLoading(true);
      try {
        const res = await dispatch(sendListFileRequests(undefined, targetPage, PAGE_SIZE));
        setItems(res.items || []);
        setTotalItems(res.pagination?.total_items ?? (res.items?.length || 0));
      } catch {
        // snackbar handled in send
      } finally {
        setLoading(false);
      }
    },
    [dispatch, page],
  );

  useEffect(() => {
    loadList(page);
  }, [loadList, page, generation]);

  const loadSubmissions = useCallback(
    async (target: FileRequestDTO, targetPage: number) => {
      setSubmissionsLoading(true);
      try {
        const res = await dispatch(sendListFileRequestSubmissions(target.id, targetPage, SUBMISSION_PAGE_SIZE));
        setSubmissions(res.items || []);
        setSubmissionsTotal(res.pagination?.total_items ?? (res.items?.length || 0));
      } catch {
        // snackbar handled in send
      } finally {
        setSubmissionsLoading(false);
      }
    },
    [dispatch],
  );

  const handleOpenSubmissions = useCallback(
    (item: FileRequestDTO) => {
      setSubmissionsTarget(item);
      setSubmissionsPage(1);
      loadSubmissions(item, 1);
    },
    [loadSubmissions],
  );

  const handleToggleStatus = useCallback(
    async (item: FileRequestDTO) => {
      const nextStatus = item.status === "enabled" ? "closed" : "enabled";
      try {
        const updated = await dispatch(sendUpdateFileRequest(item.id, { status: nextStatus }));
        setItems((prev) => prev.map((it) => (it.id === item.id ? updated : it)));
        enqueueSnackbar(
          nextStatus === "enabled"
            ? t("application:fileRequests.enabledSuccess")
            : t("application:fileRequests.closedSuccess"),
          { variant: "success", action: DefaultCloseAction },
        );
      } catch {
        // handled
      }
    },
    [dispatch, t],
  );

  const handleDelete = useCallback(
    (item: FileRequestDTO) => {
      dispatch(confirmOperation(t("application:fileRequests.deleteConfirm", { title: item.title }))).then(async () => {
        try {
          await dispatch(sendDeleteFileRequest(item.id));
          enqueueSnackbar(t("application:fileRequests.deletedSuccess"), {
            variant: "success",
            action: DefaultCloseAction,
          });
          loadList(page);
        } catch {
          // handled
        }
      });
    },
    [dispatch, loadList, page, t],
  );

  const totalPages = Math.max(1, Math.ceil(totalItems / PAGE_SIZE));
  const subTotalPages = Math.max(1, Math.ceil(submissionsTotal / SUBMISSION_PAGE_SIZE));

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("application:navbar.fileRequests")}
          loading={loading}
          onRefresh={() => loadList(page)}
          secondaryAction={
            <Button
              variant="contained"
              startIcon={<Add />}
              onClick={() => {
                setEditing(null);
                setFormOpen(true);
              }}
            >
              {t("application:fileRequests.newRequest")}
            </Button>
          }
        />

        <Typography variant="body2" color="text.secondary" sx={{ mt: -2.5, mb: 3 }}>
          {t("application:fileRequests.pageSubtitle")}
        </Typography>

        {loading && items.length === 0 ? (
          <Grid container spacing={2}>
            {[0, 1, 2].map((idx) => (
              <Grid item xs={12} md={6} lg={4} key={idx}>
                <Skeleton variant="rounded" height={190} />
              </Grid>
            ))}
          </Grid>
        ) : items.length === 0 ? (
          <Nothing
            primary={t("application:fileRequests.emptyTitle")}
            secondary={t("application:fileRequests.emptySubtitle")}
          />
        ) : (
          <Grid container spacing={2}>
            {items.map((item) => {
              const collectUrl = buildCollectUrl(item.url || item.token);
              const isOpen = item.status === "enabled" && !item.expired;
              return (
                <Grid item xs={12} md={6} lg={4} key={item.id}>
                  <Paper
                    elevation={0}
                    sx={{
                      p: 2.25,
                      height: "100%",
                      display: "flex",
                      flexDirection: "column",
                      borderRadius: 2.5,
                      border: (theme) => `1px solid ${theme.palette.divider}`,
                      transition: "border-color 160ms ease",
                      "&:hover": {
                        borderColor: (theme) => theme.palette.primary.main,
                      },
                    }}
                  >
                    <Stack direction="row" spacing={1.25} alignItems="flex-start" justifyContent="space-between">
                      <Stack direction="row" spacing={1.25} alignItems="center" sx={{ minWidth: 0 }}>
                        <Box
                          sx={{
                            width: 36,
                            height: 36,
                            borderRadius: 2,
                            display: "flex",
                            alignItems: "center",
                            justifyContent: "center",
                            flexShrink: 0,
                            bgcolor: (theme) =>
                              isOpen ? theme.palette.action.hover : theme.palette.action.disabledBackground,
                            color: (theme) => (isOpen ? theme.palette.primary.main : theme.palette.text.disabled),
                          }}
                        >
                          <FolderArrowUp fontSize="small" />
                        </Box>
                        <Box sx={{ minWidth: 0 }}>
                          <NoWrapTypography variant="subtitle1" fontWeight={600}>
                            {item.title}
                          </NoWrapTypography>
                          <Stack direction="row" spacing={0.75} alignItems="center" sx={{ mt: 0.25 }}>
                            <Chip
                              size="small"
                              label={
                                item.expired
                                  ? t("application:fileRequests.statusExpired")
                                  : item.status === "enabled"
                                    ? t("application:fileRequests.statusEnabled")
                                    : t("application:fileRequests.statusClosed")
                              }
                              color={isOpen ? "primary" : "default"}
                              variant={isOpen ? "outlined" : "filled"}
                              sx={{ height: 20, fontSize: "0.72rem" }}
                            />
                            {item.has_password && (
                              <Tooltip title={t("application:fileRequests.passwordProtected")}>
                                <Box sx={{ display: "inline-flex", color: "text.secondary" }}>
                                  <LockClosed sx={{ fontSize: 15 }} />
                                </Box>
                              </Tooltip>
                            )}
                          </Stack>
                        </Box>
                      </Stack>

                      <Tooltip
                        title={
                          item.status === "enabled"
                            ? t("application:fileRequests.closeRequest")
                            : t("application:fileRequests.reopenRequest")
                        }
                      >
                        <Switch size="small" checked={item.status === "enabled"} onChange={() => handleToggleStatus(item)} />
                      </Tooltip>
                    </Stack>

                    {item.description && (
                      <Typography
                        variant="body2"
                        color="text.secondary"
                        sx={{
                          mt: 1.5,
                          display: "-webkit-box",
                          WebkitLineClamp: 2,
                          WebkitBoxOrient: "vertical",
                          overflow: "hidden",
                        }}
                      >
                        {item.description}
                      </Typography>
                    )}

                    <Box sx={{ mt: 1.5 }}>
                      <FileBadge simplifiedFile={{ path: item.folder_uri, type: FileType.folder }} clickable />
                    </Box>

                    <Stack
                      direction="row"
                      spacing={2}
                      sx={{
                        mt: 1.75,
                        py: 1,
                        px: 1.25,
                        borderRadius: 1.5,
                        bgcolor: (theme) => theme.palette.background.default,
                        border: (theme) => `1px solid ${theme.palette.divider}`,
                        fontVariantNumeric: "tabular-nums",
                      }}
                    >
                      <Box>
                        <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                          {t("application:fileRequests.submissions")}
                        </Typography>
                        <Typography variant="body2" fontWeight={600}>
                          {item.submitted_count}
                          {item.max_files > 0 ? ` / ${item.max_files}` : ""}
                        </Typography>
                      </Box>
                      <Divider orientation="vertical" flexItem />
                      <Box>
                        <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                          {t("application:fileRequests.sizeLimit")}
                        </Typography>
                        <Typography variant="body2" fontWeight={600}>
                          {item.max_file_size > 0
                            ? sizeToString(item.max_file_size)
                            : t("application:fileRequests.unlimited")}
                        </Typography>
                      </Box>
                      <Divider orientation="vertical" flexItem />
                      <Box sx={{ minWidth: 0 }}>
                        <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                          {t("application:fileRequests.expiry")}
                        </Typography>
                        <Typography variant="body2" fontWeight={600} noWrap>
                          {item.expires_at ? (
                            <TimeBadge datetime={item.expires_at} variant="body2" fontWeight={600} />
                          ) : (
                            t("application:fileRequests.neverExpires")
                          )}
                        </Typography>
                      </Box>
                    </Stack>

                    {item.allowed_exts?.length > 0 && (
                      <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap sx={{ mt: 1.25 }}>
                        {item.allowed_exts.slice(0, 5).map((ext) => (
                          <Chip key={ext} size="small" label={ext} variant="outlined" sx={{ height: 20, fontSize: "0.7rem" }} />
                        ))}
                        {item.allowed_exts.length > 5 && (
                          <Chip
                            size="small"
                            label={`+${item.allowed_exts.length - 5}`}
                            variant="outlined"
                            sx={{ height: 20, fontSize: "0.7rem" }}
                          />
                        )}
                      </Stack>
                    )}

                    <Box sx={{ flexGrow: 1 }} />

                    <Divider sx={{ my: 1.5 }} />

                    <Stack direction="row" spacing={0.75} alignItems="center">
                      <SecondaryButton
                        size="small"
                        startIcon={<CopyOutlined fontSize="small" />}
                        onClick={() => copyToClipboard(collectUrl)}
                      >
                        {t("application:fileRequests.copyLink")}
                      </SecondaryButton>
                      <Tooltip title={t("application:fileRequests.openPublicPage")}>
                        <IconButton
                          size="small"
                          onClick={() => window.open(collectUrl, "_blank", "noopener,noreferrer")}
                        >
                          <Open fontSize="small" />
                        </IconButton>
                      </Tooltip>
                      <Box sx={{ flexGrow: 1 }} />
                      <Tooltip title={t("application:fileRequests.viewSubmissions")}>
                        <IconButton size="small" onClick={() => handleOpenSubmissions(item)}>
                          <HistoryOutlined fontSize="small" />
                        </IconButton>
                      </Tooltip>
                      <Tooltip title={t("application:fileRequests.editAction")}>
                        <IconButton
                          size="small"
                          onClick={() => {
                            setEditing(item);
                            setFormOpen(true);
                          }}
                        >
                          <Edit fontSize="small" />
                        </IconButton>
                      </Tooltip>
                      <Tooltip title={t("application:fileManager.delete")}>
                        <IconButton size="small" color="error" onClick={() => handleDelete(item)}>
                          <DeleteOutlined fontSize="small" />
                        </IconButton>
                      </Tooltip>
                    </Stack>
                  </Paper>
                </Grid>
              );
            })}
          </Grid>
        )}

        {totalPages > 1 && (
          <Stack direction="row" justifyContent="center" sx={{ mt: 3 }}>
            <Pagination count={totalPages} page={page} onChange={(_, p) => setPage(p)} color="primary" />
          </Stack>
        )}

        <FileRequestFormDialog
          open={formOpen}
          onClose={() => setFormOpen(false)}
          editing={editing}
          onSaved={() => loadList(page)}
        />

        <DraggableDialog
          title={
            submissionsTarget
              ? t("application:fileRequests.submissionsTitle", { title: submissionsTarget.title })
              : t("application:fileRequests.submissions")
          }
          showActions={false}
          dialogProps={{
            open: !!submissionsTarget,
            onClose: () => setSubmissionsTarget(null),
            fullWidth: true,
            maxWidth: "md",
          }}
        >
          <DialogContent>
            {submissionsLoading ? (
              <Stack spacing={1} sx={{ py: 2 }}>
                <Skeleton height={40} />
                <Skeleton height={40} />
                <Skeleton height={40} />
              </Stack>
            ) : submissions.length === 0 ? (
              <Nothing
                size={0.7}
                top={10}
                primary={t("application:fileRequests.noSubmissionsTitle")}
                secondary={t("application:fileRequests.noSubmissionsSubtitle")}
              />
            ) : (
              <>
                <Table size="small" sx={{ fontVariantNumeric: "tabular-nums" }}>
                  <TableHead>
                    <TableRow>
                      <TableCell>{t("application:fileRequests.colFileName")}</TableCell>
                      <TableCell>{t("application:fileRequests.colSize")}</TableCell>
                      <TableCell>{t("application:fileRequests.colSubmitter")}</TableCell>
                      <TableCell>{t("application:fileRequests.colNote")}</TableCell>
                      <TableCell>{t("application:fileRequests.colSubfolder")}</TableCell>
                      <TableCell>{t("application:fileRequests.colTime")}</TableCell>
                    </TableRow>
                  </TableHead>
                  <TableBody>
                    {submissions.map((sub) => (
                      <TableRow key={sub.id} hover>
                        <TableCell>
                          <Typography variant="body2" fontWeight={500}>
                            {sub.file_name}
                          </Typography>
                        </TableCell>
                        <TableCell>{sizeToString(sub.file_size)}</TableCell>
                        <TableCell>{sub.submitter_name || t("application:fileRequests.anonymous")}</TableCell>
                        <TableCell sx={{ maxWidth: 220 }}>
                          <Typography variant="caption" color="text.secondary">
                            {sub.submitter_note || "-"}
                          </Typography>
                        </TableCell>
                        <TableCell>{sub.target_subpath ? <Chip size="small" label={sub.target_subpath} /> : "-"}</TableCell>
                        <TableCell>
                          <TimeBadge datetime={sub.created_at} variant="caption" />
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
                {subTotalPages > 1 && (
                  <Stack direction="row" justifyContent="center" sx={{ mt: 2 }}>
                    <Pagination
                      size="small"
                      count={subTotalPages}
                      page={submissionsPage}
                      onChange={(_, nextPage) => {
                        setSubmissionsPage(nextPage);
                        if (submissionsTarget) {
                          loadSubmissions(submissionsTarget, nextPage);
                        }
                      }}
                    />
                  </Stack>
                )}
              </>
            )}
          </DialogContent>
        </DraggableDialog>
      </Container>
    </PageContainer>
  );
};

export default FileRequestList;
