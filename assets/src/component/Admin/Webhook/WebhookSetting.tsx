import {
  Alert,
  Box,
  Button,
  Checkbox,
  Chip,
  Container,
  DialogContent,
  Divider,
  FormControlLabel,
  FormGroup,
  IconButton,
  Pagination,
  Paper,
  Skeleton,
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
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  sendCreateWebhook,
  sendDeleteWebhook,
  sendListWebhookDeliveries,
  sendListWebhooks,
  sendTestWebhook,
  sendUpdateWebhook,
  WebhookDeliveryDTO,
  WebhookDTO,
} from "../../../api/extWebhooks.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { confirmOperation } from "../../../redux/thunks/dialog.ts";
import { copyToClipboard } from "../../../util";
import Nothing from "../../Common/Nothing.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import { DenseFilledTextField, NoWrapTableCell, SecondaryButton } from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import Add from "../../Icons/Add.tsx";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Edit from "../../Icons/Edit.tsx";
import HistoryOutlined from "../../Icons/HistoryOutlined.tsx";
import Play from "../../Icons/Play.tsx";
import ShieldFilled from "../../Icons/ShieldFilled.tsx";
import PageContainer from "../../Pages/PageContainer.tsx";
import PageHeader from "../../Pages/PageHeader.tsx";
import { validateWebhookForm, WEBHOOK_EVENT_OPTIONS } from "./webhookValidation.ts";

const PAGE_SIZE = 15;
const DELIVERIES_PAGE_SIZE = 12;

