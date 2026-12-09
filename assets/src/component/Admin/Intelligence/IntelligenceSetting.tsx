import { LoadingButton } from "@mui/lab";
import {
  Alert,
  Box,
  Button,
  Chip,
  Container,
  Divider,
  FormControl,
  FormControlLabel,
  Grid,
  MenuItem,
  Paper,
  Skeleton,
  Stack,
  Switch,
  Typography,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  AdminIntelligenceConfigDTO,
  invalidateIntelligenceStatusCache,
  sendGetAdminIntelligenceConfig,
  sendTestAdminIntelligenceConfig,
  sendUpdateAdminIntelligenceConfig,
} from "../../../api/extIntelligence.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import { DenseFilledTextField, DenseSelect, SecondaryButton } from "../../Common/StyledComponents.tsx";
import Save from "../../Icons/Save.tsx";
import PageContainer from "../../Pages/PageContainer.tsx";
import PageHeader from "../../Pages/PageHeader.tsx";

interface IntelligenceFormState {
  ai_enabled: boolean;
  ai_base_url: string;
  ai_api_key: string;
  clear_ai_api_key: boolean;
  ai_model: string;
  ai_timeout_sec: number;
  ai_allow_private_network: boolean;

  ocr_enabled: boolean;
  ocr_mode: "http" | "command";
  ocr_endpoint: string;
  ocr_token: string;
  clear_ocr_token: boolean;
  ocr_command: string;
  ocr_timeout_sec: number;
  ocr_max_size_mb: number;
  ocr_allow_private_network: boolean;
}

const DEFAULT_FORM: IntelligenceFormState = {
  ai_enabled: false,
  ai_base_url: "",
  ai_api_key: "",
  clear_ai_api_key: false,
  ai_model: "",
  ai_timeout_sec: 30,
  ai_allow_private_network: false,

  ocr_enabled: false,
  ocr_mode: "http",
  ocr_endpoint: "",
  ocr_token: "",
  clear_ocr_token: false,
  ocr_command: "",
  ocr_timeout_sec: 45,
  ocr_max_size_mb: 20,
  ocr_allow_private_network: false,
};

function dtoToForm(dto: AdminIntelligenceConfigDTO): IntelligenceFormState {
  return {
    ai_enabled: dto.ai_enabled,
    ai_base_url: dto.ai_base_url || "",
    ai_api_key: "",
    clear_ai_api_key: false,
    ai_model: dto.ai_model || "",
    ai_timeout_sec: dto.ai_timeout_sec || 30,
    ai_allow_private_network: dto.ai_allow_private_network,

    ocr_enabled: dto.ocr_enabled,
    ocr_mode: dto.ocr_mode || "http",
    ocr_endpoint: dto.ocr_endpoint || "",
    ocr_token: "",
    clear_ocr_token: false,
    ocr_command: dto.ocr_command || "",
    ocr_timeout_sec: dto.ocr_timeout_sec || 45,
    ocr_max_size_mb: dto.ocr_max_size_mb || 20,
    ocr_allow_private_network: dto.ocr_allow_private_network,
  };
}

