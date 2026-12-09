import { DialogContent, LinearProgress } from "@mui/material";
import { useSnackbar } from "notistack";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Share } from "../../../api/explorer.ts";
import { sendGetShareDelivery, sendUpdateShareDelivery, ShareDeliveryDTO } from "../../../api/extShareDelivery.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import ShareDeliveryFields, { defaultShareDeliveryConfig } from "./ShareDeliveryFields.tsx";

export interface ShareDeliveryDialogProps {
  share: Share | null;
  onClose: () => void;
  onSaved?: (shareId: string, updated: ShareDeliveryDTO) => void;
}

const ShareDeliveryDialog = ({ share, onClose, onSaved }: ShareDeliveryDialogProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const { enqueueSnackbar } = useSnackbar();

  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [config, setConfig] = useState<ShareDeliveryDTO>(defaultShareDeliveryConfig);

  useEffect(() => {
    if (!share) return;
    setLoading(true);
    setConfig(share.ext_delivery ?? defaultShareDeliveryConfig());
    dispatch(sendGetShareDelivery(share.id))
      .then((res) => {
        setConfig(res);
      })
      .finally(() => setLoading(false));
  }, [dispatch, share?.id]);

  const handleSave = async () => {
    if (!share) return;
    setSaving(true);
    try {
      const saved = await dispatch(sendUpdateShareDelivery(share.id, config));
      enqueueSnackbar({
        message: t("application:shareDelivery.savedNotice"),
        variant: "success",
        action: DefaultCloseAction,
      });
      onSaved?.(share.id, saved);
      onClose();
    } finally {
      setSaving(false);
    }
  };

  return (
    <DraggableDialog
      title={t("application:shareDelivery.dialogTitle", { name: share?.name ?? "" })}
      showActions
      showCancel
      loading={saving}
      onAccept={handleSave}
      dialogProps={{
        open: Boolean(share),
        onClose: () => !saving && onClose(),
        fullWidth: true,
        maxWidth: "xs",
      }}
    >
      {loading && <LinearProgress />}
      <DialogContent sx={{ pt: 1.5 }}>
        <ShareDeliveryFields value={config} onChange={setConfig} shareId={share?.id} disabled={loading || saving} />
      </DialogContent>
    </DraggableDialog>
  );
};

export default ShareDeliveryDialog;
