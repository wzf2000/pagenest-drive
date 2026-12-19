import { useEffect, useMemo, useState } from "react";
import { sendGetPublicShareDelivery, ShareDeliveryPublicDTO } from "../../../api/extShareDelivery.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import CrUri, { Filesystem } from "../../../util/uri.ts";
import { FileManagerIndex } from "../FileManager.tsx";
import { extractShareIdFromUriString, findLoadedShareInfoForUri } from "../Dialogs/Share/shareDeliveryLogic.ts";

export interface ActiveShareDeliveryState {
  isShare: boolean;
  shareId: string | null;
  delivery?: ShareDeliveryPublicDTO;
}

export function useActiveShareDelivery(
  fmIndex = FileManagerIndex.main,
  fallbackPath?: string,
): ActiveShareDeliveryState {
  const dispatch = useAppDispatch();
  const currentPath = useAppSelector((state) => state.fileManager[fmIndex]?.path) || fallbackPath;
  const shareInfoMap = useAppSelector((state) => state.globalState.shareInfo);
  const [fetched, setFetched] = useState<{ shareId: string; delivery: ShareDeliveryPublicDTO } | null>(null);

  const shareId = useMemo(() => extractShareIdFromUriString(currentPath), [currentPath]);
  const isShare = useMemo(() => {
    if (!currentPath) return false;
    try {
      return new CrUri(currentPath).fs() === Filesystem.share;
    } catch {
      return false;
    }
  }, [currentPath]);

  const loadedShare = useMemo(
    () => (isShare ? findLoadedShareInfoForUri(shareInfoMap, currentPath) : undefined),
    [isShare, shareInfoMap, currentPath],
  );

  useEffect(() => {
    if (!isShare || !shareId || loadedShare?.delivery) {
      return;
    }
    if (fetched && fetched.shareId === shareId) {
      return;
    }
    let cancelled = false;
    let password: string | undefined;
    try {
      password = new CrUri(currentPath!).password();
    } catch {
      password = undefined;
    }
    dispatch(sendGetPublicShareDelivery(shareId, password))
      .then((res) => {
        if (!cancelled && res && res.unlocked) {
          setFetched({
            shareId,
            delivery: {
              delivery_mode: res.delivery_mode,
              watermark_enabled: res.watermark_enabled,
              rendered_watermark: res.rendered_watermark,
              burn_after_reading: res.burn_after_reading,
              allow_review_comments: res.allow_review_comments,
              allow_picks: res.allow_picks,
            },
          });
        }
      })
      .catch(() => {
        // Ignore gracefully; normal share errors are surfaced by Explorer.
      });
    return () => {
      cancelled = true;
    };
  }, [dispatch, isShare, shareId, currentPath, loadedShare?.delivery, fetched]);

  const delivery = loadedShare?.delivery ?? (fetched && fetched.shareId === shareId ? fetched.delivery : undefined);

  return {
    isShare,
    shareId,
    delivery,
  };
}
