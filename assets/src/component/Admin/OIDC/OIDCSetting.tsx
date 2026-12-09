import { LoadingButton } from "@mui/lab";
import {
  Alert,
  Box,
  Button,
  Chip,
  Container,
  DialogContent,
  Divider,
  FormControl,
  FormControlLabel,
  Grid,
  IconButton,
  MenuItem,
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
import { getGroupList } from "../../../api/api.ts";
import { GroupEnt } from "../../../api/dashboard.ts";
import {
  AdminOIDCProviderDTO,
  OIDCProviderType,
  sendCreateOIDCProvider,
  sendDeleteOIDCProvider,
  sendDiscoverOIDCProvider,
  sendListAdminOIDCProviders,
  sendUpdateOIDCProvider,
} from "../../../api/extAdminOps.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { confirmOperation } from "../../../redux/thunks/dialog.ts";
import Nothing from "../../Common/Nothing.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import {
  DenseFilledTextField,
  DenseSelect,
  SecondaryButton,
  StyledTableContainerPaper,
} from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import Add from "../../Icons/Add.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Edit from "../../Icons/Edit.tsx";
import LockClosedOutlined from "../../Icons/LockClosedOutlined.tsx";
import Search from "../../Icons/Search.tsx";
import PageContainer from "../../Pages/PageContainer.tsx";
import PageHeader from "../../Pages/PageHeader.tsx";
import {
  buildPresetFormValues,
  groupMappingRowsToRecord,
  OIDC_PRESETS,
  OIDCProviderFormValues,
  recordToGroupMappingRows,
  validateOIDCProviderForm,
} from "./oidcConfigLogic.ts";

const ANONYMOUS_GROUP_ID = 3;
const PRESET_TYPES: OIDCProviderType[] = ["authentik", "authelia", "keycloak", "github", "oidc"];

