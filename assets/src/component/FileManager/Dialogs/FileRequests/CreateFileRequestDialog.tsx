import { LoadingButton } from "@mui/lab";
import {
  Alert,
  Box,
  Button,
  DialogContent,
  Divider,
  FormControlLabel,
  IconButton,
  InputAdornment,
  Stack,
  Switch,
  Tooltip,
  Typography,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  FileRequestDTO,
  sendCreateFileRequest,
  sendUpdateFileRequest,
} from "../../../../api/extFileRequests.ts";
import { FileType } from "../../../../api/explorer.ts";
import {
  closeCreateFileRequestDialog,
  increaseFileRequestGeneration,
} from "../../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../../redux/hooks.ts";
import { copyToClipboard } from "../../../../util";
import DraggableDialog from "../../../Dialogs/DraggableDialog.tsx";
import FileBadge from "../../FileBadge.tsx";
import { DenseFilledTextField, SecondaryButton } from "../../../Common/StyledComponents.tsx";
import { DefaultCloseAction } from "../../../Common/Snackbar/snackbar.tsx";
import CheckmarkCircleFilled from "../../../Icons/CheckmarkCircleFilled.tsx";
import CopyOutlined from "../../../Icons/CopyOutlined.tsx";
import Open from "../../../Icons/Open.tsx";
import {
  buildCollectUrl,
  normalizeFolderURIInput,
  parseAllowedExtsInput,
  parseSizeMBInput,
} from "../../../Pages/Collect/collectValidation.ts";

export interface FileRequestFormDialogProps {
  open: boolean;
  onClose: () => void;
  initialUri?: string;
  editing?: FileRequestDTO | null;
  onSaved?: (item: FileRequestDTO, isEdit: boolean) => void;
}

