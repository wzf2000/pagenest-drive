import {
  alpha,
  Box,
  Button,
  Chip,
  Container,
  Grid,
  IconButton,
  lighten,
  LinearProgress,
  Paper,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import { useSnackbar } from "notistack";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import { sendDeleteSpace, sendListSpaces, SpaceDTO } from "../../../api/extSpaces.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { confirmOperation } from "../../../redux/thunks/dialog.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { sizeToString } from "../../../util";
import Nothing from "../../Common/Nothing.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import Add from "../../Icons/Add.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Edit from "../../Icons/Edit.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import PeopleTeam from "../../Icons/PeopleTeam.tsx";
import PageContainer from "../PageContainer.tsx";
import PageHeader from "../PageHeader.tsx";
import SpaceDialog from "./SpaceDialog.tsx";
import { buildSpaceQuotaPercent, canManageSpace } from "./spaceLogic.ts";

const SpacesPage = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const navigate = useNavigate();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const { enqueueSnackbar } = useSnackbar();

  const [spaces, setSpaces] = useState<SpaceDTO[]>([]);
  const [loading, setLoading] = useState(true);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<SpaceDTO | null>(null);

  const loadSpaces = useCallback(async () => {
    setLoading(true);
    try {
      const list = await dispatch(sendListSpaces());
      setSpaces(list ?? []);
    } finally {
      setLoading(false);
    }
  }, [dispatch]);

  useEffect(() => {
    loadSpaces();
  }, [loadSpaces]);

  const handleOpenCreate = () => {
    setEditing(null);
    setDialogOpen(true);
  };

  const handleDelete = (e: React.MouseEvent, sp: SpaceDTO) => {
    e.stopPropagation();
    dispatch(confirmOperation(t("application:spaces.deleteConfirm", { name: sp.name }))).then(async () => {
      await dispatch(sendDeleteSpace(sp.id));
      enqueueSnackbar({
        message: t("application:spaces.deletedNotice"),
        variant: "success",
        action: DefaultCloseAction,
      });
      setSpaces((prev) => prev.filter((item) => item.id !== sp.id));
    });
  };

  return (
    <PageContainer>
      <Container maxWidth="lg">
        <PageHeader
          title={t("application:spaces.title")}
          loading={loading}
          onRefresh={loadSpaces}
          secondaryAction={
            <Button
              variant="contained"
              disableElevation
              size="small"
              startIcon={<Add fontSize="small" />}
              onClick={handleOpenCreate}
            >
              {t("application:spaces.createButton")}
            </Button>
          }
        />

        {loading && spaces.length === 0 ? (
          <Grid container spacing={2}>
            {[0, 1, 2].map((idx) => (
              <Grid item xs={12} sm={6} md={4} key={idx}>
                <Skeleton variant="rounded" height={172} />
              </Grid>
            ))}
          </Grid>
        ) : spaces.length === 0 ? (
          <Box sx={{ py: 6, textAlign: "center" }}>
            <Nothing size={0.8} top={24} primary={t("application:spaces.emptyTitle")} />
            <Typography variant="body2" color="text.secondary" sx={{ mt: 1, mb: 2.5 }}>
              {t("application:spaces.emptyDescription")}
            </Typography>
            <Button variant="contained" disableElevation startIcon={<Add />} onClick={handleOpenCreate}>
              {t("application:spaces.createButton")}
            </Button>
          </Box>
        ) : (
          <Grid container spacing={2}>
            {spaces.map((sp) => {
              const accent = sp.color || tokens.primary;
              const badgeColor = theme.palette.mode === "dark" ? lighten(accent, 0.42) : accent;
              const quotaPct = buildSpaceQuotaPercent(sp.used_bytes, sp.storage_quota);
              const isManager = canManageSpace(sp.role);
              return (
                <Grid item xs={12} sm={6} md={4} key={sp.id}>
                  <Paper
                    elevation={0}
                    onClick={() => navigate(`/spaces/${encodeURIComponent(sp.id)}`)}
                    sx={{
                      p: 2,
                      height: "100%",
                      display: "flex",
                      flexDirection: "column",
                      justifyContent: "space-between",
                      cursor: "pointer",
                      border: `1px solid ${tokens.border}`,
                      borderLeft: `4px solid ${accent}`,
                      bgcolor: tokens.surface,
                      borderRadius: "10px",
                      transition: "background-color 0.15s ease, border-color 0.15s ease",
                      "&:hover": {
                        bgcolor: tokens.sageHover,
                        borderColor: tokens.borderStrong,
                      },
                    }}
                  >
                    <Box>
                      <Stack direction="row" alignItems="flex-start" justifyContent="space-between" spacing={1}>
                        <Box sx={{ minWidth: 0 }}>
                          <Typography variant="subtitle1" fontWeight={600} noWrap>
                            {sp.name}
                          </Typography>
                          <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block" }}>
                            /{sp.slug}
                          </Typography>
                        </Box>
                        <Stack direction="row" spacing={0.5} flexShrink={0}>
                          <Chip
                            size="small"
                            label={t(`application:spaces.roles.${sp.role}`)}
                            sx={{
                              height: 22,
                              fontWeight: 500,
                              bgcolor: alpha(accent, theme.palette.mode === "dark" ? 0.24 : 0.12),
                              color: badgeColor,
                            }}
                          />
                          {sp.archived && (
                            <Chip
                              size="small"
                              label={t("application:spaces.archivedBadge")}
                              color="default"
                              sx={{ height: 22 }}
                            />
                          )}
                        </Stack>
                      </Stack>

                      <Typography
                        variant="body2"
                        color="text.secondary"
                        sx={{
                          mt: 1.25,
                          mb: 1.5,
                          minHeight: 40,
                          display: "-webkit-box",
                          WebkitLineClamp: 2,
                          WebkitBoxOrient: "vertical",
                          overflow: "hidden",
                        }}
                      >
                        {sp.description || t("application:spaces.noDescription")}
                      </Typography>
                    </Box>

                    <Box>
                      <Box sx={{ mb: 1 }}>
                        <Stack
                          direction="row"
                          justifyContent="space-between"
                          sx={{ mb: 0.5, fontVariantNumeric: "tabular-nums" }}
                        >
                          <Typography variant="caption" color="text.secondary">
                            {sizeToString(sp.used_bytes)}
                            {sp.storage_quota > 0
                              ? ` / ${sizeToString(sp.storage_quota)}`
                              : ` · ${t("application:spaces.unlimited")}`}
                          </Typography>
                          {sp.storage_quota > 0 && (
                            <Typography variant="caption" color="text.secondary">
                              {quotaPct}%
                            </Typography>
                          )}
                        </Stack>
                        {sp.storage_quota > 0 && (
                          <LinearProgress
                            variant="determinate"
                            value={quotaPct}
                            sx={{
                              height: 5,
                              borderRadius: 3,
                              bgcolor: tokens.surfaceSubtle,
                              "& .MuiLinearProgress-bar": { bgcolor: accent },
                            }}
                          />
                        )}
                      </Box>

                      <Stack
                        direction="row"
                        alignItems="center"
                        justifyContent="space-between"
                        sx={{ pt: 1, borderTop: `1px solid ${tokens.border}` }}
                      >
                        <Stack
                          direction="row"
                          spacing={1.5}
                          sx={{ fontVariantNumeric: "tabular-nums", color: "text.secondary" }}
                        >
                          <Stack direction="row" spacing={0.5} alignItems="center">
                            <PeopleTeam fontSize="small" />
                            <Typography variant="caption">{sp.member_count}</Typography>
                          </Stack>
                          <Stack direction="row" spacing={0.5} alignItems="center">
                            <FolderOutlined fontSize="small" />
                            <Typography variant="caption">{sp.file_count}</Typography>
                          </Stack>
                        </Stack>

                        {isManager && (
                          <Stack direction="row" spacing={0.25} onClick={(e) => e.stopPropagation()}>
                            <Tooltip title={t("application:spaces.editTitle")}>
                              <IconButton
                                size="small"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setEditing(sp);
                                  setDialogOpen(true);
                                }}
                              >
                                <Edit fontSize="small" />
                              </IconButton>
                            </Tooltip>
                            <Tooltip title={t("application:fileManager.delete")}>
                              <IconButton size="small" color="error" onClick={(e) => handleDelete(e, sp)}>
                                <DeleteOutlined fontSize="small" />
                              </IconButton>
                            </Tooltip>
                          </Stack>
                        )}
                      </Stack>
                    </Box>
                  </Paper>
                </Grid>
              );
            })}
          </Grid>
        )}
      </Container>

      <SpaceDialog
        open={dialogOpen}
        editing={editing}
        onClose={() => setDialogOpen(false)}
        onSaved={() => {
          setDialogOpen(false);
          loadSpaces();
        }}
      />
    </PageContainer>
  );
};

export default SpacesPage;
