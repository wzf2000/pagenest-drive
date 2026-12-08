import {
  Alert, AlertTitle, Box, Checkbox, DialogContent, FormControl, FormControlLabel,
  FormLabel, Radio, RadioGroup, Stack, Typography,
} from "@mui/material";
import { useSnackbar } from "notistack";
import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getStoragePolicyList, sendImport } from "../../../api/api";
import type { StoragePolicy } from "../../../api/dashboard";
import { useAppDispatch } from "../../../redux/hooks";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar";
import { DenseFilledTextField, DenseSelect, SmallFormControlLabel } from "../../Common/StyledComponents";
import DraggableDialog from "../../Dialogs/DraggableDialog";
import { SquareMenuItem } from "../../FileManager/ContextMenu/ContextMenu";
import SettingForm from "../../Pages/Setting/SettingForm";
import { NoMarginHelperText } from "../Settings/Settings";
import UserSearchInput from "./UserSearchInput";
import {
  confirmOriginalImport, initialImportDraft, originalImportConfirmed, prepareImport, selectImportMode, visibleImportPolicies,
} from "./importSourceMode";
import type { ImportConfirmation, ImportDraft, ImportProblem, ImportSourceMode } from "./importSourceMode";

export interface ImportFileDialogProps {
  open: boolean;
  onClose: () => void;
}

const modeText = {
  title: ["Source mode", "来源模式", "來源模式"],
  safe: ["Protected import (recommended)", "保护源文件导入（推荐）", "保護來源檔案匯入（建議）"],
  original: ["Original import behavior (administrator)", "原版兼容导入（管理员）", "原版相容匯入（管理員）"],
  safeHint: [
    "Choose a local policy. Enter a folder relative to its storage root (. for the root), or paste an absolute folder for the server to verify. Original files are not moved or deleted.",
    "仅支持本地存储策略。可输入相对策略根目录的路径（用 . 表示根目录），也可粘贴绝对路径由服务端校验。原文件不会被移动或删除。",
    "僅支援本機儲存策略。可輸入相對於策略根目錄的路徑（用 . 表示根目錄），也可貼上絕對路徑，由伺服器驗證。原始檔案不會被移動或刪除。",
  ],
  unavailable: [
    "The server did not verify source protection. Protected import cannot be submitted.",
    "服务端未确认源文件保护能力，无法提交保护模式导入。",
    "伺服器尚未確認來源檔案保護功能，無法提交保護模式匯入。",
  ],
  originalWarning: [
    "Original import does not protect the source. The drive takes over the physical files or objects; storage migration may move them, and deleting an imported file can lead to deletion of its source. Check the selected source, destination and backup before continuing.",
    "原版模式不保护源文件。导入后网盘会接管实体文件或对象；后续迁移存储可能移动源文件，删除导入文件也可能导致源文件被删除。继续前请核对来源、目标和备份。",
    "原版模式不保護來源檔案。匯入後網盤會接管實體檔案或物件；後續移轉儲存可能移動來源檔案，刪除匯入檔案也可能導致來源遭刪除。繼續前請確認來源、目標與備份。",
  ],
  confirm: [
    "I understand that this import does not protect the selected source files.",
    "我了解本次导入不会保护所选源文件。",
    "我了解本次匯入不會保護所選來源檔案。",
  ],
  policyReadFailed: ["Could not read storage policies.", "无法读取存储策略。", "無法讀取儲存策略。"],
  noLocalPolicy: ["No local storage policies are available.", "没有可用的本地存储策略。", "沒有可用的本機儲存策略。"],
  selectPolicy: ["Select a storage policy from the list.", "请从列表中选择存储策略。", "請從清單中選擇儲存策略。"],
  invalidScopedPath: [
    "Choose a local policy with an identifiable storage root and enter a folder inside it, without .. in the path.",
    "请选择存储根目录明确的本地策略，并输入该目录下不含 .. 的文件夹路径。",
    "請選擇儲存根目錄明確的本機策略，並輸入該目錄下不含 .. 的資料夾路徑。",
  ],
} as const;

