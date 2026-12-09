import {
  Box,
  Checkbox,
  DialogContent,
  FormControl,
  InputLabel,
  MenuItem,
  Stack,
  Typography,
} from "@mui/material";
import { useSnackbar } from "notistack";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { CreatePATResponse, PATScopeInfo, sendCreatePAT } from "../../../api/extTokens.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { PAGENEST_MONO_FONT_FAMILY } from "../../../theme/pagenestTheme.ts";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import { DenseFilledTextField, DenseSelect, SecondaryButton } from "../../Common/StyledComponents.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import {
  DEFAULT_PAT_SCOPES,
  groupPatScopes,
  normalizePatPathPrefix,
  PAT_EXPIRY_PRESETS,
  validateCreatePatForm,
} from "./tokensLogic.ts";

export interface CreateTokenDialogProps {
  open: boolean;
  scopes: PATScopeInfo[];
  onClose: () => void;
  onCreated: (res: CreatePATResponse) => void;
}

const CreateTokenDialog = ({ open, scopes, onClose, onCreated }: CreateTokenDialogProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const { enqueueSnackbar } = useSnackbar();

  const [name, setName] = useState("");
  const [pathPrefix, setPathPrefix] = useState("/");
  const [expiresInDays, setExpiresInDays] = useState<number>(30);
  const [selectedScopes, setSelectedScopes] = useState<string[]>(["files:read", "search:read"]);
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (open) {
      setName("");
      setPathPrefix("/");
      setExpiresInDays(30);
      setSelectedScopes(["files:read", "search:read"]);
    }
  }, [open]);

  const groupedScopes = useMemo(
    () => groupPatScopes(scopes.length > 0 ? scopes : DEFAULT_PAT_SCOPES),
    [scopes],
  );

  const normalizedPreview = useMemo(() => normalizePatPathPrefix(pathPrefix), [pathPrefix]);

  const toggleScope = (key: string) => {
    setSelectedScopes((prev) =>
      prev.includes(key) ? prev.filter((item) => item !== key) : [...prev, key],
    );
  };

  const applyReadOnlyPreset = () => {
    setSelectedScopes(["files:read", "search:read"]);
  };

  const handleAccept = () => {
    const validationKey = validateCreatePatForm({
      name,
      scopes: selectedScopes,
      pathPrefix,
    });
    if (validationKey) {
      enqueueSnackbar({
        variant: "warning",
        message: t(validationKey),
        action: DefaultCloseAction,
      });
      return;
    }

    setSubmitting(true);
    dispatch(
      sendCreatePAT({
        name: name.trim(),
        scopes: selectedScopes,
        path_prefix: normalizedPreview,
        expires_in_days: expiresInDays,
      }),
    )
      .then((res) => {
        onCreated(res);
        onClose();
      })
      .finally(() => {
        setSubmitting(false);
      });
  };

  return (
    <DraggableDialog
      title={t("setting.createAccessToken")}
      showActions
      showCancel
      okText={t("setting.createTokenButton")}
      onAccept={handleAccept}
      loading={submitting}
      dialogProps={{
        open,
        onClose,
        fullWidth: true,
        maxWidth: "sm",
      }}
    >
      <DialogContent>
        <Stack spacing={2.25} sx={{ mt: 0.5 }}>
          <DenseFilledTextField
            required
            autoFocus
            fullWidth
            label={t("setting.patNameLabel")}
            placeholder={t("setting.patNamePlaceholder")}
            value={name}
            onChange={(e) => setName(e.target.value)}
            inputProps={{ maxLength: 128 }}
          />

          <Box>
            <DenseFilledTextField
              fullWidth
              label={t("setting.patPathPrefixLabel")}
              placeholder="/"
              value={pathPrefix}
              onChange={(e) => setPathPrefix(e.target.value)}
              inputProps={{
                maxLength: 512,
                style: { fontFamily: PAGENEST_MONO_FONT_FAMILY },
              }}
              helperText={
                normalizedPreview !== pathPrefix.trim()
                  ? `${t("setting.patPathNormalizedPreview")}: ${normalizedPreview}`
                  : t("setting.patPathPrefixHelper")
              }
            />
          </Box>

          <FormControl fullWidth size="small">
            <InputLabel id="pat-expiry-select-label">{t("setting.patExpiryLabel")}</InputLabel>
            <DenseSelect
              labelId="pat-expiry-select-label"
              label={t("setting.patExpiryLabel")}
              value={expiresInDays}
              onChange={(e) => setExpiresInDays(Number(e.target.value))}
            >
              {PAT_EXPIRY_PRESETS.map((preset) => (
                <MenuItem key={preset.days} value={preset.days}>
                  {t(preset.labelKey)}
                </MenuItem>
              ))}
            </DenseSelect>
          </FormControl>

          <Box>
            <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 1 }}>
              <Typography variant="subtitle2" fontWeight={600}>
                {t("setting.patScopesLabel")}
              </Typography>
              <Stack direction="row" spacing={1}>
                <SecondaryButton size="small" onClick={applyReadOnlyPreset}>
                  {t("setting.patPresetReadOnly")}
                </SecondaryButton>
                <SecondaryButton size="small" onClick={() => setSelectedScopes([])}>
                  {t("setting.patClearScopes")}
                </SecondaryButton>
              </Stack>
            </Stack>

            <Stack spacing={1.25}>
              {groupedScopes.map((grp) => (
                <Box
                  key={grp.group}
                  sx={{
                    border: (theme) => `1px solid ${theme.palette.divider}`,
                    borderRadius: 1,
                    p: 1.25,
                    backgroundColor: (theme) => theme.palette.background.default,
                  }}
                >
                  <Typography
                    variant="caption"
                    fontWeight={600}
                    color="text.secondary"
                    sx={{ textTransform: "uppercase", letterSpacing: "0.06em", display: "block", mb: 0.75 }}
                  >
                    {t(`setting.patScopeGroup.${grp.group}`, { defaultValue: grp.group })}
                  </Typography>
                  <Stack spacing={0.5}>
                    {grp.items.map((scope) => {
                      const checked = selectedScopes.includes(scope.key);
                      return (
                        <Box
                          key={scope.key}
                          onClick={() => toggleScope(scope.key)}
                          sx={{
                            display: "flex",
                            alignItems: "flex-start",
                            gap: 1,
                            p: 0.75,
                            borderRadius: 1,
                            cursor: "pointer",
                            "&:hover": {
                              backgroundColor: (theme) => theme.palette.action.hover,
                            },
                          }}
                        >
                          <Checkbox
                            size="small"
                            checked={checked}
                            onChange={() => {}}
                            sx={{ p: 0.25, mt: 0.1 }}
                          />
                          <Box sx={{ minWidth: 0 }}>
                            <Typography
                              variant="body2"
                              fontWeight={600}
                              sx={{ fontFamily: PAGENEST_MONO_FONT_FAMILY, fontSize: "0.8rem" }}
                            >
                              {scope.key}
                            </Typography>
                            <Typography variant="caption" color="text.secondary" display="block">
                              {t(`setting.patScopeDesc.${scope.key}`, { defaultValue: scope.description })}
                            </Typography>
                          </Box>
                        </Box>
                      );
                    })}
                  </Stack>
                </Box>
              ))}
            </Stack>
          </Box>
        </Stack>
      </DialogContent>
    </DraggableDialog>
  );
};

export default CreateTokenDialog;