const IntelligenceSetting = () => {
  const { t } = useTranslation("dashboard");
  const dispatch = useAppDispatch();

  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [testingAI, setTestingAI] = useState(false);
  const [testingOCR, setTestingOCR] = useState(false);
  const [config, setConfig] = useState<AdminIntelligenceConfigDTO | null>(null);
  const [form, setForm] = useState<IntelligenceFormState>(DEFAULT_FORM);

  const loadConfig = useCallback(async () => {
    setLoading(true);
    try {
      const dto = await dispatch(sendGetAdminIntelligenceConfig());
      setConfig(dto);
      setForm(dtoToForm(dto));
    } catch {
      // handled by request interceptor
    } finally {
      setLoading(false);
    }
  }, [dispatch]);

  useEffect(() => {
    void loadConfig();
  }, [loadConfig]);

  const handleSave = async () => {
    setSaving(true);
    try {
      const updated = await dispatch(
        sendUpdateAdminIntelligenceConfig({
          ai_enabled: form.ai_enabled,
          ai_base_url: form.ai_base_url.trim(),
          ai_api_key: form.ai_api_key.trim() ? form.ai_api_key.trim() : undefined,
          clear_ai_api_key: form.clear_ai_api_key,
          ai_model: form.ai_model.trim(),
          ai_timeout_sec: Number(form.ai_timeout_sec) || 30,
          ai_allow_private_network: form.ai_allow_private_network,

          ocr_enabled: form.ocr_enabled,
          ocr_mode: form.ocr_mode,
          ocr_endpoint: form.ocr_endpoint.trim(),
          ocr_token: form.ocr_token.trim() ? form.ocr_token.trim() : undefined,
          clear_ocr_token: form.clear_ocr_token,
          ocr_command: form.ocr_command.trim(),
          ocr_timeout_sec: Number(form.ocr_timeout_sec) || 45,
          ocr_max_size_mb: Number(form.ocr_max_size_mb) || 20,
          ocr_allow_private_network: form.ocr_allow_private_network,
        }),
      );
      setConfig(updated);
      setForm(dtoToForm(updated));
      invalidateIntelligenceStatusCache();
      enqueueSnackbar(t("intelligence.saved"), { variant: "success", action: DefaultCloseAction });
    } catch {
      // handled by request interceptor
    } finally {
      setSaving(false);
    }
  };

  const handleTest = async (target: "ai" | "ocr") => {
    if (target === "ai") setTestingAI(true);
    else setTestingOCR(true);
    try {
      const res = await dispatch(sendTestAdminIntelligenceConfig(target));
      enqueueSnackbar(
        t("intelligence.testSuccess", {
          detail: res.detail,
          ms: res.elapsed_ms,
        }),
        { variant: "success", action: DefaultCloseAction },
      );
    } catch {
      // handled by request interceptor
    } finally {
      if (target === "ai") setTestingAI(false);
      else setTestingOCR(false);
    }
  };

  return (
    <PageContainer>
      <Container maxWidth="lg">
        <PageHeader
          title={t("intelligence.pageTitle")}
          loading={loading}
          onRefresh={() => void loadConfig()}
        />
        <Typography variant="body2" color="text.secondary" sx={{ mt: -2.5, mb: 2.5 }}>
          {t("intelligence.pageSubtitle")}
        </Typography>

        <Alert severity="info" variant="outlined" sx={{ mb: 3 }}>
          {t("intelligence.zeroNoiseNotice")}
        </Alert>

        {loading ? (
          <Stack spacing={2}>
            <Skeleton variant="rounded" height={240} />
            <Skeleton variant="rounded" height={240} />
          </Stack>
        ) : (
          <Stack spacing={3}>
            {/* Section 1: OpenAI-Compatible AI Assistant */}
            <Paper variant="outlined" sx={{ p: 3, borderRadius: 2 }}>
              <Stack
                direction={{ xs: "column", sm: "row" }}
                alignItems={{ xs: "flex-start", sm: "center" }}
                justifyContent="space-between"
                spacing={1}
                sx={{ mb: 2 }}
              >
                <Box>
                  <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                    <Typography variant="h6" fontWeight={600}>
                      {t("intelligence.aiSectionTitle")}
                    </Typography>
                    <Chip
                      size="small"
                      color={form.ai_enabled ? "success" : "default"}
                      variant="outlined"
                      label={form.ai_enabled ? t("intelligence.statusEnabled") : t("intelligence.statusDisabled")}
                    />
                  </Stack>
                  <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
                    {t("intelligence.aiSectionDesc")}
                  </Typography>
                </Box>
                <FormControlLabel
                  control={
                    <Switch
                      checked={form.ai_enabled}
                      onChange={(e) => setForm((prev) => ({ ...prev, ai_enabled: e.target.checked }))}
                    />
                  }
                  label={t("intelligence.aiEnableLabel")}
                />
              </Stack>

              <Divider sx={{ mb: 2.5 }} />

              <Grid container spacing={2}>
                <Grid item xs={12} md={7}>
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                    {t("intelligence.aiBaseUrl")}
                  </Typography>
                  <DenseFilledTextField
                    fullWidth
                    placeholder="https://api.openai.com/v1"
                    value={form.ai_base_url}
                    onChange={(e) => setForm((prev) => ({ ...prev, ai_base_url: e.target.value }))}
                  />
                </Grid>
                <Grid item xs={12} md={5}>
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                    {t("intelligence.aiModel")}
                  </Typography>
                  <DenseFilledTextField
                    fullWidth
                    placeholder="gpt-4o-mini"
                    value={form.ai_model}
                    onChange={(e) => setForm((prev) => ({ ...prev, ai_model: e.target.value }))}
                  />
                </Grid>
                <Grid item xs={12} md={7}>
                  <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 0.5 }}>
                    <Typography variant="caption" color="text.secondary">
                      {t("intelligence.aiApiKey")}
                    </Typography>
                    {config?.has_ai_api_key && !form.clear_ai_api_key && (
                      <Stack direction="row" spacing={1} alignItems="center">
                        <Chip
                          size="small"
                          variant="outlined"
                          label={t("intelligence.keyConfigured", { preview: config.ai_api_key_preview || "••••" })}
                          sx={{ height: 20, fontSize: "0.7rem" }}
                        />
                        <Button
                          size="small"
                          color="warning"
                          onClick={() => setForm((prev) => ({ ...prev, clear_ai_api_key: true, ai_api_key: "" }))}
                          sx={{ minWidth: 0, py: 0, px: 0.5, fontSize: "0.7rem", textTransform: "none" }}
                        >
                          {t("intelligence.clearSecret")}
                        </Button>
                      </Stack>
                    )}
                    {form.clear_ai_api_key && (
                      <Chip
                        size="small"
                        color="warning"
                        label={t("intelligence.willClearOnSave")}
                        onDelete={() => setForm((prev) => ({ ...prev, clear_ai_api_key: false }))}
                        sx={{ height: 20, fontSize: "0.7rem" }}
                      />
                    )}
                  </Stack>
                  <DenseFilledTextField
                    fullWidth
                    type="password"
                    autoComplete="new-password"
                    placeholder={config?.has_ai_api_key ? t("intelligence.keepExistingSecret") : "sk-..."}
                    value={form.ai_api_key}
                    onChange={(e) =>
                      setForm((prev) => ({ ...prev, ai_api_key: e.target.value, clear_ai_api_key: false }))
                    }
                  />
                </Grid>
                <Grid item xs={12} md={5}>
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                    {t("intelligence.timeoutSec")}
                  </Typography>
                  <DenseFilledTextField
                    fullWidth
                    type="number"
                    inputProps={{ min: 5, max: 120 }}
                    value={form.ai_timeout_sec}
                    onChange={(e) =>
                      setForm((prev) => ({ ...prev, ai_timeout_sec: Number(e.target.value) || 30 }))
                    }
                  />
                </Grid>
                <Grid item xs={12}>
                  <Stack
                    direction={{ xs: "column", sm: "row" }}
                    alignItems={{ xs: "flex-start", sm: "center" }}
                    justifyContent="space-between"
                    spacing={1}
                  >
                    <FormControlLabel
                      control={
                        <Switch
                          size="small"
                          checked={form.ai_allow_private_network}
                          onChange={(e) =>
                            setForm((prev) => ({ ...prev, ai_allow_private_network: e.target.checked }))
                          }
                        />
                      }
                      label={
                        <Box>
                          <Typography variant="body2">{t("intelligence.allowPrivateNetwork")}</Typography>
                          <Typography variant="caption" color="text.secondary">
                            {t("intelligence.allowPrivateNetworkDesc")}
                          </Typography>
                        </Box>
                      }
                    />
                    <LoadingButton
                      size="small"
                      variant="outlined"
                      loading={testingAI}
                      onClick={() => void handleTest("ai")}
                      sx={{ textTransform: "none", flexShrink: 0 }}
                    >
                      <span>{t("intelligence.testAI")}</span>
                    </LoadingButton>
                  </Stack>
                </Grid>
              </Grid>
            </Paper>

            {/* Section 2: Scanned PDF OCR Hook */}
            <Paper variant="outlined" sx={{ p: 3, borderRadius: 2 }}>
              <Stack
                direction={{ xs: "column", sm: "row" }}
                alignItems={{ xs: "flex-start", sm: "center" }}
                justifyContent="space-between"
                spacing={1}
                sx={{ mb: 2 }}
              >
                <Box>
                  <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                    <Typography variant="h6" fontWeight={600}>
                      {t("intelligence.ocrSectionTitle")}
                    </Typography>
                    <Chip
                      size="small"
                      color={form.ocr_enabled ? "success" : "default"}
                      variant="outlined"
                      label={form.ocr_enabled ? t("intelligence.statusEnabled") : t("intelligence.statusDisabled")}
                    />
                  </Stack>
                  <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
                    {t("intelligence.ocrSectionDesc")}
                  </Typography>
                </Box>
                <FormControlLabel
                  control={
                    <Switch
                      checked={form.ocr_enabled}
                      onChange={(e) => setForm((prev) => ({ ...prev, ocr_enabled: e.target.checked }))}
                    />
                  }
                  label={t("intelligence.ocrEnableLabel")}
                />
              </Stack>

              <Divider sx={{ mb: 2.5 }} />

              <Grid container spacing={2}>
                <Grid item xs={12} md={4}>
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                    {t("intelligence.ocrMode")}
                  </Typography>
                  <FormControl fullWidth size="small">
                    <DenseSelect
                      value={form.ocr_mode}
                      onChange={(e) =>
                        setForm((prev) => ({ ...prev, ocr_mode: e.target.value as "http" | "command" }))
                      }
                    >
                      <MenuItem value="http">{t("intelligence.ocrModeHttp")}</MenuItem>
                      <MenuItem value="command">{t("intelligence.ocrModeCommand")}</MenuItem>
                    </DenseSelect>
                  </FormControl>
                </Grid>
                <Grid item xs={6} md={4}>
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                    {t("intelligence.ocrTimeoutSec")}
                  </Typography>
                  <DenseFilledTextField
                    fullWidth
                    type="number"
                    inputProps={{ min: 5, max: 180 }}
                    value={form.ocr_timeout_sec}
                    onChange={(e) =>
                      setForm((prev) => ({ ...prev, ocr_timeout_sec: Number(e.target.value) || 45 }))
                    }
                  />
                </Grid>
                <Grid item xs={6} md={4}>
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                    {t("intelligence.ocrMaxSizeMB")}
                  </Typography>
                  <DenseFilledTextField
                    fullWidth
                    type="number"
                    inputProps={{ min: 1, max: 100 }}
                    value={form.ocr_max_size_mb}
                    onChange={(e) =>
                      setForm((prev) => ({ ...prev, ocr_max_size_mb: Number(e.target.value) || 20 }))
                    }
                  />
                </Grid>

                {form.ocr_mode === "http" ? (
                  <>
                    <Grid item xs={12} md={7}>
                      <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                        {t("intelligence.ocrEndpoint")}
                      </Typography>
                      <DenseFilledTextField
                        fullWidth
                        placeholder="https://ocr.example.com/v1/pdf"
                        value={form.ocr_endpoint}
                        onChange={(e) => setForm((prev) => ({ ...prev, ocr_endpoint: e.target.value }))}
                      />
                    </Grid>
                    <Grid item xs={12} md={5}>
                      <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 0.5 }}>
                        <Typography variant="caption" color="text.secondary">
                          {t("intelligence.ocrToken")}
                        </Typography>
                        {config?.has_ocr_token && !form.clear_ocr_token && (
                          <Stack direction="row" spacing={1} alignItems="center">
                            <Chip
                              size="small"
                              variant="outlined"
                              label={t("intelligence.keyConfigured", { preview: config.ocr_token_preview || "••••" })}
                              sx={{ height: 20, fontSize: "0.7rem" }}
                            />
                            <Button
                              size="small"
                              color="warning"
                              onClick={() =>
                                setForm((prev) => ({ ...prev, clear_ocr_token: true, ocr_token: "" }))
                              }
                              sx={{ minWidth: 0, py: 0, px: 0.5, fontSize: "0.7rem", textTransform: "none" }}
                            >
                              {t("intelligence.clearSecret")}
                            </Button>
                          </Stack>
                        )}
                      </Stack>
                      <DenseFilledTextField
                        fullWidth
                        type="password"
                        autoComplete="new-password"
                        placeholder={
                          config?.has_ocr_token ? t("intelligence.keepExistingSecret") : "Bearer token (optional)"
                        }
                        value={form.ocr_token}
                        onChange={(e) =>
                          setForm((prev) => ({ ...prev, ocr_token: e.target.value, clear_ocr_token: false }))
                        }
                      />
                    </Grid>
                    <Grid item xs={12}>
                      <FormControlLabel
                        control={
                          <Switch
                            size="small"
                            checked={form.ocr_allow_private_network}
                            onChange={(e) =>
                              setForm((prev) => ({ ...prev, ocr_allow_private_network: e.target.checked }))
                            }
                          />
                        }
                        label={
                          <Box>
                            <Typography variant="body2">{t("intelligence.allowPrivateNetwork")}</Typography>
                            <Typography variant="caption" color="text.secondary">
                              {t("intelligence.allowPrivateNetworkDesc")}
                            </Typography>
                          </Box>
                        }
                      />
                    </Grid>
                  </>
                ) : (
                  <Grid item xs={12}>
                    <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                      {t("intelligence.ocrCommand")}
                    </Typography>
                    <DenseFilledTextField
                      fullWidth
                      placeholder="/usr/local/bin/pagenest-pdf-ocr {file}"
                      value={form.ocr_command}
                      onChange={(e) => setForm((prev) => ({ ...prev, ocr_command: e.target.value }))}
                      helperText={t("intelligence.ocrCommandHint")}
                    />
                  </Grid>
                )}

                <Grid item xs={12} sx={{ display: "flex", justifyContent: "flex-end" }}>
                  <LoadingButton
                    size="small"
                    variant="outlined"
                    loading={testingOCR}
                    onClick={() => void handleTest("ocr")}
                    sx={{ textTransform: "none" }}
                  >
                    <span>{t("intelligence.testOCR")}</span>
                  </LoadingButton>
                </Grid>
              </Grid>
            </Paper>

            <Stack direction="row" spacing={1.5}>
              <LoadingButton
                variant="contained"
                loading={saving}
                startIcon={<Save />}
                onClick={() => void handleSave()}
              >
                <span>{t("settings.save")}</span>
              </LoadingButton>
              <SecondaryButton
                variant="contained"
                disabled={saving}
                onClick={() => config && setForm(dtoToForm(config))}
              >
                {t("settings.revert")}
              </SecondaryButton>
            </Stack>
          </Stack>
        )}
      </Container>
    </PageContainer>
  );
};

export default IntelligenceSetting;
