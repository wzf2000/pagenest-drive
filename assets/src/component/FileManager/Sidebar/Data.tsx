import { Box, Divider, Link, Stack, Typography } from "@mui/material";
import { useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { EntityType, FileResponse } from "../../../api/explorer.ts";
import { setVersionControlDialog } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { downloadSingleFile } from "../../../redux/thunks/download.ts";
import { sizeToString } from "../../../util";
import { StyledTableContainerPaper } from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";

export interface DataProps {
  target: FileResponse;
}

export const EntityTypeText: Record<EntityType, string> = {
  [EntityType.thumbnail]: "application:fileManager.thumbnails",
  [EntityType.live_photo]: "application:fileManager.livePhoto",
  [EntityType.version]: "application:fileManager.version",
};

const Data = ({ target }: DataProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();

  const downloadEntity = useCallback(
    (entityId: string) => {
      dispatch(downloadSingleFile(target, entityId));
    },
    [target, dispatch],
  );

  const versionSizes = useMemo(() => {
    let size = 0;
    let notFound = true;
    target.extended_info?.entities?.forEach((entity) => {
      if (entity.type === EntityType.version) {
        size += entity.size;
        notFound = false;
      }
    });

    return notFound ? undefined : size;
  }, [target.extended_info?.entities]);

  if (!target.extended_info?.entities) {
    return null;
  }

  const nonVersionEntities = target.extended_info?.entities?.filter((e) => e.type != EntityType.version) ?? [];

  return (
    <>
      <Typography sx={{ pt: 1 }} color="textPrimary" fontWeight={500} variant={"subtitle1"}>
        {t("application:fileManager.data")}
      </Typography>
      <StyledTableContainerPaper sx={{ p: 0, overflow: "hidden" }}>
        <Stack divider={<Divider flexItem />}>
          {versionSizes != undefined && (
            <Box sx={{ px: 1.5, py: 1.1 }}>
              <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                <Stack direction="row" alignItems="baseline" spacing={1} sx={{ minWidth: 0 }}>
                  <Typography variant="body2" fontWeight={600} noWrap>
                    {t("fileManager.versionEntity")}
                  </Typography>
                  <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {sizeToString(versionSizes)}
                  </Typography>
                </Stack>
                <Link
                  href={"#"}
                  color="primary"
                  variant="caption"
                  onClick={(ev) => {
                    ev.preventDefault();
                    dispatch(setVersionControlDialog({ open: true, file: target }));
                  }}
                  underline={"hover"}
                  sx={{ fontWeight: 500, flexShrink: 0 }}
                >
                  {t("fileManager.manageVersions")}
                </Link>
              </Stack>
            </Box>
          )}
          {nonVersionEntities.map((e) => (
            <Box key={e.id} sx={{ px: 1.5, py: 1.1 }}>
              <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                <Stack direction="row" alignItems="baseline" spacing={1} sx={{ minWidth: 0 }}>
                  <Typography variant="body2" fontWeight={600} noWrap>
                    {t(EntityTypeText[e.type as EntityType])}
                  </Typography>
                  <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {sizeToString(e.size)}
                  </Typography>
                </Stack>
                <Link
                  href={"#"}
                  color="primary"
                  variant="caption"
                  underline={"hover"}
                  onClick={(ev) => {
                    ev.preventDefault();
                    downloadEntity(e.id);
                  }}
                  sx={{ fontWeight: 500, flexShrink: 0 }}
                >
                  {t("fileManager.download")}
                </Link>
              </Stack>
              <Stack
                direction="row"
                alignItems="center"
                spacing={0.75}
                flexWrap="wrap"
                sx={{ mt: 0.35, color: "text.secondary" }}
              >
                {e.storage_policy?.name && (
                  <Typography variant="caption" color="text.secondary" noWrap>
                    {e.storage_policy.name}
                  </Typography>
                )}
                {e.storage_policy?.name && (
                  <Typography variant="caption" color="text.disabled">
                    ·
                  </Typography>
                )}
                <TimeBadge variant={"caption"} datetime={e.created_at} />
              </Stack>
            </Box>
          ))}
        </Stack>
      </StyledTableContainerPaper>
    </>
  );
};

export default Data;
