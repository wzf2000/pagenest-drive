import {
  Alert,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  Grid,
  LinearProgress,
  Stack,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  Typography,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { sendRenameFile } from "../../../api/api.ts";
import { FileResponse } from "../../../api/explorer.ts";
import { clearSelected } from "../../../redux/fileManagerSlice.ts";
import { closeBatchRenameDialog } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { refreshFileList } from "../../../redux/thunks/filemanager.ts";
import RenameOutlined from "../../Icons/RenameOutlined.tsx";
import { FileManagerIndex } from "../FileManager.tsx";
import { BatchRenameOptions, buildBatchRenamePlan } from "./batchRename.ts";

const TEMPLATE_TOKENS = ["{YYYY}", "{MM}", "{DD}", "{n}", "{001}"];

const BatchRenameDialog = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();

  const open = Boolean(useAppSelector((state) => state.globalState.batchRenameDialogOpen));
  const targetFiles = useAppSelector((state) => state.globalState.batchRenameDialogFiles) ?? [];
  const fmIndex = useAppSelector((state) => state.globalState.batchRenameDialogIndex) ?? FileManagerIndex.main;
  const folderFiles = useAppSelector((state) => state.fileManager[fmIndex]?.list?.files) ?? [];

  const [find, setFind] = useState("");
  const [replace, setReplace] = useState("");
  const [useRegex, setUseRegex] = useState(false);
  const [caseSensitive, setCaseSensitive] = useState(false);
  const [prefix, setPrefix] = useState("");
  const [suffix, setSuffix] = useState("");
  const [preserveExtension, setPreserveExtension] = useState(true);
  const [startIndex, setStartIndex] = useState(1);
  const [running, setRunning] = useState(false);
  const [progressDone, setProgressDone] = useState(0);
  const [summary, setSummary] = useState<{
    succeeded: number;
    failures: { name: string; reason: string }[];
  } | null>(null);

  useEffect(() => {
    if (open) {
      setFind("");
      setReplace("");
      setUseRegex(false);
      setCaseSensitive(false);
      setPrefix("");
      setSuffix("");
      setPreserveExtension(true);
      setStartIndex(1);
      setRunning(false);
      setProgressDone(0);
      setSummary(null);
    }
  }, [open, targetFiles.length]);

  const existingSiblingNames = useMemo(
    () => folderFiles.map((f) => f.name).filter(Boolean),
    [folderFiles],
  );

  const plan = useMemo(() => {
    const inputs = targetFiles.map((f: FileResponse) => ({
      id: f.id,
      name: f.name,
      path: f.path,
      type: f.type,
      updated_at: f.updated_at,
      created_at: f.created_at,
    }));
    const options: BatchRenameOptions = {
      find,
      replace,
      useRegex,
      caseSensitive,
      prefix,
      suffix,
      preserveExtension,
      startNumber: startIndex,
      step: 1,
      dateSource: "now",
    };
    return buildBatchRenamePlan(inputs, options, existingSiblingNames, new Date());
  }, [
    targetFiles,
    find,
    replace,
    useRegex,
    caseSensitive,
    prefix,
    suffix,
    preserveExtension,
    startIndex,
    existingSiblingNames,
  ]);

  const canExecute =
    !plan.regexError && plan.conflictCount === 0 && plan.invalidCount === 0 && !plan.hasCycleConflict;

  const fileById = useMemo(() => {
    const m = new Map<string, FileResponse>();
    for (const f of targetFiles) {
      m.set(f.id, f);
    }
    return m;
  }, [targetFiles]);

  const handleClose = () => {
    if (!running) {
      dispatch(closeBatchRenameDialog());
    }
  };

  const handleExecute = async () => {
    if (!canExecute || plan.executionOrder.length === 0 || running) {
      return;
    }
    setRunning(true);
    setProgressDone(0);
    setSummary(null);

    let succeeded = 0;
    const failures: { name: string; reason: string }[] = [];

    for (let i = 0; i < plan.executionOrder.length; i++) {
      const item = plan.executionOrder[i];
      const origFile = fileById.get(item.id);
      if (!origFile) {
        setProgressDone(i + 1);
        continue;
      }
      try {
        await dispatch(
          sendRenameFile({
            uri: origFile.path,
            new_name: item.newName,
          }),
        );
        succeeded += 1;
      } catch (err) {
        failures.push({
          name: item.oldName,
          reason: err instanceof Error ? err.message : String(err),
        });
      }
      setProgressDone(i + 1);
    }

    setRunning(false);
    setSummary({ succeeded, failures });
    dispatch(refreshFileList(fmIndex));

    if (failures.length === 0) {
      dispatch(clearSelected({ index: fmIndex, value: undefined }));
      enqueueSnackbar({
        message: t("application:modals.batchRenameSuccess", {
          count: succeeded,
          defaultValue: "Renamed {{count}} items successfully",
        }),
        variant: "success",
      });
      dispatch(closeBatchRenameDialog());
    } else {
      enqueueSnackbar({
        message: t("application:modals.batchRenamePartial", {
          ok: succeeded,
          fail: failures.length,
          defaultValue: "Renamed {{ok}} items; {{fail}} failed",
        }),
        variant: "warning",
      });
    }
  };

  const appendTokenTo = (setter: React.Dispatch<React.SetStateAction<string>>, token: string) => {
    setter((prev) => `${prev}${token}`);
  };

  return (
    <Dialog open={open} onClose={handleClose} fullWidth maxWidth="md">
      <DialogTitle>
        <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
          <Stack direction="row" alignItems="center" spacing={1}>
            <RenameOutlined fontSize="small" color="primary" />
            <Typography variant="h6" component="span" sx={{ fontSize: "1rem", fontWeight: 600 }}>
              {t("application:modals.batchRenameTitle", {
                count: targetFiles.length,
                defaultValue: "Batch Rename ({{count}} items)",
              })}
            </Typography>
          </Stack>
          <Stack direction="row" spacing={0.75}>
            <Chip
              size="small"
              color="primary"
              variant="outlined"
              label={t("application:modals.batchRenameReadyCount", {
                count: plan.changedCount,
                defaultValue: "{{count}} to rename",
              })}
            />
            {(plan.conflictCount > 0 || plan.invalidCount > 0) && (
              <Chip
                size="small"
                color="error"
                label={t("application:modals.batchRenameIssueCount", {
                  count: plan.conflictCount + plan.invalidCount,
                  defaultValue: "{{count}} conflicts/errors",
                })}
              />
            )}
          </Stack>
        </Stack>
      </DialogTitle>
      <DialogContent dividers sx={{ display: "flex", flexDirection: "column", gap: 1.75 }}>
        <Grid container spacing={1.5}>
          <Grid item xs={12} sm={6}>
            <TextField
              fullWidth
              size="small"
              label={t("application:modals.batchRenameFind", { defaultValue: "Find" })}
              value={find}
              onChange={(e) => setFind(e.target.value)}
              disabled={running}
              placeholder={useRegex ? "e.g. ^IMG_(\\d+)" : "Text to replace"}
            />
          </Grid>
          <Grid item xs={12} sm={6}>
            <TextField
              fullWidth
              size="small"
              label={t("application:modals.batchRenameReplace", { defaultValue: "Replace with" })}
              value={replace}
              onChange={(e) => setReplace(e.target.value)}
              disabled={running}
              placeholder={useRegex ? "e.g. Photo_$1" : "Replacement text"}
            />
          </Grid>
          <Grid item xs={12} sm={5}>
            <TextField
              fullWidth
              size="small"
              label={t("application:modals.batchRenamePrefix", { defaultValue: "Prefix" })}
              value={prefix}
              onChange={(e) => setPrefix(e.target.value)}
              disabled={running}
              placeholder="{YYYY}-{MM}-{DD}_"
            />
          </Grid>
          <Grid item xs={12} sm={5}>
            <TextField
              fullWidth
              size="small"
              label={t("application:modals.batchRenameSuffix", { defaultValue: "Suffix" })}
              value={suffix}
              onChange={(e) => setSuffix(e.target.value)}
              disabled={running}
              placeholder="_{001}"
            />
          </Grid>
          <Grid item xs={12} sm={2}>
            <TextField
              fullWidth
              size="small"
              type="number"
              label={t("application:modals.batchRenameStartNum", { defaultValue: "Start #" })}
              value={startIndex}
              onChange={(e) => setStartIndex(Number(e.target.value) || 0)}
              disabled={running}
            />
          </Grid>
        </Grid>

        <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap">
          <Typography variant="caption" color="text.secondary">
            {t("application:modals.batchRenameTokensHint", {
              defaultValue: "Insert token into suffix:",
            })}
          </Typography>
          {TEMPLATE_TOKENS.map((tok) => (
            <Chip
              key={tok}
              size="small"
              clickable
              variant="outlined"
              label={tok}
              onClick={() => appendTokenTo(setSuffix, tok)}
              sx={{ height: 22, fontFamily: "monospace" }}
            />
          ))}
        </Stack>

        <Stack direction="row" spacing={2} flexWrap="wrap">
          <FormControlLabel
            control={
              <Switch size="small" checked={useRegex} onChange={(e) => setUseRegex(e.target.checked)} disabled={running} />
            }
            label={<Typography variant="body2">{t("application:modals.batchRenameRegex", { defaultValue: "Regex" })}</Typography>}
          />
          <FormControlLabel
            control={
              <Switch
                size="small"
                checked={caseSensitive}
                onChange={(e) => setCaseSensitive(e.target.checked)}
                disabled={running}
              />
            }
            label={
              <Typography variant="body2">
                {t("application:modals.batchRenameCaseSensitive", { defaultValue: "Case sensitive" })}
              </Typography>
            }
          />
          <FormControlLabel
            control={
              <Switch
                size="small"
                checked={preserveExtension}
                onChange={(e) => setPreserveExtension(e.target.checked)}
                disabled={running}
              />
            }
            label={
              <Typography variant="body2">
                {t("application:modals.batchRenamePreserveExt", { defaultValue: "Keep file extension" })}
              </Typography>
            }
          />
        </Stack>

        {plan.regexError && (
          <Alert severity="error">
            {t("application:modals.batchRenameRegexError", {
              error: plan.regexError,
              defaultValue: "Invalid regex: {{error}}",
            })}
          </Alert>
        )}

        {summary && summary.failures.length > 0 && (
          <Alert severity="warning">
            <Typography variant="body2" fontWeight={600}>
              {t("application:modals.batchRenamePartial", {
                ok: summary.succeeded,
                fail: summary.failures.length,
                defaultValue: "Renamed {{ok}} items; {{fail}} failed",
              })}
            </Typography>
            {summary.failures.slice(0, 5).map((f) => (
              <Typography key={f.name} variant="caption" display="block">
                {f.name}: {f.reason}
              </Typography>
            ))}
          </Alert>
        )}

        {running && (
          <Box>
            <LinearProgress
              variant="determinate"
              value={plan.executionOrder.length > 0 ? Math.round((progressDone / plan.executionOrder.length) * 100) : 0}
            />
            <Typography variant="caption" color="text.secondary" sx={{ mt: 0.5, display: "block" }}>
              {progressDone} / {plan.executionOrder.length}
            </Typography>
          </Box>
        )}

        <TableContainer
          sx={{
            border: "1px solid",
            borderColor: "divider",
            borderRadius: 1,
            maxHeight: 320,
          }}
        >
          <Table size="small" stickyHeader>
            <TableHead>
              <TableRow>
                <TableCell>{t("application:modals.batchRenameOriginal", { defaultValue: "Original Name" })}</TableCell>
                <TableCell>{t("application:modals.batchRenamePreview", { defaultValue: "New Name" })}</TableCell>
                <TableCell width={120}>{t("application:modals.batchRenameStatus", { defaultValue: "Status" })}</TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {plan.items.map((item) => {
                const statusColor =
                  item.status === "ready"
                    ? "primary"
                    : item.status === "conflict" || item.status === "invalid"
                      ? "error"
                      : "default";
                const statusLabel =
                  item.status === "ready"
                    ? t("application:modals.batchRenameStatusReady", { defaultValue: "Ready" })
                    : item.status === "conflict"
                      ? t("application:modals.batchRenameStatusConflict", { defaultValue: "Conflict" })
                      : item.status === "invalid"
                        ? t("application:modals.batchRenameStatusInvalid", { defaultValue: "Invalid" })
                        : t("application:modals.batchRenameStatusUnchanged", { defaultValue: "Unchanged" });
                return (
                  <TableRow key={item.id} hover>
                    <TableCell sx={{ fontSize: "0.8125rem", wordBreak: "break-all" }}>{item.oldName}</TableCell>
                    <TableCell
                      sx={{
                        fontSize: "0.8125rem",
                        wordBreak: "break-all",
                        fontWeight: item.changed ? 600 : 400,
                        color:
                          item.status === "conflict" || item.status === "invalid"
                            ? "error.main"
                            : item.changed
                              ? "primary.main"
                              : "text.secondary",
                      }}
                    >
                      {item.newName}
                    </TableCell>
                    <TableCell>
                      <Chip
                        size="small"
                        color={statusColor}
                        variant={item.status === "unchanged" ? "outlined" : "filled"}
                        label={statusLabel}
                        title={item.error || undefined}
                        sx={{ height: 20, fontSize: "0.7rem" }}
                      />
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </TableContainer>
      </DialogContent>
      <DialogActions>
        <Button onClick={handleClose} disabled={running}>
          {t("application:modals.cancel")}
        </Button>
        <Button
          variant="contained"
          onClick={() => void handleExecute()}
          disabled={running || !canExecute || plan.changedCount === 0}
        >
          {t("application:modals.batchRenameApply", {
            count: plan.changedCount,
            defaultValue: "Apply ({{count}})",
          })}
        </Button>
      </DialogActions>
    </Dialog>
  );
};

export default BatchRenameDialog;
