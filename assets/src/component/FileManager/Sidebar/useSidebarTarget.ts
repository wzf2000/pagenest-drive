import { useCallback, useEffect, useRef, useState } from "react";
import { getFileInfo } from "../../../api/api.ts";
import { FileResponse } from "../../../api/explorer.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";

const INSPECTOR_FETCH_DEBOUNCE_MS = 120;

/**
 * Loads extended file metadata for the active Split Inspector target with
 * request-sequence guards so rapid keyboard navigation cannot apply stale results.
 */
export const useSidebarTarget = () => {
  const dispatch = useAppDispatch();
  const sidebarOpen = useAppSelector((state) => state.globalState.sidebarOpen);
  const sidebarTarget = useAppSelector((state) => state.globalState.sidebarTarget);

  // null: not active, undefined: resolving target, FileResponse: active
  const [target, setTarget] = useState<FileResponse | undefined | null>(undefined);
  const [extendedLoading, setExtendedLoading] = useState(false);
  const requestSeqRef = useRef(0);

  const fetchExtendedInfo = useCallback(
    (uri: string, seq: number) => {
      setExtendedLoading(true);
      dispatch(
        getFileInfo({
          uri,
          extended: true,
        }),
      )
        .then((res) => {
          if (requestSeqRef.current !== seq) {
            return;
          }
          setTarget((prev) => ({
            ...res,
            capability: res.capability ?? prev?.capability,
          }));
        })
        .catch(() => {
          // Keep optimistic target info if extended lookup fails transiently.
        })
        .finally(() => {
          if (requestSeqRef.current === seq) {
            setExtendedLoading(false);
          }
        });
    },
    [dispatch],
  );

  useEffect(() => {
    const seq = ++requestSeqRef.current;

    if (!sidebarOpen || !sidebarTarget) {
      setExtendedLoading(false);
      setTarget(null);
      return;
    }

    const targetPath = typeof sidebarTarget === "string" ? sidebarTarget : sidebarTarget.path;
    if (typeof sidebarTarget === "string") {
      setTarget(undefined);
    } else {
      setTarget(sidebarTarget);
    }

    const timer = window.setTimeout(() => {
      fetchExtendedInfo(targetPath, seq);
    }, INSPECTOR_FETCH_DEBOUNCE_MS);

    return () => {
      window.clearTimeout(timer);
      requestSeqRef.current += 1;
    };
  }, [sidebarOpen, sidebarTarget, fetchExtendedInfo]);

  return {
    target,
    setTarget,
    extendedLoading,
  };
};
