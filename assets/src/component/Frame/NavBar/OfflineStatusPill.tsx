import { CloudOffOutlined, SyncOutlined } from "@mui/icons-material";
import { alpha, Chip, Tooltip, useTheme } from "@mui/material";
import React, { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import { countPendingSyncItems, OFFLINE_SYNC_QUEUE_EVENT } from "../../Viewers/offlineQueue.ts";
import { listOfflineDocuments, OFFLINE_MANIFEST_EVENT } from "../../Viewers/offlineReadingCache.ts";
import { flushAllOfflineSyncQueues } from "../../Viewers/readingSync.ts";

const OfflineStatusPill: React.FC = () => {
  const { t } = useTranslation("application");
  const navigate = useNavigate();
  const theme = useTheme();
  const isDark = theme.palette.mode === "dark";

  const [online, setOnline] = useState<boolean>(() =>
    typeof navigator !== "undefined" ? navigator.onLine !== false : true,
  );
  const [cachedCount, setCachedCount] = useState<number>(() => listOfflineDocuments().length);
  const [pendingCount, setPendingCount] = useState<number>(() => countPendingSyncItems().total);

  useEffect(() => {
    const syncState = () => {
      setOnline(typeof navigator !== "undefined" ? navigator.onLine !== false : true);
      setCachedCount(listOfflineDocuments().length);
      setPendingCount(countPendingSyncItems().total);
    };
    const handleOnline = () => {
      syncState();
      void flushAllOfflineSyncQueues().finally(() => {
        setPendingCount(countPendingSyncItems().total);
      });
    };
    const handleOffline = () => {
      syncState();
    };

    window.addEventListener("online", handleOnline);
    window.addEventListener("offline", handleOffline);
    window.addEventListener(OFFLINE_MANIFEST_EVENT, syncState);
    window.addEventListener(OFFLINE_SYNC_QUEUE_EVENT, syncState);
    return () => {
      window.removeEventListener("online", handleOnline);
      window.removeEventListener("offline", handleOffline);
      window.removeEventListener(OFFLINE_MANIFEST_EVENT, syncState);
      window.removeEventListener(OFFLINE_SYNC_QUEUE_EVENT, syncState);
    };
  }, []);

  if (online && pendingCount === 0) {
    return null;
  }

  const label = !online
    ? pendingCount > 0
      ? t("offlinePack.offlinePillWithPending", {
          defaultValue: "Offline · {{count}} pending",
          count: pendingCount,
        })
      : t("offlinePack.offlinePill", { defaultValue: "Offline" })
    : t("offlinePack.syncingPendingPill", {
        defaultValue: "{{count}} pending sync",
        count: pendingCount,
      });

  const tooltip = !online
    ? t("offlinePack.offlinePillTooltip", {
        defaultValue: "Offline mode active. {{cached}} cached document(s) ready to read.",
        cached: cachedCount,
      })
    : t("offlinePack.syncingPendingTooltip", {
        defaultValue: "Queued reading progress and notes waiting to sync.",
      });

  const tint = !online
    ? isDark
      ? "#D9B46C"
      : "#8A6D3B"
    : isDark
      ? "#7CB096"
      : "#355848";

  return (
    <Tooltip title={tooltip}>
      <Chip
        size="small"
        icon={
          !online ? (
            <CloudOffOutlined sx={{ fontSize: 15, color: `${tint} !important` }} />
          ) : (
            <SyncOutlined sx={{ fontSize: 15, color: `${tint} !important` }} />
          )
        }
        label={label}
        onClick={() => navigate("/knowledge?tab=offline")}
        sx={{
          mr: 0.75,
          height: 26,
          fontSize: "0.73rem",
          fontWeight: 600,
          fontVariantNumeric: "tabular-nums",
          cursor: "pointer",
          color: tint,
          bgcolor: alpha(tint, isDark ? 0.16 : 0.1),
          border: `1px solid ${alpha(tint, isDark ? 0.36 : 0.26)}`,
          "&:hover": {
            bgcolor: alpha(tint, isDark ? 0.24 : 0.16),
          },
        }}
      />
    </Tooltip>
  );
};

export default OfflineStatusPill;
