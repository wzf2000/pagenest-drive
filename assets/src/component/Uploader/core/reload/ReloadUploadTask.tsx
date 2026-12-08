import { Box, Button, LinearProgress, Stack, Typography } from "@mui/material";
import { type ReactNode, useEffect, useId, useState, useSyncExternalStore } from "react";
import { useTranslation } from "react-i18next";
import { uploadReloadController } from "./controller.ts";

const controller = uploadReloadController;

/** Separate opt-in transfer; never changes rendering or controls of legacy upload rows. */
export default function ReloadUploadTask({ children, emptyLegacyList, expand }: {
  readonly children: ReactNode;
  readonly emptyLegacyList: boolean;
  readonly expand: (expanded: true) => void;
}) {
  const { t } = useTranslation("application", { keyPrefix: "uploader.reload" });
  const { enabled, task } = useSyncExternalStore(controller.subscribe, controller.getSnapshot);
  const [requested, setRequested] = useState(false);
  const titleId = useId();
  useEffect(() => {
    if (task?.phase !== "uploading") setRequested(false);
  }, [task?.phase, task?.uri]);
  useEffect(() => {
    if (enabled && (task?.phase === "negotiating" || task?.phase === "verifying" || task?.phase === "uploading")) expand(true);
  }, [enabled, task?.phase, expand]);

  if (!enabled || !task) return <>{children}</>;

  const phase = task.phase;
  const terminal = phase === "error" || phase === "complete" || phase === "canceled";
  const progress = task.totalBytes > 0 ? Math.min(100, Math.max(0, task.acknowledgedBytes / task.totalBytes * 100)) : 0;
  const operation = (action: () => void | Promise<void>) => () => {
    void Promise.resolve().then(action).catch(() => {});
  };
  const prepare = () => {
    setRequested(true);
    void Promise.resolve().then(controller.prepareToRefresh).catch(() => setRequested(false));
  };

  return (
    <>
    <Box component="section" aria-labelledby={titleId} data-testid="upload-reload-task" data-phase={phase}
      sx={{ px: 2, py: 1.5, borderBottom: 1, borderColor: "divider" }}>
      <Stack gap={1}>
        <Typography id={titleId} variant="subtitle2" noWrap title={task.name}>{t("title", { name: task.name })}</Typography>
        <Typography variant="body2" color={phase === "error" ? "warning.main" : "text.secondary"}
          role={phase === "error" ? "alert" : "status"}>
          {phase === "error" ? t(`errors.${task.error ?? "unconfirmed"}`) :
            t(`status.${requested && phase === "uploading" ? "pauseRequested" : phase}`)}
        </Typography>
        {(phase === "uploading" || phase === "saving" || phase === "saved" || phase === "complete") && (
          <LinearProgress variant="determinate" value={progress} aria-label={t("acknowledgedProgress")} />
        )}
        {phase === "uploading" && (
          <Stack direction="row" gap={1} flexWrap="wrap">
            <Button size="small" variant="outlined" onClick={prepare} disabled={requested} data-testid="upload-reload-prepare">
              {t("prepare")}
            </Button>
            <Button size="small" color="inherit" onClick={operation(controller.cancel)} disabled={requested}>
              {t("cancel")}
            </Button>
          </Stack>
        )}
        {phase === "saved" && (
          <Button size="small" variant="outlined" sx={{ alignSelf: "flex-start" }}
            onClick={() => window.location.reload()} data-testid="upload-reload-refresh">
            {t("refresh")}
          </Button>
        )}
        {terminal && (
          <Button size="small" color="inherit" sx={{ alignSelf: "flex-start" }} onClick={operation(controller.dismiss)}>
            {t("dismiss")}
          </Button>
        )}
      </Stack>
    </Box>
    {!emptyLegacyList && children}
    </>
  );
}
