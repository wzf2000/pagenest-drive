import {
  Box,
  Button,
  Chip,
  DialogContent,
  LinearProgress,
  Paper,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Typography,
  useTheme,
} from "@mui/material";
import { useSnackbar } from "notistack";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Share } from "../../../api/explorer.ts";
import {
  buildSharePicksExportUrl,
  sendGetSharePicksSummary,
  SharePicksSummaryResponse,
} from "../../../api/extCollaboration.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { copyToClipboard } from "../../../util";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import { buildPickFilenameList } from "../../FileManager/ShareDelivery/reviewLogic.ts";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import Download from "../../Icons/Download.tsx";

export interface SharePicksDialogProps {
  share: Share | null;
  onClose: () => void;
}

const SharePicksDialog = ({ share, onClose }: SharePicksDialogProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const { enqueueSnackbar } = useSnackbar();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const [loading, setLoading] = useState(false);
  const [summary, setSummary] = useState<SharePicksSummaryResponse | null>(null);

  useEffect(() => {
    if (!share) {
      setSummary(null);
      return;
    }
    setLoading(true);
    dispatch(sendGetSharePicksSummary(share.id))
      .then((res) => setSummary(res))
      .finally(() => setLoading(false));
  }, [dispatch, share?.id]);

  const handleCopyNames = () => {
    const text = buildPickFilenameList(summary?.items ?? []);
    if (!text) return;
    copyToClipboard(text);
    enqueueSnackbar({
      message: t("application:shareReview.copiedFilenames"),
      variant: "success",
      action: DefaultCloseAction,
    });
  };

  return (
    <DraggableDialog
      title={t("application:shareReview.picksDialogTitle", { name: share?.name ?? "" })}
      showCancel
      cancelText="common:close"
      dialogProps={{
        open: Boolean(share),
        onClose,
        fullWidth: true,
        maxWidth: "md",
      }}
    >
      <DialogContent>
        {loading && <LinearProgress sx={{ mb: 2 }} />}

        <Stack
          direction={{ xs: "column", sm: "row" }}
          spacing={1.5}
          alignItems={{ xs: "stretch", sm: "center" }}
          justifyContent="space-between"
          sx={{ mb: 2 }}
        >
          <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
            <Paper
              elevation={0}
              sx={{ px: 1.5, py: 0.75, borderRadius: "8px", border: `1px solid ${tokens.border}`, bgcolor: tokens.surfaceSubtle }}
            >
              <Typography variant="caption" color="text.secondary">
                {t("application:shareReview.totalPicks")}:{" "}
              </Typography>
              <Typography component="span" variant="body2" fontWeight={700} sx={{ fontVariantNumeric: "tabular-nums" }}>
                {summary?.total_picks ?? 0}
              </Typography>
            </Paper>
            <Paper
              elevation={0}
              sx={{ px: 1.5, py: 0.75, borderRadius: "8px", border: `1px solid ${tokens.border}`, bgcolor: tokens.surfaceSubtle }}
            >
              <Typography variant="caption" color="text.secondary">
                {t("application:shareReview.uniqueReviewers")}:{" "}
              </Typography>
              <Typography component="span" variant="body2" fontWeight={700} sx={{ fontVariantNumeric: "tabular-nums" }}>
                {summary?.unique_guests ?? 0}
              </Typography>
            </Paper>
          </Stack>

          {share && (
            <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
              <Button
                size="small"
                variant="outlined"
                startIcon={<CopyOutlined fontSize="small" />}
                disabled={!summary || summary.items.length === 0}
                onClick={handleCopyNames}
              >
                {t("application:shareReview.copyFilenames")}
              </Button>
              <Button
                size="small"
                variant="outlined"
                startIcon={<Download fontSize="small" />}
                component="a"
                href={buildSharePicksExportUrl(share.id, "txt")}
                download="share-picks.txt"
              >
                TXT
              </Button>
              <Button
                size="small"
                variant="contained"
                disableElevation
                startIcon={<Download fontSize="small" />}
                component="a"
                href={buildSharePicksExportUrl(share.id, "csv")}
                download="share-picks.csv"
              >
                CSV
              </Button>
            </Stack>
          )}
        </Stack>

        {!summary || summary.items.length === 0 ? (
          <Box sx={{ py: 5, textAlign: "center" }}>
            <Typography variant="body2" color="text.secondary">
              {t("application:shareReview.noClientPicks")}
            </Typography>
          </Box>
        ) : (
          <TableContainer
            component={Paper}
            elevation={0}
            sx={{ border: `1px solid ${tokens.border}`, borderRadius: "8px" }}
          >
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>{t("application:fileManager.name")}</TableCell>
                  <TableCell align="right">{t("application:shareReview.votesColumn")}</TableCell>
                  <TableCell>{t("application:shareReview.notesColumn")}</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {summary.items.map((item) => (
                  <TableRow key={item.file_id}>
                    <TableCell>
                      <Typography variant="body2" fontWeight={500}>
                        {item.file_name}
                      </Typography>
                    </TableCell>
                    <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                      <Chip size="small" color="primary" variant="outlined" label={item.pick_count} />
                    </TableCell>
                    <TableCell>
                      <Stack spacing={0.5}>
                        {item.voters.map((v, idx) => (
                          <Typography key={`${item.file_id}-${idx}`} variant="caption" color="text.secondary">
                            <strong>{v.guest_name}</strong>
                            {v.note ? `: ${v.note}` : ""}
                          </Typography>
                        ))}
                      </Stack>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </TableContainer>
        )}
      </DialogContent>
    </DraggableDialog>
  );
};

export default SharePicksDialog;