const WebhookSetting = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));

  const [items, setItems] = useState<WebhookDTO[]>([]);
  const [availableEvents, setAvailableEvents] = useState<string[]>([...WEBHOOK_EVENT_OPTIONS]);
  const [loading, setLoading] = useState(true);
  const [page, setPage] = useState(1);
  const [totalItems, setTotalItems] = useState(0);

  const [revealedSecret, setRevealedSecret] = useState<{ name: string; secret: string } | null>(null);

  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<WebhookDTO | null>(null);
  const [nameInput, setNameInput] = useState("");
  const [urlInput, setUrlInput] = useState("");
  const [secretInput, setSecretInput] = useState("");
  const [selectedEvents, setSelectedEvents] = useState<string[]>(["upload.completed"]);
  const [maxRetriesInput, setMaxRetriesInput] = useState("3");
  const [enabledInput, setEnabledInput] = useState(true);
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);

  const [testingId, setTestingId] = useState<string | null>(null);

  const [historyTarget, setHistoryTarget] = useState<WebhookDTO | null>(null);
  const [deliveries, setDeliveries] = useState<WebhookDeliveryDTO[]>([]);
  const [deliveriesLoading, setDeliveriesLoading] = useState(false);
  const [deliveriesPage, setDeliveriesPage] = useState(1);
  const [deliveriesTotal, setDeliveriesTotal] = useState(0);
  const [expandedDeliveryId, setExpandedDeliveryId] = useState<string | null>(null);

  const loadList = useCallback(
    async (targetPage = page) => {
      setLoading(true);
      try {
        const res = await dispatch(sendListWebhooks(targetPage, PAGE_SIZE));
        setItems(res.items || []);
        if (res.available_events?.length) {
          setAvailableEvents(res.available_events);
        }
        setTotalItems(res.pagination?.total_items ?? (res.items?.length || 0));
      } catch {
        // handled
      } finally {
        setLoading(false);
      }
    },
    [dispatch, page],
  );

  useEffect(() => {
    loadList(page);
  }, [loadList, page]);

  const openCreateDialog = useCallback(() => {
    setEditing(null);
    setNameInput("");
    setUrlInput("");
    setSecretInput("");
    setSelectedEvents(["upload.completed", "file_request.submitted"]);
    setMaxRetriesInput("3");
    setEnabledInput(true);
    setFormError(null);
    setFormOpen(true);
  }, []);

  const openEditDialog = useCallback((hook: WebhookDTO) => {
    setEditing(hook);
    setNameInput(hook.name);
    setUrlInput(hook.url);
    setSecretInput("");
    setSelectedEvents(hook.events || []);
    setMaxRetriesInput(String(hook.max_retries ?? 3));
    setEnabledInput(hook.enabled);
    setFormError(null);
    setFormOpen(true);
  }, []);

  const toggleEvent = useCallback((ev: string) => {
    setSelectedEvents((prev) => (prev.includes(ev) ? prev.filter((x) => x !== ev) : [...prev, ev]));
  }, []);

  const handleSave = useCallback(async () => {
    setFormError(null);
    const retriesNum = Number(maxRetriesInput.trim() || "0");
    const validation = validateWebhookForm({
      name: nameInput,
      url: urlInput,
      events: selectedEvents,
      max_retries: retriesNum,
    });
    if (!validation.ok) {
      setFormError(t(`dashboard:webhooks.errors.${validation.code}`));
      return;
    }

    setSaving(true);
    try {
      if (editing) {
        const updated = await dispatch(
          sendUpdateWebhook(editing.id, {
            name: nameInput.trim(),
            url: urlInput.trim(),
            ...(secretInput.trim() ? { secret: secretInput.trim() } : {}),
            events: selectedEvents,
            enabled: enabledInput,
            max_retries: retriesNum,
          }),
        );
        setItems((prev) => prev.map((it) => (it.id === editing.id ? updated : it)));
        enqueueSnackbar(t("dashboard:webhooks.updated"), { variant: "success", action: DefaultCloseAction });
      } else {
        const created = await dispatch(
          sendCreateWebhook({
            name: nameInput.trim(),
            url: urlInput.trim(),
            ...(secretInput.trim() ? { secret: secretInput.trim() } : {}),
            events: selectedEvents,
            enabled: enabledInput,
            max_retries: retriesNum,
          }),
        );
        if (created.generated_secret) {
          setRevealedSecret({ name: created.name, secret: created.generated_secret });
        }
        enqueueSnackbar(t("dashboard:webhooks.created"), { variant: "success", action: DefaultCloseAction });
        loadList(page);
      }
      setFormOpen(false);
    } catch {
      // handled
    } finally {
      setSaving(false);
    }
  }, [dispatch, editing, enabledInput, loadList, maxRetriesInput, nameInput, page, secretInput, selectedEvents, t, urlInput]);

  const handleToggleEnabled = useCallback(
    async (hook: WebhookDTO) => {
      try {
        const updated = await dispatch(sendUpdateWebhook(hook.id, { enabled: !hook.enabled }));
        setItems((prev) => prev.map((it) => (it.id === hook.id ? updated : it)));
      } catch {
        // handled
      }
    },
    [dispatch],
  );

  const handleTest = useCallback(
    async (hook: WebhookDTO) => {
      setTestingId(hook.id);
      try {
        const delivery = await dispatch(sendTestWebhook(hook.id));
        if (delivery.status === "success") {
          enqueueSnackbar(
            t("dashboard:webhooks.testSuccess", { status: delivery.http_status ?? 200, ms: delivery.duration_ms }),
            { variant: "success", action: DefaultCloseAction },
          );
        } else {
          enqueueSnackbar(
            t("dashboard:webhooks.testFailed", { reason: delivery.error_message || delivery.status }),
            { variant: "warning", action: DefaultCloseAction },
          );
        }
        loadList(page);
      } catch {
        // handled
      } finally {
        setTestingId(null);
      }
    },
    [dispatch, loadList, page, t],
  );

  const handleDelete = useCallback(
    (hook: WebhookDTO) => {
      dispatch(confirmOperation(t("dashboard:webhooks.deleteConfirm", { name: hook.name }))).then(async () => {
        try {
          await dispatch(sendDeleteWebhook(hook.id));
          enqueueSnackbar(t("dashboard:webhooks.deleted"), { variant: "success", action: DefaultCloseAction });
          loadList(page);
        } catch {
          // handled
        }
      });
    },
    [dispatch, loadList, page, t],
  );

  const loadDeliveries = useCallback(
    async (hook: WebhookDTO, targetPage: number) => {
      setDeliveriesLoading(true);
      try {
        const res = await dispatch(sendListWebhookDeliveries(hook.id, targetPage, DELIVERIES_PAGE_SIZE));
        setDeliveries(res.items || []);
        setDeliveriesTotal(res.pagination?.total_items ?? (res.items?.length || 0));
      } catch {
        // handled
      } finally {
        setDeliveriesLoading(false);
      }
    },
    [dispatch],
  );

  const openDeliveries = useCallback(
    (hook: WebhookDTO) => {
      setHistoryTarget(hook);
      setDeliveriesPage(1);
      setExpandedDeliveryId(null);
      loadDeliveries(hook, 1);
    },
    [loadDeliveries],
  );

  const totalPages = Math.max(1, Math.ceil(totalItems / PAGE_SIZE));
  const deliveryTotalPages = Math.max(1, Math.ceil(deliveriesTotal / DELIVERIES_PAGE_SIZE));

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("dashboard:nav.webhooks")}
          loading={loading}
          onRefresh={() => loadList(page)}
          secondaryAction={
            <Button variant="contained" startIcon={<Add />} onClick={openCreateDialog}>
              {t("dashboard:webhooks.addButton")}
            </Button>
          }
        />

        <Typography variant="body2" color="text.secondary" sx={{ mt: -2.5, mb: 2.5 }}>
          {t("dashboard:webhooks.subtitle")}
        </Typography>

        {revealedSecret && (
          <Alert
            severity="success"
            sx={{ mb: 2.5, border: (theme) => `1px solid ${theme.palette.divider}` }}
            action={
              <Stack direction="row" spacing={1}>
                <SecondaryButton size="small" startIcon={<CopyOutlined />} onClick={() => copyToClipboard(revealedSecret.secret)}>
                  {t("dashboard:webhooks.copySecret")}
                </SecondaryButton>
                <Button size="small" onClick={() => setRevealedSecret(null)}>
                  {t("dashboard:webhooks.dismissSecret")}
                </Button>
              </Stack>
            }
          >
            <Typography variant="body2" fontWeight={600}>
              {t("dashboard:webhooks.generatedSecretTitle", { name: revealedSecret.name })}
            </Typography>
            <Typography variant="caption" sx={{ fontFamily: "monospace", wordBreak: "break-all" }}>
              {revealedSecret.secret}
            </Typography>
          </Alert>
        )}

        {loading && items.length === 0 ? (
          <Stack spacing={1.25}>
            <Skeleton variant="rounded" height={52} />
            <Skeleton variant="rounded" height={52} />
            <Skeleton variant="rounded" height={52} />
          </Stack>
        ) : items.length === 0 ? (
          <Nothing
            primary={t("dashboard:webhooks.emptyTitle")}
            secondary={t("dashboard:webhooks.emptySubtitle")}
          />
        ) : isMobile ? (
          <Paper
            variant="outlined"
            sx={{
              borderRadius: 2,
              fontVariantNumeric: "tabular-nums",
            }}
          >
            <Stack divider={<Divider />}>
              {items.map((hook) => (
                <Box key={hook.id} sx={{ p: 1.5 }}>
                  <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                    <Typography variant="body2" fontWeight={600} noWrap sx={{ minWidth: 0 }}>
                      {hook.name}
                    </Typography>
                    <Switch size="small" checked={hook.enabled} onChange={() => handleToggleEnabled(hook)} />
                  </Stack>
                  <Typography
                    variant="caption"
                    color="text.secondary"
                    sx={{ display: "block", fontFamily: "monospace", overflowWrap: "anywhere", mt: 0.25 }}
                  >
                    {hook.url}
                  </Typography>
                  <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap sx={{ mt: 1 }}>
                    {(hook.events || []).map((ev) => (
                      <Chip key={ev} size="small" label={ev} variant="outlined" sx={{ height: 22, fontSize: "0.72rem" }} />
                    ))}
                  </Stack>
                  <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1} sx={{ mt: 1 }}>
                    <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
                      <Stack direction="row" spacing={0.5} alignItems="center">
                        <ShieldFilled sx={{ fontSize: 15, color: "primary.main" }} />
                        <Typography variant="caption" sx={{ fontFamily: "monospace" }}>
                          {hook.secret_preview || (hook.has_secret ? "••••" : "-")}
                        </Typography>
                      </Stack>
                      {hook.last_delivered_at ? (
                        <Chip
                          size="small"
                          color={
                            hook.last_error
                              ? "error"
                              : hook.last_status_code && hook.last_status_code < 300
                                ? "success"
                                : "default"
                          }
                          label={hook.last_status_code ? `HTTP ${hook.last_status_code}` : hook.last_error || "Error"}
                          sx={{ height: 20, fontSize: "0.72rem" }}
                        />
                      ) : (
                        <Typography variant="caption" color="text.secondary">
                          {t("dashboard:webhooks.neverDelivered")}
                        </Typography>
                      )}
                    </Stack>
                    <Stack direction="row" spacing={0.25} sx={{ flexShrink: 0 }}>
                      <IconButton size="small" disabled={testingId === hook.id} onClick={() => handleTest(hook)}>
                        <Play fontSize="small" />
                      </IconButton>
                      <IconButton size="small" onClick={() => openDeliveries(hook)}>
                        <HistoryOutlined fontSize="small" />
                      </IconButton>
                      <IconButton size="small" onClick={() => openEditDialog(hook)}>
                        <Edit fontSize="small" />
                      </IconButton>
                      <IconButton size="small" color="error" onClick={() => handleDelete(hook)}>
                        <DeleteOutlined fontSize="small" />
                      </IconButton>
                    </Stack>
                  </Stack>
                </Box>
              ))}
            </Stack>
          </Paper>
        ) : (
          <TableContainer
            component={Paper}
            elevation={0}
            sx={{
              borderRadius: 2,
              border: (theme) => `1px solid ${theme.palette.divider}`,
              fontVariantNumeric: "tabular-nums",
            }}
          >
            <Table size="small">
              <TableHead>
                <TableRow>
                  <NoWrapTableCell>{t("dashboard:webhooks.colName")}</NoWrapTableCell>
                  <NoWrapTableCell>{t("dashboard:webhooks.colEvents")}</NoWrapTableCell>
                  <NoWrapTableCell>{t("dashboard:webhooks.colSecret")}</NoWrapTableCell>
                  <NoWrapTableCell>{t("dashboard:webhooks.colStatus")}</NoWrapTableCell>
                  <NoWrapTableCell>{t("dashboard:webhooks.colEnabled")}</NoWrapTableCell>
                  <NoWrapTableCell align="right">{t("dashboard:webhooks.colActions")}</NoWrapTableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {items.map((hook) => (
                  <TableRow key={hook.id} hover>
                    <TableCell sx={{ minWidth: 320, maxWidth: 440 }}>
                      <Typography variant="body2" fontWeight={600}>
                        {hook.name}
                      </Typography>
                      <Typography variant="caption" color="text.secondary" sx={{ fontFamily: "monospace", overflowWrap: "anywhere" }}>
                        {hook.url}
                      </Typography>
                    </TableCell>
                    <TableCell>
                      <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                        {(hook.events || []).map((ev) => (
                          <Chip key={ev} size="small" label={ev} variant="outlined" sx={{ height: 22, fontSize: "0.72rem" }} />
                        ))}
                      </Stack>
                    </TableCell>
                    <TableCell>
                      <Stack direction="row" spacing={0.5} alignItems="center">
                        <ShieldFilled sx={{ fontSize: 15, color: "primary.main" }} />
                        <Typography variant="caption" sx={{ fontFamily: "monospace" }}>
                          {hook.secret_preview || (hook.has_secret ? "••••" : "-")}
                        </Typography>
                      </Stack>
                    </TableCell>
                    <TableCell>
                      {hook.last_delivered_at ? (
                        <Tooltip title={hook.last_error || ""}>
                          <Stack spacing={0.25}>
                            <Chip
                              size="small"
                              color={
                                hook.last_error
                                  ? "error"
                                  : hook.last_status_code && hook.last_status_code < 300
                                    ? "success"
                                    : "default"
                              }
                              label={
                                hook.last_status_code ? `HTTP ${hook.last_status_code}` : hook.last_error || "Error"
                              }
                              sx={{ height: 20, fontSize: "0.72rem", width: "fit-content" }}
                            />
                            <TimeBadge datetime={hook.last_delivered_at} variant="caption" color="text.secondary" />
                          </Stack>
                        </Tooltip>
                      ) : (
                        <Typography variant="caption" color="text.secondary">
                          {t("dashboard:webhooks.neverDelivered")}
                        </Typography>
                      )}
                    </TableCell>
                    <TableCell>
                      <Switch size="small" checked={hook.enabled} onChange={() => handleToggleEnabled(hook)} />
                    </TableCell>
                    <TableCell align="right">
                      <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                        <Tooltip title={t("dashboard:webhooks.testAction")}>
                          <span>
                            <IconButton
                              size="small"
                              disabled={testingId === hook.id}
                              onClick={() => handleTest(hook)}
                            >
                              <Play fontSize="small" />
                            </IconButton>
                          </span>
                        </Tooltip>
                        <Tooltip title={t("dashboard:webhooks.historyAction")}>
                          <IconButton size="small" onClick={() => openDeliveries(hook)}>
                            <HistoryOutlined fontSize="small" />
                          </IconButton>
                        </Tooltip>
                        <Tooltip title={t("dashboard:webhooks.editAction")}>
                          <IconButton size="small" onClick={() => openEditDialog(hook)}>
                            <Edit fontSize="small" />
                          </IconButton>
                        </Tooltip>
                        <Tooltip title={t("dashboard:webhooks.deleteAction")}>
                          <IconButton size="small" color="error" onClick={() => handleDelete(hook)}>
                            <DeleteOutlined fontSize="small" />
                          </IconButton>
                        </Tooltip>
                      </Stack>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </TableContainer>
        )}

        {totalPages > 1 && (
          <Stack direction="row" justifyContent="center" sx={{ mt: 2.5 }}>
            <Pagination count={totalPages} page={page} onChange={(_, p) => setPage(p)} color="primary" />
          </Stack>
        )}

        <DraggableDialog
          title={editing ? t("dashboard:webhooks.editTitle") : t("dashboard:webhooks.createTitle")}
          showActions
          showCancel
          okText={editing ? t("dashboard:webhooks.saveButton") : t("dashboard:webhooks.createButton")}
          loading={saving}
          onAccept={handleSave}
          dialogProps={{
            open: formOpen,
            onClose: () => setFormOpen(false),
            fullWidth: true,
            maxWidth: "sm",
          }}
        >
          <DialogContent sx={{ pt: 1 }}>
            <Stack spacing={2}>
              {formError && <Alert severity="error">{formError}</Alert>}
              <DenseFilledTextField
                fullWidth
                required
                label={t("dashboard:webhooks.nameLabel")}
                placeholder="PageNest Audit Receiver"
                value={nameInput}
                onChange={(e) => setNameInput(e.target.value)}
              />
              <DenseFilledTextField
                fullWidth
                required
                label={t("dashboard:webhooks.urlLabel")}
                placeholder="https://hooks.example.com/pagenest"
                helperText={t("dashboard:webhooks.urlHelper")}
                value={urlInput}
                onChange={(e) => setUrlInput(e.target.value)}
              />
              <DenseFilledTextField
                fullWidth
                type="password"
                label={t("dashboard:webhooks.secretLabel")}
                placeholder={
                  editing
                    ? t("dashboard:webhooks.secretKeepPlaceholder")
                    : t("dashboard:webhooks.secretAutoPlaceholder")
                }
                helperText={t("dashboard:webhooks.secretHelper")}
                value={secretInput}
                onChange={(e) => setSecretInput(e.target.value)}
              />
              <Box>
                <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                  {t("dashboard:webhooks.eventsLabel")}
                </Typography>
                <FormGroup row>
                  {availableEvents.map((ev) => (
                    <FormControlLabel
                      key={ev}
                      control={
                        <Checkbox size="small" checked={selectedEvents.includes(ev)} onChange={() => toggleEvent(ev)} />
                      }
                      label={<Typography variant="body2">{ev}</Typography>}
                    />
                  ))}
                </FormGroup>
              </Box>
              <Stack direction="row" spacing={2} alignItems="center">
                <DenseFilledTextField
                  type="number"
                  label={t("dashboard:webhooks.maxRetriesLabel")}
                  inputProps={{ min: 0, max: 10, step: 1 }}
                  value={maxRetriesInput}
                  onChange={(e) => setMaxRetriesInput(e.target.value)}
                  sx={{ width: 180 }}
                />
                <FormControlLabel
                  control={<Switch checked={enabledInput} onChange={(e) => setEnabledInput(e.target.checked)} />}
                  label={<Typography variant="body2">{t("dashboard:webhooks.enabledLabel")}</Typography>}
                />
              </Stack>
            </Stack>
          </DialogContent>
        </DraggableDialog>

        <DraggableDialog
          title={
            historyTarget
              ? t("dashboard:webhooks.historyTitle", { name: historyTarget.name })
              : t("dashboard:webhooks.historyAction")
          }
          showActions={false}
          dialogProps={{
            open: !!historyTarget,
            onClose: () => setHistoryTarget(null),
            fullWidth: true,
            maxWidth: "md",
          }}
        >
          <DialogContent>
            {deliveriesLoading ? (
              <Stack spacing={1} sx={{ py: 2 }}>
                <Skeleton height={40} />
                <Skeleton height={40} />
                <Skeleton height={40} />
              </Stack>
            ) : deliveries.length === 0 ? (
              <Nothing
                size={0.7}
                top={10}
                primary={t("dashboard:webhooks.noDeliveriesTitle")}
                secondary={t("dashboard:webhooks.noDeliveriesSubtitle")}
              />
            ) : (
              <>
                <Table size="small" sx={{ fontVariantNumeric: "tabular-nums" }}>
                  <TableHead>
                    <TableRow>
                      <TableCell>{t("dashboard:webhooks.colDeliveryEvent")}</TableCell>
                      <TableCell>{t("dashboard:webhooks.colDeliveryStatus")}</TableCell>
                      <TableCell>{t("dashboard:webhooks.colDeliveryAttempts")}</TableCell>
                      <TableCell>{t("dashboard:webhooks.colDeliveryLatency")}</TableCell>
                      <TableCell>{t("dashboard:webhooks.colDeliveryTime")}</TableCell>
                    </TableRow>
                  </TableHead>
                  <TableBody>
                    {deliveries.map((d) => {
                      const expanded = expandedDeliveryId === d.id;
                      return (
                        <TableRow
                          key={d.id}
                          hover
                          onClick={() => setExpandedDeliveryId(expanded ? null : d.id)}
                          sx={{ cursor: "pointer" }}
                        >
                          <TableCell colSpan={expanded ? 5 : 1}>
                            <Stack direction="row" spacing={1} alignItems="center">
                              <Chip size="small" label={d.event} variant="outlined" sx={{ height: 22 }} />
                              {expanded && (
                                <Typography variant="caption" color="text.secondary" sx={{ fontFamily: "monospace" }}>
                                  {d.delivery_id}
                                </Typography>
                              )}
                            </Stack>
                            {expanded && (
                              <Box
                                sx={{
                                  mt: 1,
                                  p: 1.25,
                                  borderRadius: 1.5,
                                  bgcolor: (theme) => theme.palette.background.default,
                                  border: (theme) => `1px solid ${theme.palette.divider}`,
                                }}
                              >
                                {d.error_message && (
                                  <Typography variant="caption" color="error" sx={{ display: "block", mb: 0.75 }}>
                                    {d.error_message}
                                  </Typography>
                                )}
                                <Typography
                                  component="pre"
                                  variant="caption"
                                  sx={{ m: 0, whiteSpace: "pre-wrap", wordBreak: "break-all", fontFamily: "monospace" }}
                                >
                                  {d.payload}
                                </Typography>
                                {d.response_body && (
                                  <>
                                    <Divider sx={{ my: 0.75 }} />
                                    <Typography
                                      component="pre"
                                      variant="caption"
                                      color="text.secondary"
                                      sx={{ m: 0, whiteSpace: "pre-wrap", wordBreak: "break-all", fontFamily: "monospace" }}
                                    >
                                      {d.response_body}
                                    </Typography>
                                  </>
                                )}
                              </Box>
                            )}
                          </TableCell>
                          {!expanded && (
                            <>
                              <TableCell>
                                <Chip
                                  size="small"
                                  color={d.status === "success" ? "success" : d.status === "pending" ? "default" : "error"}
                                  label={d.http_status ? `${d.status} (${d.http_status})` : d.status}
                                  sx={{ height: 20, fontSize: "0.72rem" }}
                                />
                              </TableCell>
                              <TableCell>{d.attempt_count}</TableCell>
                              <TableCell>{d.duration_ms} ms</TableCell>
                              <TableCell>
                                <TimeBadge datetime={d.created_at} variant="caption" />
                              </TableCell>
                            </>
                          )}
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
                {deliveryTotalPages > 1 && (
                  <Stack direction="row" justifyContent="center" sx={{ mt: 2 }}>
                    <Pagination
                      size="small"
                      count={deliveryTotalPages}
                      page={deliveriesPage}
                      onChange={(_, nextPage) => {
                        setDeliveriesPage(nextPage);
                        if (historyTarget) {
                          loadDeliveries(historyTarget, nextPage);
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

export default WebhookSetting;
