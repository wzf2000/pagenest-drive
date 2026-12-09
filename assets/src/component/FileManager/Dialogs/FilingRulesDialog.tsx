import {
  Alert,
  Box,
  Button,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  FormControlLabel,
  Grid,
  IconButton,
  List,
  ListItem,
  ListItemText,
  Stack,
  Switch,
  TextField,
  Typography,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  FilingRuleDTO,
  PreviewFilingRuleItem,
  sendCreateFilingRule,
  sendDeleteFilingRule,
  sendListFilingRules,
  sendPreviewFilingRule,
  sendUpdateFilingRule,
} from "../../../api/extDocs.ts";
import { closeFilingRulesDialog } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Edit from "../../Icons/Edit.tsx";
import SettingsOutlined from "../../Icons/SettingsOutlined.tsx";

const TEMPLATE_PRESETS = ["{ext}", "{YYYY}/{MM}", "Images/{YYYY}/{MM}", "Docs/{YYYY}"];

function parseExtensionsCsv(raw: string): string[] {
  return raw
    .split(/[\s,;]+/)
    .map((s) => s.trim().replace(/^\.+/, "").toLowerCase())
    .filter(Boolean);
}

const FilingRulesDialog = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();

  const open = Boolean(useAppSelector((state) => state.globalState.filingRulesDialogOpen));
  const folderUri = useAppSelector((state) => state.globalState.filingRulesDialogUri) || "cloudreve://my";

  const [rules, setRules] = useState<FilingRuleDTO[]>([]);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [previewLoading, setPreviewLoading] = useState(false);

  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [extensionsText, setExtensionsText] = useState("");
  const [namePattern, setNamePattern] = useState("");
  const [targetTemplate, setTargetTemplate] = useState("{ext}");
  const [priority, setPriority] = useState(100);
  const [enabled, setEnabled] = useState(true);
  const [sampleNamesText, setSampleNamesText] = useState("screenshot.png, report.pdf");
  const [previewItems, setPreviewItems] = useState<PreviewFilingRuleItem[] | null>(null);

  const resetForm = useCallback(() => {
    setEditingRuleId(null);
    setName("");
    setExtensionsText("");
    setNamePattern("");
    setTargetTemplate("{ext}");
    setPriority(100);
    setEnabled(true);
    setPreviewItems(null);
  }, []);

  const loadRules = useCallback(async () => {
    setLoading(true);
    try {
      const res = await dispatch(sendListFilingRules(folderUri));
      setRules(res?.items ?? []);
    } catch {
      setRules([]);
    } finally {
      setLoading(false);
    }
  }, [dispatch, folderUri]);

  useEffect(() => {
    if (open) {
      resetForm();
      void loadRules();
    }
  }, [open, folderUri, resetForm, loadRules]);

  const handleClose = () => {
    if (!saving) {
      dispatch(closeFilingRulesDialog());
    }
  };

  const startEdit = (rule: FilingRuleDTO) => {
    setEditingRuleId(rule.id);
    setName(rule.name);
    setExtensionsText(rule.extensions.join(", "));
    setNamePattern(rule.name_pattern || "");
    setTargetTemplate(rule.target_template);
    setPriority(rule.priority);
    setEnabled(rule.enabled);
    setPreviewItems(null);
  };

  const handleToggleRule = async (rule: FilingRuleDTO) => {
    try {
      const updated = await dispatch(sendUpdateFilingRule(rule.id, { enabled: !rule.enabled }));
      setRules((prev) => prev.map((r) => (r.id === rule.id ? updated : r)));
    } catch {
      // Request layer handles error notification.
    }
  };

  const handleDeleteRule = async (ruleId: string) => {
    try {
      await dispatch(sendDeleteFilingRule(ruleId));
      setRules((prev) => prev.filter((r) => r.id !== ruleId));
      if (editingRuleId === ruleId) {
        resetForm();
      }
      enqueueSnackbar({
        message: t("application:modals.filingRuleDeleted", { defaultValue: "Auto-filing rule deleted" }),
        variant: "success",
      });
    } catch {
      // Request layer handles error notification.
    }
  };

  const handlePreview = async () => {
    const exts = parseExtensionsCsv(extensionsText);
    const pat = namePattern.trim();
    const tpl = targetTemplate.trim();
    if ((!exts.length && !pat) || !tpl) {
      enqueueSnackbar({
        message: t("application:modals.filingRuleValidationHint", {
          defaultValue: "Specify a target template and at least one extension or filename pattern.",
        }),
        variant: "warning",
      });
      return;
    }
    const samples = sampleNamesText
      .split(/[\n,;]+/)
      .map((s) => s.trim())
      .filter(Boolean);

    setPreviewLoading(true);
    try {
      const res = await dispatch(
        sendPreviewFilingRule({
          folder_uri: folderUri,
          extensions: exts,
          name_pattern: pat,
          target_template: tpl,
          sample_filenames: samples.length > 0 ? samples : undefined,
        }),
      );
      setPreviewItems(res?.items ?? []);
    } catch {
      setPreviewItems(null);
    } finally {
      setPreviewLoading(false);
    }
  };

  const handleSave = async () => {
    const trimmedName = name.trim();
    const exts = parseExtensionsCsv(extensionsText);
    const pat = namePattern.trim();
    const tpl = targetTemplate.trim();
    if (!trimmedName || (!exts.length && !pat) || !tpl) {
      enqueueSnackbar({
        message: t("application:modals.filingRuleValidationHint", {
          defaultValue: "Specify rule name, target template, and at least one extension or filename pattern.",
        }),
        variant: "warning",
      });
      return;
    }

    setSaving(true);
    try {
      if (editingRuleId) {
        const updated = await dispatch(
          sendUpdateFilingRule(editingRuleId, {
            name: trimmedName,
            enabled,
            priority: Number(priority) || 100,
            extensions: exts,
            name_pattern: pat,
            target_template: tpl,
          }),
        );
        setRules((prev) => prev.map((r) => (r.id === editingRuleId ? updated : r)));
        enqueueSnackbar({
          message: t("application:modals.filingRuleSaved", { defaultValue: "Auto-filing rule saved" }),
          variant: "success",
        });
        resetForm();
      } else {
        const created = await dispatch(
          sendCreateFilingRule({
            folder_uri: folderUri,
            name: trimmedName,
            enabled,
            priority: Number(priority) || 100,
            extensions: exts,
            name_pattern: pat,
            target_template: tpl,
          }),
        );
        setRules((prev) => [...prev, created]);
        enqueueSnackbar({
          message: t("application:modals.filingRuleSaved", { defaultValue: "Auto-filing rule saved" }),
          variant: "success",
        });
        resetForm();
      }
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onClose={handleClose} fullWidth maxWidth="md">
      <DialogTitle>
        <Stack direction="row" alignItems="center" spacing={1}>
          <SettingsOutlined fontSize="small" color="primary" />
          <Typography variant="h6" component="span" sx={{ fontSize: "1rem", fontWeight: 600 }}>
            {t("application:modals.filingRulesTitle", {
              defaultValue: "Folder Auto-Filing Rules",
            })}
          </Typography>
        </Stack>
      </DialogTitle>
      <DialogContent dividers sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        <Alert severity="info">
          {t("application:modals.filingRulesScopeHint", {
            folder: folderUri,
            defaultValue:
              "Opt-in rules only run when brand-new files finish uploading directly into {{folder}}. Existing files remain untouched.",
          })}
        </Alert>

        <Box>
          <Typography variant="subtitle2" sx={{ mb: 1 }}>
            {t("application:modals.filingRulesActiveList", { defaultValue: "Configured Rules" })}
          </Typography>
          <Box sx={{ border: "1px solid", borderColor: "divider", borderRadius: 1 }}>
            {loading ? (
              <Stack direction="row" justifyContent="center" sx={{ py: 3 }}>
                <CircularProgress size={20} />
              </Stack>
            ) : rules.length === 0 ? (
              <Typography variant="body2" color="text.secondary" sx={{ p: 2 }}>
                {t("application:modals.filingRulesEmpty", {
                  defaultValue: "No auto-filing rules configured for this directory.",
                })}
              </Typography>
            ) : (
              <List dense disablePadding>
                {rules.map((rule, idx) => (
                  <React.Fragment key={rule.id}>
                    {idx > 0 && <Divider />}
                    <ListItem
                      secondaryAction={
                        <Stack direction="row" alignItems="center" spacing={0.5}>
                          <Switch size="small" checked={rule.enabled} onChange={() => void handleToggleRule(rule)} />
                          <IconButton size="small" onClick={() => startEdit(rule)}>
                            <Edit fontSize="small" />
                          </IconButton>
                          <IconButton size="small" color="error" onClick={() => void handleDeleteRule(rule.id)}>
                            <DeleteOutlined fontSize="small" />
                          </IconButton>
                        </Stack>
                      }
                    >
                      <ListItemText
                        primary={
                          <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap">
                            <Typography variant="body2" fontWeight={600}>
                              {rule.name}
                            </Typography>
                            <Chip
                              size="small"
                              variant="outlined"
                              label={`→ ${rule.target_template}`}
                              sx={{ height: 20, fontFamily: "monospace", fontSize: "0.72rem" }}
                            />
                            <Chip size="small" label={`P${rule.priority}`} sx={{ height: 18, fontSize: "0.68rem" }} />
                          </Stack>
                        }
                        secondary={
                          <Typography variant="caption" color="text.secondary">
                            {rule.extensions.length > 0 ? `.${rule.extensions.join(", .")}` : ""}
                            {rule.extensions.length > 0 && rule.name_pattern ? " · " : ""}
                            {rule.name_pattern ? `pattern: ${rule.name_pattern}` : ""}
                          </Typography>
                        }
                      />
                    </ListItem>
                  </React.Fragment>
                ))}
              </List>
            )}
          </Box>
        </Box>

        <Divider />

        <Box sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
          <Typography variant="subtitle2">
            {editingRuleId
              ? t("application:modals.filingRuleEditHeading", { defaultValue: "Edit Rule" })
              : t("application:modals.filingRuleCreateHeading", { defaultValue: "Add Auto-Filing Rule" })}
          </Typography>
          <Grid container spacing={1.5}>
            <Grid item xs={12} sm={6}>
              <TextField
                fullWidth
                size="small"
                label={t("application:modals.filingRuleName", { defaultValue: "Rule Name" })}
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. Archive Screenshots"
              />
            </Grid>
            <Grid item xs={12} sm={4}>
              <TextField
                fullWidth
                size="small"
                label={t("application:modals.filingRuleExtensions", { defaultValue: "Extensions (comma separated)" })}
                value={extensionsText}
                onChange={(e) => setExtensionsText(e.target.value)}
                placeholder="png, jpg, webp"
              />
            </Grid>
            <Grid item xs={12} sm={2}>
              <TextField
                fullWidth
                size="small"
                type="number"
                label={t("application:modals.filingRulePriority", { defaultValue: "Priority" })}
                value={priority}
                onChange={(e) => setPriority(Number(e.target.value) || 100)}
              />
            </Grid>
            <Grid item xs={12} sm={6}>
              <TextField
                fullWidth
                size="small"
                label={t("application:modals.filingRuleNamePattern", {
                  defaultValue: "Filename Pattern (glob or /regex/)",
                })}
                value={namePattern}
                onChange={(e) => setNamePattern(e.target.value)}
                placeholder="*invoice* or /^Screenshot/"
              />
            </Grid>
            <Grid item xs={12} sm={6}>
              <TextField
                fullWidth
                size="small"
                label={t("application:modals.filingRuleTargetTemplate", {
                  defaultValue: "Target Subfolder Template",
                })}
                value={targetTemplate}
                onChange={(e) => setTargetTemplate(e.target.value)}
                placeholder="Images/{YYYY}/{MM}"
              />
            </Grid>
          </Grid>

          <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap">
            <Typography variant="caption" color="text.secondary">
              {t("application:modals.filingRulePresets", { defaultValue: "Templates:" })}
            </Typography>
            {TEMPLATE_PRESETS.map((preset) => (
              <Chip
                key={preset}
                size="small"
                clickable
                variant="outlined"
                label={preset}
                onClick={() => setTargetTemplate(preset)}
                sx={{ height: 22, fontFamily: "monospace" }}
              />
            ))}
            <FormControlLabel
              sx={{ ml: 1 }}
              control={<Switch size="small" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />}
              label={
                <Typography variant="body2">
                  {t("application:modals.filingRuleEnabled", { defaultValue: "Enabled" })}
                </Typography>
              }
            />
          </Stack>

          <Stack direction={{ xs: "column", sm: "row" }} spacing={1} alignItems={{ sm: "center" }}>
            <TextField
              fullWidth
              size="small"
              label={t("application:modals.filingRuleSamples", {
                defaultValue: "Test filenames for preview",
              })}
              value={sampleNamesText}
              onChange={(e) => setSampleNamesText(e.target.value)}
            />
            <Button
              variant="outlined"
              onClick={() => void handlePreview()}
              disabled={previewLoading}
              sx={{ flexShrink: 0 }}
            >
              {t("application:modals.filingRulePreviewBtn", { defaultValue: "Preview Match" })}
            </Button>
          </Stack>

          {previewItems && (
            <Box
              sx={{
                p: 1.25,
                borderRadius: 1,
                border: "1px solid",
                borderColor: "divider",
                bgcolor: "background.default",
              }}
            >
              {previewItems.length === 0 ? (
                <Typography variant="caption" color="text.secondary">
                  {t("application:setting.listEmpty")}
                </Typography>
              ) : (
                <Stack spacing={0.5}>
                  {previewItems.map((it) => (
                    <Stack key={it.file_name} direction="row" spacing={1} alignItems="center">
                      <Typography variant="caption" sx={{ fontWeight: 500 }}>
                        {it.file_name}
                      </Typography>
                      <Typography variant="caption" color="text.secondary">
                        →
                      </Typography>
                      {it.matched ? (
                        <Chip
                          size="small"
                          color="success"
                          variant="outlined"
                          label={`${it.target_subpath}/${it.file_name}`}
                          sx={{ height: 20, fontFamily: "monospace", fontSize: "0.7rem" }}
                        />
                      ) : (
                        <Typography variant="caption" color="text.secondary">
                          {t("application:modals.filingRuleNoMatch", { defaultValue: "Not matched" })}
                        </Typography>
                      )}
                    </Stack>
                  ))}
                </Stack>
              )}
            </Box>
          )}
        </Box>
      </DialogContent>
      <DialogActions>
        {editingRuleId && (
          <Button onClick={resetForm} disabled={saving}>
            {t("application:modals.filingRuleCancelEdit", { defaultValue: "Cancel Edit" })}
          </Button>
        )}
        <Button onClick={handleClose} disabled={saving}>
          {t("application:modals.close", { defaultValue: "Close" })}
        </Button>
        <Button variant="contained" onClick={() => void handleSave()} disabled={saving}>
          {editingRuleId
            ? t("application:modals.filingRuleUpdateBtn", { defaultValue: "Update Rule" })
            : t("application:modals.filingRuleCreateBtn", { defaultValue: "Add Rule" })}
        </Button>
      </DialogActions>
    </Dialog>
  );
};

export default FilingRulesDialog;