function toDatetimeLocalValue(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export const FileRequestFormDialog = ({
  open,
  onClose,
  initialUri,
  editing,
  onSaved,
}: FileRequestFormDialogProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const isEdit = !!editing;

  const [folderUri, setFolderUri] = useState("cloudreve://my");
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [password, setPassword] = useState("");
  const [clearPassword, setClearPassword] = useState(false);
  const [expiresLocal, setExpiresLocal] = useState("");
  const [clearExpires, setClearExpires] = useState(false);
  const [maxSizeMB, setMaxSizeMB] = useState("");
  const [maxFiles, setMaxFiles] = useState("");
  const [allowedExts, setAllowedExts] = useState("");
  const [slug, setSlug] = useState("");
  const [groupBySubmitter, setGroupBySubmitter] = useState(true);
  const [loading, setLoading] = useState(false);
  const [createdResult, setCreatedResult] = useState<FileRequestDTO | null>(null);
  const [formError, setFormError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setFormError(null);
    setCreatedResult(null);
    if (editing) {
      setFolderUri(editing.folder_uri || "cloudreve://my");
      setTitle(editing.title || "");
      setDescription(editing.description || "");
      setPassword("");
      setClearPassword(false);
      setExpiresLocal(toDatetimeLocalValue(editing.expires_at));
      setClearExpires(false);
      setMaxSizeMB(editing.max_file_size > 0 ? String(Math.round((editing.max_file_size / (1024 * 1024)) * 100) / 100) : "");
      setMaxFiles(editing.max_files > 0 ? String(editing.max_files) : "");
      setAllowedExts((editing.allowed_exts || []).join(", "));
      setSlug(editing.token || "");
      setGroupBySubmitter(!!editing.group_by_submitter);
    } else {
      const target = initialUri || "cloudreve://my";
      setFolderUri(target);
      setTitle("");
      setDescription("");
      setPassword("");
      setClearPassword(false);
      setExpiresLocal("");
      setClearExpires(false);
      setMaxSizeMB("");
      setMaxFiles("");
      setAllowedExts("");
      setSlug("");
      setGroupBySubmitter(true);
    }
  }, [open, editing, initialUri]);

  const handleSubmit = useCallback(async () => {
    setFormError(null);
    const trimmedTitle = title.trim();
    if (!trimmedTitle) {
      setFormError(t("application:fileRequests.titleRequired"));
      return;
    }

    let expiresISO: string | null | undefined = undefined;
    if (expiresLocal.trim()) {
      const parsedDate = new Date(expiresLocal);
      if (Number.isNaN(parsedDate.getTime())) {
        setFormError(t("application:fileRequests.invalidExpiry"));
        return;
      }
      expiresISO = parsedDate.toISOString();
    }

    const parsedMaxSize = parseSizeMBInput(maxSizeMB);
    const parsedMaxFiles = maxFiles.trim() ? Math.max(0, Math.floor(Number(maxFiles))) : 0;
    if (maxFiles.trim() && (!Number.isFinite(Number(maxFiles)) || Number(maxFiles) < 0)) {
      setFormError(t("application:fileRequests.invalidMaxFiles"));
      return;
    }
    const exts = parseAllowedExtsInput(allowedExts);

    setLoading(true);
    try {
      if (isEdit && editing) {
        const updated = await dispatch(
          sendUpdateFileRequest(editing.id, {
            title: trimmedTitle,
            description: description.trim(),
            ...(password ? { password } : {}),
            ...(clearPassword ? { clear_password: true } : {}),
            ...(clearExpires ? { clear_expires: true } : expiresISO ? { expires_at: expiresISO } : {}),
            max_file_size: parsedMaxSize,
            max_files: parsedMaxFiles,
            allowed_exts: exts,
            group_by_submitter: groupBySubmitter,
          }),
        );
        dispatch(increaseFileRequestGeneration());
        enqueueSnackbar(t("application:fileRequests.updated"), {
          variant: "success",
          action: DefaultCloseAction,
        });
        onSaved?.(updated, true);
        onClose();
      } else {
        const normalizedURI = normalizeFolderURIInput(folderUri);
        const created = await dispatch(
          sendCreateFileRequest({
            uri: normalizedURI,
            title: trimmedTitle,
            description: description.trim() || undefined,
            password: password || undefined,
            expires_at: expiresISO ?? undefined,
            max_file_size: parsedMaxSize,
            max_files: parsedMaxFiles,
            allowed_exts: exts,
            group_by_submitter: groupBySubmitter,
            slug: slug.trim() || undefined,
          }),
        );
        dispatch(increaseFileRequestGeneration());
        setCreatedResult(created);
        onSaved?.(created, false);
        enqueueSnackbar(t("application:fileRequests.created"), {
          variant: "success",
          action: DefaultCloseAction,
        });
      }
    } catch {
      // Request utility displays snackbar errors
    } finally {
      setLoading(false);
    }
  }, [
    allowedExts,
    clearExpires,
    clearPassword,
    description,
    dispatch,
    editing,
    expiresLocal,
    folderUri,
    groupBySubmitter,
    isEdit,
    maxFiles,
    maxSizeMB,
    onClose,
    onSaved,
    password,
    slug,
    t,
    title,
  ]);

  const createdUrl = createdResult ? buildCollectUrl(createdResult.url || createdResult.token) : "";

  return (
    <DraggableDialog
      title={isEdit ? t("application:fileRequests.editTitle") : t("application:fileRequests.createTitle")}
      showActions={!createdResult}
      showCancel={!createdResult}
      okText={isEdit ? t("application:fileRequests.saveChanges") : t("application:fileRequests.createAction")}
      loading={loading}
      onAccept={handleSubmit}
      dialogProps={{
        open,
        onClose,
        fullWidth: true,
        maxWidth: "sm",
      }}
    >
      <DialogContent sx={{ pt: 1 }}>
        {createdResult ? (
          <Stack spacing={2.5} sx={{ py: 1 }}>
            <Alert
              severity="success"
              icon={<CheckmarkCircleFilled fontSize="small" />}
              sx={{ border: (theme) => `1px solid ${theme.palette.divider}` }}
            >
              {t("application:fileRequests.createdBanner")}
            </Alert>
            <Box
              sx={{
                p: 2,
                borderRadius: 2,
                border: (theme) => `1px solid ${theme.palette.divider}`,
                backgroundColor: (theme) => theme.palette.background.default,
              }}
            >
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.75 }}>
                {t("application:fileRequests.publicDropLink")}
              </Typography>
              <DenseFilledTextField
                fullWidth
                value={createdUrl}
                InputProps={{
                  readOnly: true,
                  endAdornment: (
                    <InputAdornment position="end">
                      <Tooltip title={t("application:fileManager.copyToClipboard")}>
                        <IconButton size="small" onClick={() => copyToClipboard(createdUrl)}>
                          <CopyOutlined fontSize="small" />
                        </IconButton>
                      </Tooltip>
                    </InputAdornment>
                  ),
                }}
              />
              <Stack direction="row" spacing={1.5} sx={{ mt: 2 }}>
                <Button variant="contained" startIcon={<CopyOutlined />} onClick={() => copyToClipboard(createdUrl)}>
                  {t("application:fileRequests.copyLink")}
                </Button>
                <SecondaryButton
                  startIcon={<Open />}
                  onClick={() => window.open(createdUrl, "_blank", "noopener,noreferrer")}
                >
                  {t("application:fileRequests.openPublicPage")}
                </SecondaryButton>
                <Box sx={{ flexGrow: 1 }} />
                <SecondaryButton onClick={onClose}>{t("application:fileRequests.done")}</SecondaryButton>
              </Stack>
            </Box>
          </Stack>
        ) : (
          <Stack spacing={2}>
            {formError && <Alert severity="error">{formError}</Alert>}

            <Box>
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.75 }}>
                {t("application:fileRequests.targetFolder")}
              </Typography>
              {isEdit || initialUri ? (
                <Box
                  sx={{
                    p: 1,
                    borderRadius: 1.5,
                    border: (theme) => `1px solid ${theme.palette.divider}`,
                    display: "inline-flex",
                    alignItems: "center",
                  }}
                >
                  <FileBadge simplifiedFile={{ path: folderUri, type: FileType.folder }} clickable={false} />
                </Box>
              ) : (
                <DenseFilledTextField
                  fullWidth
                  value={folderUri}
                  onChange={(e) => setFolderUri(e.target.value)}
                  placeholder="cloudreve://my/Inbox"
                  helperText={t("application:fileRequests.targetFolderHelper")}
                />
              )}
            </Box>

            <DenseFilledTextField
              fullWidth
              required
              label={t("application:fileRequests.titleLabel")}
              placeholder={t("application:fileRequests.titlePlaceholder")}
              value={title}
              onChange={(e) => setTitle(e.target.value)}
            />

            <DenseFilledTextField
              fullWidth
              multiline
              minRows={2}
              maxRows={4}
              label={t("application:fileRequests.descriptionLabel")}
              placeholder={t("application:fileRequests.descriptionPlaceholder")}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />

            <Divider />

            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5}>
              <DenseFilledTextField
                fullWidth
                type="number"
                label={t("application:fileRequests.maxFileSizeMB")}
                placeholder={t("application:fileRequests.unlimited")}
                inputProps={{ min: 0, step: "any" }}
                value={maxSizeMB}
                onChange={(e) => setMaxSizeMB(e.target.value)}
              />
              <DenseFilledTextField
                fullWidth
                type="number"
                label={t("application:fileRequests.maxFilesLabel")}
                placeholder={t("application:fileRequests.unlimited")}
                inputProps={{ min: 0, step: 1 }}
                value={maxFiles}
                onChange={(e) => setMaxFiles(e.target.value)}
              />
            </Stack>

            <DenseFilledTextField
              fullWidth
              label={t("application:fileRequests.allowedExtsLabel")}
              placeholder=".pdf, .docx, .png"
              helperText={t("application:fileRequests.allowedExtsHelper")}
              value={allowedExts}
              onChange={(e) => setAllowedExts(e.target.value)}
            />

            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} alignItems="flex-start">
              <DenseFilledTextField
                fullWidth
                type="password"
                label={t("application:fileRequests.passwordLabel")}
                placeholder={
                  isEdit && editing?.has_password
                    ? t("application:fileRequests.passwordKeepExisting")
                    : t("application:fileRequests.passwordOptional")
                }
                disabled={clearPassword}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                helperText={
                  isEdit && editing?.has_password ? (
                    <FormControlLabel
                      sx={{ m: 0 }}
                      control={
                        <Switch
                          size="small"
                          checked={clearPassword}
                          onChange={(e) => {
                            setClearPassword(e.target.checked);
                            if (e.target.checked) setPassword("");
                          }}
                        />
                      }
                      label={<Typography variant="caption">{t("application:fileRequests.clearPassword")}</Typography>}
                    />
                  ) : undefined
                }
              />

              <DenseFilledTextField
                fullWidth
                type="datetime-local"
                label={t("application:fileRequests.expiresAtLabel")}
                InputLabelProps={{ shrink: true }}
                disabled={clearExpires}
                value={expiresLocal}
                onChange={(e) => {
                  setExpiresLocal(e.target.value);
                  setClearExpires(false);
                }}
                helperText={
                  isEdit && editing?.expires_at ? (
                    <FormControlLabel
                      sx={{ m: 0 }}
                      control={
                        <Switch
                          size="small"
                          checked={clearExpires}
                          onChange={(e) => {
                            setClearExpires(e.target.checked);
                            if (e.target.checked) setExpiresLocal("");
                          }}
                        />
                      }
                      label={<Typography variant="caption">{t("application:fileRequests.clearExpiry")}</Typography>}
                    />
                  ) : undefined
                }
              />
            </Stack>

            {!isEdit && (
              <DenseFilledTextField
                fullWidth
                label={t("application:fileRequests.customSlugLabel")}
                placeholder="design-review-q4"
                helperText={t("application:fileRequests.customSlugHelper")}
                value={slug}
                onChange={(e) => setSlug(e.target.value)}
              />
            )}

            <Box
              sx={{
                p: 1.5,
                borderRadius: 1.5,
                border: (theme) => `1px solid ${theme.palette.divider}`,
                display: "flex",
                alignItems: "center",
                justifyContent: "space-between",
                gap: 2,
              }}
            >
              <Box>
                <Typography variant="body2" fontWeight={600}>
                  {t("application:fileRequests.groupBySubmitterLabel")}
                </Typography>
                <Typography variant="caption" color="text.secondary">
                  {t("application:fileRequests.groupBySubmitterDesc")}
                </Typography>
              </Box>
              <Switch checked={groupBySubmitter} onChange={(e) => setGroupBySubmitter(e.target.checked)} />
            </Box>
          </Stack>
        )}
      </DialogContent>
    </DraggableDialog>
  );
};

const CreateFileRequestDialog = () => {
  const dispatch = useAppDispatch();
  const open = useAppSelector((state) => state.globalState.createFileRequestDialogOpen);
  const uri = useAppSelector((state) => state.globalState.createFileRequestDialogUri);

  const onClose = useCallback(() => {
    dispatch(closeCreateFileRequestDialog());
  }, [dispatch]);

  return <FileRequestFormDialog open={!!open} onClose={onClose} initialUri={uri} />;
};

export default CreateFileRequestDialog;