const OIDCSetting = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));

  const [providers, setProviders] = useState<AdminOIDCProviderDTO[]>([]);
  const [groups, setGroups] = useState<GroupEnt[]>([]);
  const [loading, setLoading] = useState(true);

  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<AdminOIDCProviderDTO | null>(null);
  const [form, setForm] = useState<OIDCProviderFormValues>(() => buildPresetFormValues("authentik"));
  const [saving, setSaving] = useState(false);
  const [discovering, setDiscovering] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [provList, grpList] = await Promise.all([
        dispatch(sendListAdminOIDCProviders()),
        dispatch(getGroupList({ page: 1, page_size: 200, order_by: "id", order_direction: "asc" })),
      ]);
      setProviders(provList || []);
      setGroups((grpList.groups || []).filter((g) => g.id !== ANONYMOUS_GROUP_ID));
    } catch {
      // handled by request middleware
    } finally {
      setLoading(false);
    }
  }, [dispatch]);

  useEffect(() => {
    loadData();
  }, [loadData]);

  const groupNameById = (id?: number) => {
    if (!id) return "-";
    return groups.find((g) => g.id === id)?.name || `#${id}`;
  };

  const openCreate = (presetType: OIDCProviderType = "authentik") => {
    setEditing(null);
    setForm(buildPresetFormValues(presetType));
    setFormError(null);
    setDialogOpen(true);
  };

  const openEdit = (item: AdminOIDCProviderDTO) => {
    setEditing(item);
    setForm({
      slug: item.slug,
      name: item.name,
      provider_type: item.provider_type,
      enabled: item.enabled,
      issuer_url: item.issuer_url || "",
      auth_url: item.auth_url || "",
      token_url: item.token_url || "",
      userinfo_url: item.userinfo_url || "",
      jwks_url: item.jwks_url || "",
      client_id: item.client_id,
      client_secret: "",
      scopes: item.scopes,
      auto_register: item.auto_register,
      allow_link_by_email: item.allow_link_by_email,
      default_group_id: item.default_group_id ?? "",
      group_claim: item.group_claim || "groups",
      group_mapping_rows: recordToGroupMappingRows(item.group_mapping),
      icon: item.icon || item.provider_type,
      sort_order: item.sort_order,
    });
    setFormError(null);
    setDialogOpen(true);
  };

  const handleApplyPreset = (ptype: OIDCProviderType) => {
    const preset = buildPresetFormValues(ptype);
    setForm((prev) => ({
      ...prev,
      provider_type: ptype,
      slug: editing ? prev.slug : preset.slug,
      name: editing ? prev.name : preset.name,
      icon: preset.icon,
      scopes: preset.scopes,
      group_claim: preset.group_claim,
      auth_url: ptype === "github" ? preset.auth_url : prev.auth_url,
      token_url: ptype === "github" ? preset.token_url : prev.token_url,
      userinfo_url: ptype === "github" ? preset.userinfo_url : prev.userinfo_url,
    }));
  };

  const handleDiscover = async () => {
    if (!form.issuer_url.trim()) {
      setFormError(t("dashboard:oidc.discoveryRequiresIssuer"));
      return;
    }
    setDiscovering(true);
    setFormError(null);
    try {
      const doc = await dispatch(sendDiscoverOIDCProvider(form.issuer_url.trim()));
      setForm((prev) => ({
        ...prev,
        issuer_url: doc.issuer || prev.issuer_url,
        auth_url: doc.authorization_endpoint || prev.auth_url,
        token_url: doc.token_endpoint || prev.token_url,
        userinfo_url: doc.userinfo_endpoint || prev.userinfo_url,
        jwks_url: doc.jwks_uri || prev.jwks_url,
      }));
      enqueueSnackbar(t("dashboard:oidc.discoverySuccess"), {
        variant: "success",
        action: DefaultCloseAction,
      });
    } catch (e: unknown) {
      setFormError(e instanceof Error ? e.message : t("dashboard:oidc.discoveryFailed"));
    } finally {
      setDiscovering(false);
    }
  };

  const handleSave = async () => {
    const valid = validateOIDCProviderForm(form);
    if (!valid.ok) {
      setFormError(t(`dashboard:oidc.validation_${valid.code}`));
      return;
    }

    setSaving(true);
    setFormError(null);
    const groupMapping = groupMappingRowsToRecord(form.group_mapping_rows);
    const defaultGid = form.default_group_id === "" ? null : Number(form.default_group_id);

    try {
      if (editing) {
        await dispatch(
          sendUpdateOIDCProvider(editing.id, {
            slug: form.slug.trim().toLowerCase(),
            name: form.name.trim(),
            provider_type: form.provider_type,
            enabled: form.enabled,
            issuer_url: form.issuer_url.trim(),
            auth_url: form.auth_url.trim(),
            token_url: form.token_url.trim(),
            userinfo_url: form.userinfo_url.trim(),
            jwks_url: form.jwks_url.trim(),
            client_id: form.client_id.trim(),
            client_secret: form.client_secret.trim() ? form.client_secret.trim() : undefined,
            scopes: form.scopes.trim(),
            auto_register: form.auto_register,
            allow_link_by_email: form.allow_link_by_email,
            default_group_id: defaultGid ?? undefined,
            clear_default_group: defaultGid === null,
            group_claim: form.group_claim.trim() || "groups",
            group_mapping: groupMapping,
            icon: form.icon.trim(),
            sort_order: Number(form.sort_order) || 0,
          }),
        );
        enqueueSnackbar(t("dashboard:oidc.updated"), { variant: "success", action: DefaultCloseAction });
      } else {
        await dispatch(
          sendCreateOIDCProvider({
            slug: form.slug.trim().toLowerCase(),
            name: form.name.trim(),
            provider_type: form.provider_type,
            enabled: form.enabled,
            issuer_url: form.issuer_url.trim(),
            auth_url: form.auth_url.trim(),
            token_url: form.token_url.trim(),
            userinfo_url: form.userinfo_url.trim(),
            jwks_url: form.jwks_url.trim(),
            client_id: form.client_id.trim(),
            client_secret: form.client_secret.trim(),
            scopes: form.scopes.trim(),
            auto_register: form.auto_register,
            allow_link_by_email: form.allow_link_by_email,
            default_group_id: defaultGid,
            group_claim: form.group_claim.trim() || "groups",
            group_mapping: groupMapping,
            icon: form.icon.trim(),
            sort_order: Number(form.sort_order) || 0,
          }),
        );
        enqueueSnackbar(t("dashboard:oidc.created"), { variant: "success", action: DefaultCloseAction });
      }
      setDialogOpen(false);
      loadData();
    } catch {
      // handled
    } finally {
      setSaving(false);
    }
  };

  const handleToggleEnabled = async (item: AdminOIDCProviderDTO, enabled: boolean) => {
    try {
      await dispatch(sendUpdateOIDCProvider(item.id, { enabled }));
      setProviders((prev) => prev.map((p) => (p.id === item.id ? { ...p, enabled } : p)));
    } catch {
      // handled
    }
  };

  const handleDelete = (item: AdminOIDCProviderDTO) => {
    dispatch(confirmOperation(t("dashboard:oidc.deleteConfirm", { name: item.name }))).then(async () => {
      try {
        await dispatch(sendDeleteOIDCProvider(item.id));
        enqueueSnackbar(t("dashboard:oidc.deleted"), { variant: "success", action: DefaultCloseAction });
        loadData();
      } catch {
        // handled
      }
    });
  };

  const addMappingRow = () => {
    setForm((prev) => ({
      ...prev,
      group_mapping_rows: [...prev.group_mapping_rows, { claim: "", groupId: groups[0]?.id ?? "" }],
    }));
  };

  const updateMappingRow = (idx: number, patch: Partial<{ claim: string; groupId: number | "" }>) => {
    setForm((prev) => ({
      ...prev,
      group_mapping_rows: prev.group_mapping_rows.map((r, i) => (i === idx ? { ...r, ...patch } : r)),
    }));
  };

  const removeMappingRow = (idx: number) => {
    setForm((prev) => ({
      ...prev,
      group_mapping_rows: prev.group_mapping_rows.filter((_, i) => i !== idx),
    }));
  };

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("dashboard:nav.oidc")}
          loading={loading}
          onRefresh={loadData}
          secondaryAction={
            <Button variant="contained" startIcon={<Add />} onClick={() => openCreate("authentik")}>
              {t("dashboard:oidc.addButton")}
            </Button>
          }
        />

        <Typography variant="body2" color="text.secondary" sx={{ mt: -2.5, mb: 2.5 }}>
          {t("dashboard:oidc.subtitle")}
        </Typography>

        <Alert
          severity="info"
          sx={{
            mb: 2.5,
            border: (theme) => `1px solid ${theme.palette.divider}`,
            "& .MuiAlert-message": {
              minWidth: 0,
              overflowWrap: "anywhere",
              wordBreak: "break-word",
            },
          }}
        >
          {t("dashboard:oidc.callbackHint", {
            pattern: `${window.location.origin}/api/ext/v1/auth/oidc/<slug>/callback`,
          })}
        </Alert>

        <StyledTableContainerPaper>
          {isMobile ? (
            <Stack divider={<Divider />}>
              {loading ? (
                [...Array(3)].map((_, i) => (
                  <Box key={i} sx={{ p: 1.5 }}>
                    <Skeleton height={48} />
                  </Box>
                ))
              ) : providers.length === 0 ? (
                <Box sx={{ py: 5, px: 2, textAlign: "center" }}>
                  <Nothing primary={t("dashboard:oidc.emptyTitle")} secondary={t("dashboard:oidc.emptyDesc")} />
                </Box>
              ) : (
                providers.map((item) => {
                  const mapCount = Object.keys(item.group_mapping || {}).length;
                  return (
                    <Box key={item.id} sx={{ p: 1.5 }}>
                      <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                        <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
                          <LockClosedOutlined fontSize="small" color="action" sx={{ flexShrink: 0 }} />
                          <Box sx={{ minWidth: 0 }}>
                            <Typography variant="subtitle2" noWrap>
                              {item.name}
                            </Typography>
                            <Typography
                              variant="caption"
                              color="text.secondary"
                              noWrap
                              sx={{ display: "block", fontFamily: "monospace" }}
                            >
                              {item.slug}
                            </Typography>
                          </Box>
                        </Stack>
                        <Stack direction="row" spacing={0.25} alignItems="center" sx={{ flexShrink: 0 }}>
                          <Switch
                            size="small"
                            checked={item.enabled}
                            onChange={(e) => handleToggleEnabled(item, e.target.checked)}
                          />
                          <IconButton size="small" onClick={() => openEdit(item)}>
                            <Edit fontSize="small" />
                          </IconButton>
                          <IconButton size="small" color="error" onClick={() => handleDelete(item)}>
                            <DeleteOutlined fontSize="small" />
                          </IconButton>
                        </Stack>
                      </Stack>
                      <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap sx={{ mt: 1 }}>
                        <Chip size="small" label={OIDC_PRESETS[item.provider_type]?.name || item.provider_type} />
                        {item.auto_register && (
                          <Chip size="small" variant="outlined" label={t("dashboard:oidc.autoRegisterShort")} />
                        )}
                        {item.allow_link_by_email && (
                          <Chip size="small" variant="outlined" label={t("dashboard:oidc.emailLinkShort")} />
                        )}
                        {item.default_group_id && (
                          <Chip size="small" variant="outlined" label={groupNameById(item.default_group_id)} />
                        )}
                      </Stack>
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        sx={{ display: "block", mt: 0.75, fontVariantNumeric: "tabular-nums" }}
                      >
                        {t("dashboard:oidc.colMappings")}: {mapCount} · <TimeBadge datetime={item.updated_at} />
                      </Typography>
                    </Box>
                  );
                })
              )}
            </Stack>
          ) : (
          <TableContainer>
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>{t("dashboard:oidc.colProvider")}</TableCell>
                  <TableCell>{t("dashboard:oidc.colType")}</TableCell>
                  <TableCell>{t("dashboard:oidc.colPolicy")}</TableCell>
                  <TableCell align="right">{t("dashboard:oidc.colMappings")}</TableCell>
                  <TableCell>{t("dashboard:oidc.colEnabled")}</TableCell>
                  <TableCell>{t("dashboard:oidc.colUpdated")}</TableCell>
                  <TableCell align="right">{t("dashboard:oidc.colActions")}</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {loading ? (
                  [...Array(3)].map((_, i) => (
                    <TableRow key={i}>
                      <TableCell colSpan={7}>
                        <Skeleton height={32} />
                      </TableCell>
                    </TableRow>
                  ))
                ) : providers.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={7} align="center" sx={{ py: 5 }}>
                      <Nothing primary={t("dashboard:oidc.emptyTitle")} secondary={t("dashboard:oidc.emptyDesc")} />
                    </TableCell>
                  </TableRow>
                ) : (
                  providers.map((item) => {
                    const mapCount = Object.keys(item.group_mapping || {}).length;
                    return (
                      <TableRow key={item.id} hover>
                        <TableCell>
                          <Stack direction="row" spacing={1} alignItems="center">
                            <LockClosedOutlined fontSize="small" color="action" />
                            <Box>
                              <Typography variant="subtitle2">{item.name}</Typography>
                              <Typography variant="caption" color="text.secondary" sx={{ fontFamily: "monospace" }}>
                                {item.slug}
                              </Typography>
                            </Box>
                          </Stack>
                        </TableCell>
                        <TableCell>
                          <Chip size="small" label={OIDC_PRESETS[item.provider_type]?.name || item.provider_type} />
                        </TableCell>
                        <TableCell>
                          <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                            {item.auto_register && (
                              <Chip size="small" variant="outlined" label={t("dashboard:oidc.autoRegisterShort")} />
                            )}
                            {item.allow_link_by_email && (
                              <Chip size="small" variant="outlined" label={t("dashboard:oidc.emailLinkShort")} />
                            )}
                            {item.default_group_id && (
                              <Chip size="small" variant="outlined" label={groupNameById(item.default_group_id)} />
                            )}
                          </Stack>
                        </TableCell>
                        <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          {mapCount}
                        </TableCell>
                        <TableCell>
                          <Switch
                            size="small"
                            checked={item.enabled}
                            onChange={(e) => handleToggleEnabled(item, e.target.checked)}
                          />
                        </TableCell>
                        <TableCell sx={{ fontVariantNumeric: "tabular-nums" }}>
                          <TimeBadge datetime={item.updated_at} />
                        </TableCell>
                        <TableCell align="right">
                          <Tooltip title={t("dashboard:oidc.editTooltip")}>
                            <IconButton size="small" onClick={() => openEdit(item)}>
                              <Edit fontSize="small" />
                            </IconButton>
                          </Tooltip>
                          <Tooltip title={t("dashboard:oidc.deleteTooltip")}>
                            <IconButton size="small" color="error" onClick={() => handleDelete(item)}>
                              <DeleteOutlined fontSize="small" />
                            </IconButton>
                          </Tooltip>
                        </TableCell>
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </TableContainer>
          )}
        </StyledTableContainerPaper>

        <DraggableDialog
          title={editing ? t("dashboard:oidc.editTitle") : t("dashboard:oidc.createTitle")}
          showActions
          showCancel
          loading={saving}
          okText={t("dashboard:oidc.saveButton")}
          onAccept={handleSave}
          dialogProps={{
            open: dialogOpen,
            onClose: () => setDialogOpen(false),
            maxWidth: "md",
            fullWidth: true,
          }}
        >
          <DialogContent dividers>
            <Stack spacing={2.5}>
              {formError && <Alert severity="error">{formError}</Alert>}

              {!editing && (
                <Box>
                  <Typography variant="caption" color="text.secondary" sx={{ mb: 1, display: "block" }}>
                    {t("dashboard:oidc.presetLabel")}
                  </Typography>
                  <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                    {PRESET_TYPES.map((ptype) => (
                      <Chip
                        key={ptype}
                        label={OIDC_PRESETS[ptype].name}
                        clickable
                        color={form.provider_type === ptype ? "primary" : "default"}
                        variant={form.provider_type === ptype ? "filled" : "outlined"}
                        onClick={() => handleApplyPreset(ptype)}
                      />
                    ))}
                  </Stack>
                </Box>
              )}

              <Grid container spacing={2}>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    label={t("dashboard:oidc.fieldName")}
                    value={form.name}
                    onChange={(e) => setForm({ ...form, name: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    label={t("dashboard:oidc.fieldSlug")}
                    helperText={t("dashboard:oidc.fieldSlugHelp")}
                    value={form.slug}
                    onChange={(e) => setForm({ ...form, slug: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={8}>
                  <DenseFilledTextField
                    fullWidth
                    label={t("dashboard:oidc.fieldIssuer")}
                    placeholder={OIDC_PRESETS[form.provider_type]?.issuer_placeholder}
                    value={form.issuer_url}
                    onChange={(e) => setForm({ ...form, issuer_url: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={4} sx={{ display: "flex", alignItems: "flex-start" }}>
                  <LoadingButton
                    fullWidth
                    variant="outlined"
                    startIcon={<Search />}
                    loading={discovering}
                    disabled={!OIDC_PRESETS[form.provider_type]?.supports_discovery}
                    onClick={handleDiscover}
                    sx={{ height: 40 }}
                  >
                    {t("dashboard:oidc.discoverButton")}
                  </LoadingButton>
                </Grid>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    label={t("dashboard:oidc.fieldClientId")}
                    value={form.client_id}
                    onChange={(e) => setForm({ ...form, client_id: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    type="password"
                    label={t("dashboard:oidc.fieldClientSecret")}
                    placeholder={
                      editing?.has_secret
                        ? t("dashboard:oidc.secretKeepPlaceholder", { preview: editing.secret_preview })
                        : ""
                    }
                    value={form.client_secret}
                    onChange={(e) => setForm({ ...form, client_secret: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    label={t("dashboard:oidc.fieldAuthUrl")}
                    value={form.auth_url}
                    onChange={(e) => setForm({ ...form, auth_url: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    label={t("dashboard:oidc.fieldTokenUrl")}
                    value={form.token_url}
                    onChange={(e) => setForm({ ...form, token_url: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    label={t("dashboard:oidc.fieldUserinfoUrl")}
                    value={form.userinfo_url}
                    onChange={(e) => setForm({ ...form, userinfo_url: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    label={t("dashboard:oidc.fieldJwksUrl")}
                    value={form.jwks_url}
                    onChange={(e) => setForm({ ...form, jwks_url: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    label={t("dashboard:oidc.fieldScopes")}
                    value={form.scopes}
                    onChange={(e) => setForm({ ...form, scopes: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    label={t("dashboard:oidc.fieldGroupClaim")}
                    value={form.group_claim}
                    onChange={(e) => setForm({ ...form, group_claim: e.target.value })}
                  />
                </Grid>
                <Grid item xs={12} sm={6}>
                  <FormControl fullWidth size="small">
                    <Typography variant="caption" color="text.secondary" sx={{ mb: 0.5 }}>
                      {t("dashboard:oidc.fieldDefaultGroup")}
                    </Typography>
                    <DenseSelect
                      value={form.default_group_id}
                      onChange={(e) =>
                        setForm({
                          ...form,
                          default_group_id: e.target.value === "" ? "" : Number(e.target.value),
                        })
                      }
                      displayEmpty
                    >
                      <MenuItem value="">
                        <em>{t("dashboard:oidc.systemDefaultGroup")}</em>
                      </MenuItem>
                      {groups.map((g) => (
                        <MenuItem key={g.id} value={g.id}>
                          {g.name}
                        </MenuItem>
                      ))}
                    </DenseSelect>
                  </FormControl>
                </Grid>
                <Grid item xs={12} sm={6}>
                  <DenseFilledTextField
                    fullWidth
                    type="number"
                    label={t("dashboard:oidc.fieldSortOrder")}
                    value={form.sort_order}
                    onChange={(e) => setForm({ ...form, sort_order: Number(e.target.value) || 0 })}
                  />
                </Grid>
              </Grid>

              <Stack direction="row" spacing={3} flexWrap="wrap" useFlexGap>
                <FormControlLabel
                  control={
                    <Switch
                      checked={form.enabled}
                      onChange={(e) => setForm({ ...form, enabled: e.target.checked })}
                    />
                  }
                  label={t("dashboard:oidc.toggleEnabled")}
                />
                <FormControlLabel
                  control={
                    <Switch
                      checked={form.auto_register}
                      onChange={(e) => setForm({ ...form, auto_register: e.target.checked })}
                    />
                  }
                  label={t("dashboard:oidc.toggleAutoRegister")}
                />
                <FormControlLabel
                  control={
                    <Switch
                      checked={form.allow_link_by_email}
                      onChange={(e) => setForm({ ...form, allow_link_by_email: e.target.checked })}
                    />
                  }
                  label={t("dashboard:oidc.toggleAllowEmailLink")}
                />
              </Stack>

              <Divider />

              <Box>
                <Stack direction="row" justifyContent="space-between" alignItems="center" sx={{ mb: 1 }}>
                  <Box>
                    <Typography variant="subtitle2">{t("dashboard:oidc.groupMappingTitle")}</Typography>
                    <Typography variant="caption" color="text.secondary">
                      {t("dashboard:oidc.groupMappingHelp")}
                    </Typography>
                  </Box>
                  <SecondaryButton size="small" startIcon={<Add />} onClick={addMappingRow}>
                    {t("dashboard:oidc.addMappingRow")}
                  </SecondaryButton>
                </Stack>

                <Stack spacing={1}>
                  {form.group_mapping_rows.length === 0 ? (
                    <Paper
                      variant="outlined"
                      sx={{ p: 1.5, textAlign: "center", color: "text.secondary", typography: "body2" }}
                    >
                      {t("dashboard:oidc.noGroupMappings")}
                    </Paper>
                  ) : (
                    form.group_mapping_rows.map((row, idx) => (
                      <Stack key={idx} direction="row" spacing={1} alignItems="center">
                        <DenseFilledTextField
                          size="small"
                          sx={{ flex: 1 }}
                          placeholder={t("dashboard:oidc.claimNamePlaceholder")}
                          value={row.claim}
                          onChange={(e) => updateMappingRow(idx, { claim: e.target.value })}
                        />
                        <DenseSelect
                          size="small"
                          sx={{ minWidth: 200 }}
                          value={row.groupId}
                          onChange={(e) =>
                            updateMappingRow(idx, {
                              groupId: e.target.value === "" ? "" : Number(e.target.value),
                            })
                          }
                        >
                          {groups.map((g) => (
                            <MenuItem key={g.id} value={g.id}>
                              {g.name}
                            </MenuItem>
                          ))}
                        </DenseSelect>
                        <IconButton size="small" color="error" onClick={() => removeMappingRow(idx)}>
                          <DeleteOutlined fontSize="small" />
                        </IconButton>
                      </Stack>
                    ))
                  )}
                </Stack>
              </Box>
            </Stack>
          </DialogContent>
        </DraggableDialog>
      </Container>
    </PageContainer>
  );
};

export default OIDCSetting;