export const ImportFileDialog = ({ open, onClose }: ImportFileDialogProps) => {
  const { t, i18n } = useTranslation("dashboard");
  const dispatch = useAppDispatch();
  const { enqueueSnackbar } = useSnackbar();
  const [loading, setLoading] = useState(false);
  const [policyState, setPolicyState] = useState<"loading" | "ready" | "failed">("loading");
  const [policies, setPolicies] = useState<StoragePolicy[]>([]);
  const [safeImportAvailable, setSafeImportAvailable] = useState<boolean | null>(null);
  const [draft, setDraft] = useState<ImportDraft>({ ...initialImportDraft });
  const [confirmation, setConfirmation] = useState<ImportConfirmation | null>(null);
  const [problem, setProblem] = useState<ImportProblem | null>(null);
  const formRef = useRef<HTMLFormElement>(null);
  const submitting = useRef(false);
  const modeLabelId = useId();
  const importWarnings = t("file.importWarnings", { returnObjects: true });
  const protectedMode = draft.mode === "protected";
  const originalConfirmed = originalImportConfirmed(draft, confirmation);
  const visiblePolicies = visibleImportPolicies(policies, draft.mode);
  const locale = (i18n.resolvedLanguage || i18n.language || "en").toLowerCase();
  const text = (key: keyof typeof modeText) => t(`file.extAdminImportModes.${key}`, {
    defaultValue: modeText[key][/^zh-(tw|hk|hant)(-|$)/.test(locale) ? 2 : /^zh(-|$)/.test(locale) ? 1 : 0],
  });

  const resetDraft = () => {
    setDraft({ ...initialImportDraft });
    setConfirmation(null);
    setProblem(null);
  };

  useEffect(() => {
    resetDraft(); // Also cover parent-driven close without passing through our handler.
    if (!open) return;
    const controller = new AbortController();
    let active = true;
    setSafeImportAvailable(null);
    setPolicies([]);
    setPolicyState("loading");
    dispatch(getStoragePolicyList({ page: 1, page_size: 1000, order_by: "id", order_direction: "asc" }))
      .then((result) => {
        if (!active) return;
        setPolicies(result.policies ?? []);
        setPolicyState("ready");
      })
      .catch(() => { if (active) setPolicyState("failed"); });

    const timeout = setTimeout(() => controller.abort(), 5000);
    fetch("/api/ext/v1/build", {
      signal: controller.signal,
      credentials: "same-origin",
      redirect: "error",
      cache: "no-store",
      headers: { Accept: "application/json" },
    })
      .then(async (response) => (response.ok ? response.json() : undefined))
      .then((build) => {
        if (active) {
          setSafeImportAvailable(build?.capability_schema === 1 &&
            build?.capabilities?.scoped_import === true && build?.capabilities?.retained_import_sources === true);
        }
      })
      .catch(() => { if (active) setSafeImportAvailable(false); })
      .finally(() => clearTimeout(timeout));
    return () => {
      active = false;
      clearTimeout(timeout);
      controller.abort();
    };
  }, [open, dispatch]);

  const editDraft = (change: Partial<Omit<ImportDraft, "mode">>) => {
    setConfirmation(null);
    setProblem(null);
    setDraft((previous) => ({ ...previous, ...change }));
  };

  const changeMode = (mode: ImportSourceMode) => {
    if (mode === draft.mode) return;
    setConfirmation(null);
    setProblem(null);
    setDraft((previous) => selectImportMode(previous, mode));
  };

  const closeDialog = () => {
    resetDraft();
    onClose();
  };

  const handleSubmit = () => {
    if (!open || policyState !== "ready" || submitting.current) return;
    if (!formRef.current?.checkValidity()) {
      formRef.current?.reportValidity();
      return;
    }
    const result = prepareImport(draft, visiblePolicies, safeImportAvailable, confirmation);
    if ("problem" in result) {
      setProblem(result.problem);
      if (result.problem === "target") {
        enqueueSnackbar(t("file.pleaseSelectUser"), { variant: "error", action: DefaultCloseAction });
      }
      return;
    }

    submitting.current = true;
    setLoading(true);
    setConfirmation(null);
    dispatch(sendImport(result.payload))
      .then(() => {
        enqueueSnackbar(t("file.importTaskCreated"), { variant: "success", action: DefaultCloseAction });
        closeDialog();
      })
      .catch(() => { /* The API client shows the request error. Require fresh confirmation before retry. */ })
      .finally(() => {
        submitting.current = false;
        setLoading(false);
      });
  };

  return (
    <DraggableDialog
      onAccept={handleSubmit}
      loading={loading}
      disabled={policyState !== "ready" || (protectedMode ? safeImportAvailable !== true : !originalConfirmed)}
      title={t("file.importExternalFolder")}
      showActions
      showCancel
      dialogProps={{ open, onClose: closeDialog, fullWidth: true, maxWidth: "sm" }}
    >
      <DialogContent>
        <form ref={formRef} onSubmit={(event) => { event.preventDefault(); handleSubmit(); }}>
          <Stack spacing={2}>
            <Alert severity="info" sx={{ fontSize: (theme) => theme.typography.body2.fontSize }}>
              {t("file.importExternalFolderDes")}
            </Alert>
            <FormControl component="fieldset" disabled={loading}>
              <FormLabel id={modeLabelId} component="legend">{text("title")}</FormLabel>
              <RadioGroup aria-labelledby={modeLabelId} value={draft.mode}
                onChange={(_event, value) => {
                  if (value === "protected" || value === "compatibility") changeMode(value);
                }}>
                <FormControlLabel value="protected" control={<Radio size="small" />} label={text("safe")} />
                <FormControlLabel value="compatibility" control={<Radio size="small" />} label={text("original")} />
              </RadioGroup>
            </FormControl>
            {protectedMode && safeImportAvailable === false && <Alert severity="warning">{text("unavailable")}</Alert>}
            {!protectedMode && (
              <Alert severity="warning" sx={{ fontSize: (theme) => theme.typography.body2.fontSize }}>
                <AlertTitle>{t("file.importWarning")}</AlertTitle>
                <Typography variant="body2">{text("originalWarning")}</Typography>
                <ul style={{ paddingInlineStart: "20px" }}>
                  {Array.isArray(importWarnings) &&
                    importWarnings.map((warning: unknown, index: number) => <li key={index}>{String(warning)}</li>)}
                </ul>
              </Alert>
            )}
            <SettingForm lgWidth={12} title={t("file.storagePolicy")}>
              <FormControl fullWidth error={problem === "policy"}>
                <DenseSelect
                  value={draft.policyId ?? ""}
                  required
                  onChange={(event) => {
                    const policyId = event.target.value;
                    if (typeof policyId === "number" && visiblePolicies.some(({ id }) => id === policyId)) {
                      editDraft({ policyId, ...(protectedMode ? { source: "" } : {}) });
                    }
                  }}
                  disabled={loading || policyState !== "ready" || visiblePolicies.length === 0}
                  inputProps={{ "aria-label": t("file.storagePolicy") }}
                  sx={{ minHeight: 39 }}
                  MenuProps={{ PaperProps: { sx: { maxWidth: 230 } }, MenuListProps: { sx: { "& .MuiMenuItem-root": { whiteSpace: "normal" } } } }}
                >
                  {visiblePolicies.map((policy) => (
                    <SquareMenuItem key={policy.id} value={policy.id}>
                      <Box sx={{ display: "flex", flexDirection: "column" }}>
                        <Typography variant="body2" fontWeight={600}>{policy.name}</Typography>
                        <Typography variant="caption" color="textSecondary">{t(`policy.${policy.type}`)}</Typography>
                      </Box>
                    </SquareMenuItem>
                  ))}
                </DenseSelect>
                {policyState === "failed" && <NoMarginHelperText error>{text("policyReadFailed")}</NoMarginHelperText>}
                {policyState === "ready" && protectedMode && visiblePolicies.length === 0 && <NoMarginHelperText>{text("noLocalPolicy")}</NoMarginHelperText>}
                {problem === "policy" && <NoMarginHelperText error>{text("selectPolicy")}</NoMarginHelperText>}
              </FormControl>
              <NoMarginHelperText>{t("file.storagePolicyDes")}</NoMarginHelperText>
            </SettingForm>
            <SettingForm lgWidth={12} title={t("file.srcFolderPath")}>
              <DenseFilledTextField
                fullWidth required disabled={loading} error={problem === "source"}
                inputProps={{ "aria-label": t("file.srcFolderPath") }}
                placeholder={protectedMode ? "folder/subfolder" : "/path/to/folder"}
                value={draft.source}
                onChange={(event) => editDraft({ source: event.target.value })}
              />
              <NoMarginHelperText>{protectedMode ? text("safeHint") : t("file.selectSrcDes")}</NoMarginHelperText>
              {protectedMode && problem === "source" && <NoMarginHelperText error>{text("invalidScopedPath")}</NoMarginHelperText>}
            </SettingForm>
            <SettingForm lgWidth={12} title={t("file.targetUser")}>
              <UserSearchInput disabled={loading} onUserSelected={(user) => editDraft({ targetUserId: user?.id ?? null })}
                label={t("file.searchUser")} required />
              <NoMarginHelperText>{t("file.targetUserDes")}</NoMarginHelperText>
            </SettingForm>
            <SettingForm lgWidth={12} title={t("file.dstFolderPath")}>
              <DenseFilledTextField
                fullWidth required disabled={loading}
                inputProps={{ "aria-label": t("file.dstFolderPath") }}
                value={draft.destination}
                onChange={(event) => editDraft({ destination: event.target.value })}
                placeholder="/"
              />
              <NoMarginHelperText>{t("file.dstFolderPathDes")}</NoMarginHelperText>
            </SettingForm>
            <SettingForm lgWidth={12}>
              <SmallFormControlLabel
                control={<Checkbox size="small" disabled={loading} checked={draft.recursive}
                  onChange={(event) => editDraft({ recursive: event.target.checked })} />}
                labelPlacement="end"
                label={<Typography variant="body2">{t("file.recursivelyImport")}</Typography>}
              />
              <NoMarginHelperText>{t("file.recursivelyImportDes")}</NoMarginHelperText>
            </SettingForm>
            <SettingForm lgWidth={12}>
              <SmallFormControlLabel
                control={<Checkbox size="small" disabled={loading} checked={draft.extractMediaMeta}
                  onChange={(event) => editDraft({ extractMediaMeta: event.target.checked })} />}
                labelPlacement="end"
                label={<Typography variant="body2">{t("file.extractMediaMeta")}</Typography>}
              />
              <NoMarginHelperText>{t("file.extractMediaMetaDes")}</NoMarginHelperText>
            </SettingForm>
            {!protectedMode && (
              <SmallFormControlLabel
                control={<Checkbox size="small" disabled={loading} checked={originalConfirmed}
                  onChange={(event) => setConfirmation(event.target.checked ? confirmOriginalImport(draft) : null)} />}
                labelPlacement="end"
                label={<Typography variant="body2">{text("confirm")}</Typography>}
              />
            )}
          </Stack>
        </form>
      </DialogContent>
    </DraggableDialog>
  );
};

export default ImportFileDialog;
