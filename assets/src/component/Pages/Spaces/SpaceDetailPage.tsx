import {
  Alert,
  alpha,
  Box,
  Breadcrumbs,
  Button,
  Chip,
  Container,
  DialogContent,
  Drawer,
  IconButton,
  lighten,
  LinearProgress,
  Link,
  Paper,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { useSnackbar } from "notistack";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate, useParams } from "react-router-dom";
import {
  buildSpaceDownloadUrl,
  sendAddSpaceMember,
  sendCreateSpaceFolder,
  sendDeleteSpaceFile,
  sendListSpaceFiles,
  sendListSpaceMembers,
  sendRemoveSpaceMember,
  sendRenameSpaceFile,
  sendUpdateSpaceMemberRole,
  sendUploadSpaceFile,
  SpaceBreadcrumb,
  SpaceDTO,
  SpaceFileDTO,
  SpaceMemberDTO,
  SpaceRole,
} from "../../../api/extSpaces.ts";
import { FileType } from "../../../api/explorer.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { confirmOperation } from "../../../redux/thunks/dialog.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { sizeToString } from "../../../util";
import Nothing from "../../Common/Nothing.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import { DenseSelect, FilledTextField } from "../../Common/StyledComponents.tsx";
import { RadiusFrame } from "../../Frame/RadiusFrame.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import { SquareMenuItem } from "../../FileManager/ContextMenu/ContextMenu.tsx";
import FileTypeIcon from "../../FileManager/Explorer/FileTypeIcon.tsx";
import { isImageFilename } from "../../FileManager/Dialogs/Share/shareDeliveryLogic.ts";
import Add from "../../Icons/Add.tsx";
import ArrowLeft from "../../Icons/ArrowLeft.tsx";
import CloudArrowIUp from "../../Icons/CloudArrowIUp.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Download from "../../Icons/Download.tsx";
import Edit from "../../Icons/Edit.tsx";
import Eye from "../../Icons/Eye.tsx";
import FolderAdd from "../../Icons/FolderOutlined.tsx";
import HistoryOutlined from "../../Icons/HistoryOutlined.tsx";
import PeopleTeam from "../../Icons/PeopleTeam.tsx";
import PageContainer from "../PageContainer.tsx";
import SpaceActivityPanel from "./SpaceActivityPanel.tsx";
import SpaceDialog from "./SpaceDialog.tsx";
import {
  buildSpaceQuotaPercent,
  canEditSpaceFiles,
  canManageSpace,
  canRemoveOrDemoteSpaceMember,
} from "./spaceLogic.ts";

const TEXT_PREVIEW_EXTS = new Set(["txt", "md", "markdown", "json", "yaml", "yml", "csv", "log", "xml", "html", "css", "js", "ts", "go"]);

function hasTextPreview(name: string): boolean {
  const idx = name.lastIndexOf(".");
  if (idx < 0) return false;
  return TEXT_PREVIEW_EXTS.has(name.slice(idx + 1).toLowerCase());
}

const SpaceDetailPage = () => {
  const { id } = useParams<{ id: string }>();
  const { t } = useTranslation();
  const navigate = useNavigate();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isCompact = useMediaQuery(theme.breakpoints.down("md"));
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const { enqueueSnackbar } = useSnackbar();

  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const [space, setSpace] = useState<SpaceDTO | null>(null);
  const [currentPath, setCurrentPath] = useState("/");
  const [breadcrumbs, setBreadcrumbs] = useState<SpaceBreadcrumb[]>([]);
  const [items, setItems] = useState<SpaceFileDTO[]>([]);
  const [members, setMembers] = useState<SpaceMemberDTO[]>([]);
  const [loading, setLoading] = useState(true);
  const [membersOpen, setMembersOpen] = useState(false);
  const [activityOpen, setActivityOpen] = useState(false);
  const [activityRefreshKey, setActivityRefreshKey] = useState(0);

  const [uploading, setUploading] = useState(false);
  const [uploadPct, setUploadPct] = useState(0);
  const [dragActive, setDragActive] = useState(false);

  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [newFolderName, setNewFolderName] = useState("");
  const [folderSaving, setFolderSaving] = useState(false);

  const [renamingItem, setRenamingItem] = useState<SpaceFileDTO | null>(null);
  const [renameValue, setRenameValue] = useState("");
  const [renameSaving, setRenameSaving] = useState(false);

  const [editSpaceOpen, setEditSpaceOpen] = useState(false);

  // Members management draft
  const [inviteEmail, setInviteEmail] = useState("");
  const [inviteRole, setInviteRole] = useState<SpaceRole>("editor");
  const [inviting, setInviting] = useState(false);

  // Inline preview modal state
  const [previewItem, setPreviewItem] = useState<SpaceFileDTO | null>(null);
  const [previewText, setPreviewText] = useState<string | null>(null);

  const loadDirectory = useCallback(
    async (targetPath: string) => {
      if (!id) return;
      setLoading(true);
      try {
        const res = await dispatch(sendListSpaceFiles(id, targetPath));
        setSpace(res.space);
        setCurrentPath(res.path || "/");
        setBreadcrumbs(res.breadcrumbs ?? []);
        setItems(res.items ?? []);
      } finally {
        setLoading(false);
      }
    },
    [dispatch, id],
  );

  const loadMembers = useCallback(async () => {
    if (!id) return;
    try {
      const list = await dispatch(sendListSpaceMembers(id));
      setMembers(list ?? []);
    } catch {
      // Errors surfaced via request interceptor.
    }
  }, [dispatch, id]);

  useEffect(() => {
    loadDirectory("/");
    loadMembers();
  }, [loadDirectory, loadMembers]);

  const canWrite = canEditSpaceFiles(space?.role, space?.archived);
  const isManager = canManageSpace(space?.role);

  const handleUploadFiles = async (fileList: FileList | File[]) => {
    if (!id || !canWrite || fileList.length === 0) return;
    setUploading(true);
    setUploadPct(0);
    const filesArr = Array.from(fileList);
    try {
      for (let i = 0; i < filesArr.length; i++) {
        const f = filesArr[i];
        await dispatch(
          sendUploadSpaceFile(id, currentPath, f, (loaded, total) => {
            if (total && total > 0) {
              const filePct = loaded / total;
              setUploadPct(Math.round(((i + filePct) / filesArr.length) * 100));
            }
          }),
        );
      }
      enqueueSnackbar({
        message: t("application:spaces.uploadSuccess", { count: filesArr.length }),
        variant: "success",
        action: DefaultCloseAction,
      });
      await loadDirectory(currentPath);
      setActivityRefreshKey((k) => k + 1);
    } finally {
      setUploading(false);
      setUploadPct(0);
      if (fileInputRef.current) {
        fileInputRef.current.value = "";
      }
    }
  };

  const handleCreateFolder = async () => {
    if (!id || !newFolderName.trim()) return;
    setFolderSaving(true);
    try {
      await dispatch(sendCreateSpaceFolder(id, currentPath, newFolderName.trim()));
      setNewFolderOpen(false);
      setNewFolderName("");
      await loadDirectory(currentPath);
      setActivityRefreshKey((k) => k + 1);
    } finally {
      setFolderSaving(false);
    }
  };

  const handleRename = async () => {
    if (!id || !renamingItem || !renameValue.trim()) return;
    setRenameSaving(true);
    try {
      await dispatch(sendRenameSpaceFile(id, renamingItem.id, renameValue.trim()));
      setRenamingItem(null);
      await loadDirectory(currentPath);
      setActivityRefreshKey((k) => k + 1);
    } finally {
      setRenameSaving(false);
    }
  };

  const handleDeleteItem = (item: SpaceFileDTO) => {
    if (!id) return;
    dispatch(confirmOperation(t("application:spaces.deleteFileConfirm", { name: item.name }))).then(async () => {
      await dispatch(sendDeleteSpaceFile(id, item.id));
      await loadDirectory(currentPath);
      setActivityRefreshKey((k) => k + 1);
    });
  };

  const handlePreview = async (item: SpaceFileDTO) => {
    if (!id || item.type === "folder") return;
    if (isImageFilename(item.name)) {
      setPreviewText(null);
      setPreviewItem(item);
      return;
    }
    if (hasTextPreview(item.name)) {
      const res = await fetch(buildSpaceDownloadUrl(id, item.id, true), { credentials: "same-origin" });
      if (res.ok) {
        const text = await res.text();
        setPreviewText(text.slice(0, 200_000));
        setPreviewItem(item);
        return;
      }
    }
    window.open(buildSpaceDownloadUrl(id, item.id, true), "_blank", "noopener,noreferrer");
  };

  const handleAddMember = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!id || !inviteEmail.trim()) return;
    setInviting(true);
    try {
      await dispatch(sendAddSpaceMember(id, inviteEmail.trim(), inviteRole));
      setInviteEmail("");
      await Promise.all([loadMembers(), loadDirectory(currentPath)]);
      setActivityRefreshKey((k) => k + 1);
      enqueueSnackbar({
        message: t("application:spaces.memberAdded"),
        variant: "success",
        action: DefaultCloseAction,
      });
    } finally {
      setInviting(false);
    }
  };

  const handleChangeMemberRole = async (member: SpaceMemberDTO, nextRole: SpaceRole) => {
    if (!id || nextRole === member.role) return;
    await dispatch(sendUpdateSpaceMemberRole(id, member.user_id, nextRole));
    await Promise.all([loadMembers(), loadDirectory(currentPath)]);
    setActivityRefreshKey((k) => k + 1);
  };

  const handleRemoveMember = async (member: SpaceMemberDTO) => {
    if (!id) return;
    await dispatch(sendRemoveSpaceMember(id, member.user_id));
    await Promise.all([loadMembers(), loadDirectory(currentPath)]);
  };

  const membersPanel = (
    <Box sx={{ p: 2, width: isCompact ? 320 : 340, height: "100%", display: "flex", flexDirection: "column" }}>
      <Typography variant="subtitle1" fontWeight={600} sx={{ mb: 1 }}>
        {t("application:spaces.membersTitle")}
      </Typography>
      {isManager && (
        <Box component="form" onSubmit={handleAddMember} sx={{ mb: 2 }}>
          <Stack spacing={1}>
            <FilledTextField
              size="small"
              label={t("application:spaces.memberEmailPlaceholder")}
              value={inviteEmail}
              onChange={(e) => setInviteEmail(e.target.value)}
              type="email"
              required
              fullWidth
            />
            <Stack direction="row" spacing={1}>
              <DenseSelect
                value={inviteRole}
                onChange={(e) => setInviteRole(e.target.value as SpaceRole)}
                size="small"
                sx={{ minWidth: 112 }}
              >
                <SquareMenuItem value="viewer">{t("application:spaces.roles.viewer")}</SquareMenuItem>
                <SquareMenuItem value="editor">{t("application:spaces.roles.editor")}</SquareMenuItem>
                <SquareMenuItem value="manager">{t("application:spaces.roles.manager")}</SquareMenuItem>
              </DenseSelect>
              <Button
                type="submit"
                variant="contained"
                disableElevation
                size="small"
                disabled={inviting || !inviteEmail.trim()}
                sx={{ flexGrow: 1 }}
              >
                {t("application:spaces.addMemberButton")}
              </Button>
            </Stack>
          </Stack>
        </Box>
      )}

      <Stack spacing={1} sx={{ overflowY: "auto", flexGrow: 1 }}>
        {members.map((m) => {
          const canDemote = canRemoveOrDemoteSpaceMember(members, m.user_id, "editor");
          const canRemove = canRemoveOrDemoteSpaceMember(members, m.user_id);
          return (
            <Paper
              key={m.user_id}
              elevation={0}
              sx={{
                p: 1.25,
                border: `1px solid ${tokens.border}`,
                borderRadius: "8px",
                bgcolor: tokens.surface,
              }}
            >
              <Stack direction="row" justifyContent="space-between" alignItems="center" spacing={1}>
                <Box sx={{ minWidth: 0 }}>
                  <Typography variant="body2" fontWeight={600} noWrap>
                    {m.nick || m.email}
                  </Typography>
                  <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block" }}>
                    {m.email}
                  </Typography>
                </Box>
                {isManager ? (
                  <Stack direction="row" spacing={0.5} alignItems="center" flexShrink={0}>
                    <DenseSelect
                      size="small"
                      value={m.role}
                      onChange={(e) => handleChangeMemberRole(m, e.target.value as SpaceRole)}
                    >
                      <SquareMenuItem value="viewer" disabled={m.role === "manager" && !canDemote}>
                        {t("application:spaces.roles.viewer")}
                      </SquareMenuItem>
                      <SquareMenuItem value="editor" disabled={m.role === "manager" && !canDemote}>
                        {t("application:spaces.roles.editor")}
                      </SquareMenuItem>
                      <SquareMenuItem value="manager">{t("application:spaces.roles.manager")}</SquareMenuItem>
                    </DenseSelect>
                    <Tooltip
                      title={
                        canRemove
                          ? t("application:spaces.removeMember")
                          : t("application:spaces.lastManagerProtected")
                      }
                    >
                      <span>
                        <IconButton
                          size="small"
                          color="error"
                          disabled={!canRemove}
                          onClick={() => handleRemoveMember(m)}
                        >
                          <DeleteOutlined fontSize="small" />
                        </IconButton>
                      </span>
                    </Tooltip>
                  </Stack>
                ) : (
                  <Chip size="small" label={t(`application:spaces.roles.${m.role}`)} sx={{ height: 22 }} />
                )}
              </Stack>
            </Paper>
          );
        })}
      </Stack>
    </Box>
  );

  const quotaPct = buildSpaceQuotaPercent(space?.used_bytes ?? 0, space?.storage_quota ?? 0);

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <Stack spacing={2}>
          <Paper
            elevation={0}
            sx={{
              p: 2,
              border: `1px solid ${tokens.border}`,
              borderRadius: "10px",
              bgcolor: tokens.surface,
            }}
          >
            <Stack
              direction={{ xs: "column", md: "row" }}
              spacing={1.5}
              alignItems={{ xs: "flex-start", md: "center" }}
              justifyContent="space-between"
            >
              <Stack direction="row" spacing={1.25} alignItems="center" sx={{ minWidth: 0 }}>
                <Tooltip title={t("application:spaces.backToList")}>
                  <IconButton size="small" onClick={() => navigate("/spaces")}>
                    <ArrowLeft fontSize="small" />
                  </IconButton>
                </Tooltip>
                <Box
                  sx={{
                    width: 12,
                    height: 28,
                    borderRadius: "4px",
                    bgcolor: space?.color || tokens.primary,
                    flexShrink: 0,
                  }}
                />
                <Box sx={{ minWidth: 0 }}>
                  <Stack direction="row" spacing={1} alignItems="center">
                    <Typography variant="h6" fontWeight={700} noWrap>
                      {space?.name ?? t("application:spaces.title")}
                    </Typography>
                    {space?.role && (
                      <Chip
                        size="small"
                        label={t(`application:spaces.roles.${space.role}`)}
                        sx={{
                          height: 22,
                          bgcolor: alpha(
                            space.color || tokens.primary,
                            theme.palette.mode === "dark" ? 0.24 : 0.14,
                          ),
                          color:
                            theme.palette.mode === "dark"
                              ? lighten(space.color || tokens.primary, 0.42)
                              : space.color || tokens.primary,
                          fontWeight: 600,
                        }}
                      />
                    )}
                    {space?.archived && <Chip size="small" label={t("application:spaces.archivedBadge")} />}
                  </Stack>
                  {space && (
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      sx={{ fontVariantNumeric: "tabular-nums" }}
                    >
                      {sizeToString(space.used_bytes)}
                      {space.storage_quota > 0 ? ` / ${sizeToString(space.storage_quota)} (${quotaPct}%)` : ""}
                      {` · ${t("application:spaces.fileCountLabel", { count: space.file_count })}`}
                    </Typography>
                  )}
                </Box>
              </Stack>

              <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                {canWrite && (
                  <>
                    <input
                      ref={fileInputRef}
                      type="file"
                      multiple
                      style={{ display: "none" }}
                      onChange={(e) => e.target.files && handleUploadFiles(e.target.files)}
                    />
                    <Button
                      variant="contained"
                      disableElevation
                      size="small"
                      disabled={uploading}
                      startIcon={<CloudArrowIUp fontSize="small" />}
                      onClick={() => fileInputRef.current?.click()}
                    >
                      {t("application:spaces.uploadButton")}
                    </Button>
                    <Button
                      variant="outlined"
                      size="small"
                      startIcon={<Add fontSize="small" />}
                      onClick={() => {
                        setNewFolderName("");
                        setNewFolderOpen(true);
                      }}
                    >
                      {t("application:spaces.newFolderButton")}
                    </Button>
                  </>
                )}
                <Button
                  variant={membersOpen ? "contained" : "outlined"}
                  disableElevation
                  size="small"
                  startIcon={<PeopleTeam fontSize="small" />}
                  onClick={() => {
                    setMembersOpen((prev) => {
                      const next = !prev;
                      if (next) setActivityOpen(false);
                      return next;
                    });
                  }}
                  sx={{ fontVariantNumeric: "tabular-nums" }}
                >
                  {t("application:spaces.membersButton", { count: members.length || space?.member_count || 0 })}
                </Button>
                <Button
                  variant={activityOpen ? "contained" : "outlined"}
                  disableElevation
                  size="small"
                  startIcon={<HistoryOutlined fontSize="small" />}
                  onClick={() => {
                    setActivityOpen((prev) => {
                      const next = !prev;
                      if (next) {
                        setMembersOpen(false);
                        setActivityRefreshKey((k) => k + 1);
                      }
                      return next;
                    });
                  }}
                >
                  {t("application:spaceActivities.button")}
                </Button>
                {isManager && (
                  <Button
                    variant="outlined"
                    size="small"
                    startIcon={<Edit fontSize="small" />}
                    onClick={() => setEditSpaceOpen(true)}
                  >
                    {t("application:spaces.settingsButton")}
                  </Button>
                )}
              </Stack>
            </Stack>
          </Paper>

          {space?.archived && (
            <Alert severity="info" variant="outlined">
              {t("application:spaces.archivedNotice")}
            </Alert>
          )}

          <Box sx={{ display: "flex", gap: 2, alignItems: "flex-start" }}>
            <RadiusFrame
              withBorder
              onDragOver={(e: React.DragEvent) => {
                if (!canWrite) return;
                e.preventDefault();
                setDragActive(true);
              }}
              onDragLeave={() => setDragActive(false)}
              onDrop={(e: React.DragEvent) => {
                e.preventDefault();
                setDragActive(false);
                if (canWrite && e.dataTransfer.files?.length > 0) {
                  handleUploadFiles(e.dataTransfer.files);
                }
              }}
              sx={{
                flexGrow: 1,
                minWidth: 0,
                bgcolor: tokens.surface,
                borderColor: dragActive ? tokens.primary : tokens.border,
                borderStyle: dragActive ? "dashed" : "solid",
              }}
            >
              <Box sx={{ px: 2, py: 1.25, borderBottom: `1px solid ${tokens.border}` }}>
                <Breadcrumbs separator="/">
                  {(breadcrumbs.length > 0 ? breadcrumbs : [{ name: space?.name || "/", path: "/" }]).map(
                    (bc, idx, arr) =>
                      idx === arr.length - 1 ? (
                        <Typography key={bc.path} variant="body2" fontWeight={600} color="text.primary">
                          {bc.name}
                        </Typography>
                      ) : (
                        <Link
                          key={bc.path}
                          component="button"
                          variant="body2"
                          underline="hover"
                          onClick={() => loadDirectory(bc.path)}
                        >
                          {bc.name}
                        </Link>
                      ),
                  )}
                </Breadcrumbs>
              </Box>

              {uploading && <LinearProgress variant="determinate" value={uploadPct} />}
              {loading && !uploading && <LinearProgress />}

              {items.length === 0 && !loading ? (
                <Box sx={{ py: 7, textAlign: "center" }}>
                  <Nothing size={0.75} top={12} primary={t("application:spaces.emptyFolder")} />
                  {canWrite && (
                    <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 1 }}>
                      {t("application:spaces.dropHint")}
                    </Typography>
                  )}
                </Box>
              ) : (
                <TableContainer>
                  <Table size="small">
                    <TableHead>
                      <TableRow>
                        <TableCell>{t("application:fileManager.name")}</TableCell>
                        <TableCell align="right" sx={{ display: { xs: "none", sm: "table-cell" } }}>
                          {t("application:fileManager.size")}
                        </TableCell>
                        <TableCell align="right" sx={{ display: { xs: "none", sm: "table-cell" } }}>
                          {t("application:fileManager.updatedAt")}
                        </TableCell>
                        <TableCell align="right">{t("application:spaces.actionsHeader")}</TableCell>
                      </TableRow>
                    </TableHead>
                    <TableBody>
                      {items.map((item) => {
                        const isFolder = item.type === "folder";
                        return (
                          <TableRow
                            key={item.id}
                            hover
                            onClick={() => (isFolder ? loadDirectory(item.path) : handlePreview(item))}
                            sx={{
                              cursor: "pointer",
                              "&:hover": { bgcolor: tokens.sageHover },
                            }}
                          >
                            <TableCell>
                              <Stack direction="row" spacing={1.25} alignItems="center">
                                {isFolder ? (
                                  <FolderAdd fontSize="small" color="action" />
                                ) : (
                                  <FileTypeIcon
                                    name={item.name}
                                    fileType={FileType.file}
                                    sx={{ fontSize: 20 }}
                                  />
                                )}
                                <Box sx={{ minWidth: 0 }}>
                                  <Typography variant="body2" fontWeight={isFolder ? 600 : 400} noWrap>
                                    {item.name}
                                  </Typography>
                                  <Typography
                                    variant="caption"
                                    color="text.secondary"
                                    sx={{ display: { xs: "block", sm: "none" }, fontVariantNumeric: "tabular-nums" }}
                                  >
                                    {!isFolder ? `${sizeToString(item.size)} · ` : ""}
                                    <TimeBadge variant="caption" datetime={item.updated_at} />
                                  </Typography>
                                </Box>
                              </Stack>
                            </TableCell>
                            <TableCell
                              align="right"
                              sx={{ display: { xs: "none", sm: "table-cell" }, fontVariantNumeric: "tabular-nums" }}
                            >
                              {isFolder ? "-" : sizeToString(item.size)}
                            </TableCell>
                            <TableCell
                              align="right"
                              sx={{ display: { xs: "none", sm: "table-cell" }, fontVariantNumeric: "tabular-nums" }}
                            >
                              <TimeBadge variant="body2" datetime={item.updated_at} />
                            </TableCell>
                            <TableCell align="right" onClick={(e) => e.stopPropagation()}>
                              <Stack direction="row" spacing={0.25} justifyContent="flex-end">
                                {!isFolder && (
                                  <>
                                    <Tooltip title={t("application:spaces.preview")}>
                                      <IconButton size="small" onClick={() => handlePreview(item)}>
                                        <Eye fontSize="small" />
                                      </IconButton>
                                    </Tooltip>
                                    <Tooltip title={t("application:fileManager.download")}>
                                      <IconButton
                                        size="small"
                                        component="a"
                                        href={buildSpaceDownloadUrl(id!, item.id, false)}
                                        download={item.name}
                                      >
                                        <Download fontSize="small" />
                                      </IconButton>
                                    </Tooltip>
                                  </>
                                )}
                                {canWrite && (
                                  <>
                                    <Tooltip title={t("application:fileManager.rename")}>
                                      <IconButton
                                        size="small"
                                        onClick={() => {
                                          setRenamingItem(item);
                                          setRenameValue(item.name);
                                        }}
                                      >
                                        <Edit fontSize="small" />
                                      </IconButton>
                                    </Tooltip>
                                    <Tooltip title={t("application:fileManager.delete")}>
                                      <IconButton size="small" color="error" onClick={() => handleDeleteItem(item)}>
                                        <DeleteOutlined fontSize="small" />
                                      </IconButton>
                                    </Tooltip>
                                  </>
                                )}
                              </Stack>
                            </TableCell>
                          </TableRow>
                        );
                      })}
                    </TableBody>
                  </Table>
                </TableContainer>
              )}
            </RadiusFrame>

            {membersOpen && !isCompact && (
              <Paper
                elevation={0}
                sx={{
                  border: `1px solid ${tokens.border}`,
                  borderRadius: "10px",
                  bgcolor: tokens.surface,
                  flexShrink: 0,
                  maxHeight: "75vh",
                  overflow: "hidden",
                }}
              >
                {membersPanel}
              </Paper>
            )}
            {activityOpen && !isCompact && id && (
              <Paper
                elevation={0}
                sx={{
                  border: `1px solid ${tokens.border}`,
                  borderRadius: "10px",
                  bgcolor: tokens.surface,
                  flexShrink: 0,
                  maxHeight: "75vh",
                  overflow: "hidden",
                }}
              >
                <SpaceActivityPanel spaceId={id} refreshKey={activityRefreshKey} />
              </Paper>
            )}
          </Box>
        </Stack>
      </Container>

      {isCompact && (
        <>
          <Drawer anchor="right" open={membersOpen} onClose={() => setMembersOpen(false)}>
            {membersPanel}
          </Drawer>
          <Drawer anchor="right" open={activityOpen} onClose={() => setActivityOpen(false)}>
            {id && <SpaceActivityPanel spaceId={id} refreshKey={activityRefreshKey} />}
          </Drawer>
        </>
      )}

      {/* New folder dialog */}
      <DraggableDialog
        title={t("application:spaces.newFolderButton")}
        showActions
        showCancel
        loading={folderSaving}
        onAccept={handleCreateFolder}
        dialogProps={{
          open: newFolderOpen,
          onClose: () => !folderSaving && setNewFolderOpen(false),
          fullWidth: true,
          maxWidth: "xs",
        }}
      >
        <DialogContent>
          <FilledTextField
            label={t("application:fileManager.name")}
            value={newFolderName}
            onChange={(e) => setNewFolderName(e.target.value)}
            autoFocus
            fullWidth
            sx={{ mt: 0.5 }}
          />
        </DialogContent>
      </DraggableDialog>

      {/* Rename dialog */}
      <DraggableDialog
        title={t("application:fileManager.rename")}
        showActions
        showCancel
        loading={renameSaving}
        onAccept={handleRename}
        dialogProps={{
          open: Boolean(renamingItem),
          onClose: () => !renameSaving && setRenamingItem(null),
          fullWidth: true,
          maxWidth: "xs",
        }}
      >
        <DialogContent>
          <FilledTextField
            label={t("application:fileManager.name")}
            value={renameValue}
            onChange={(e) => setRenameValue(e.target.value)}
            autoFocus
            fullWidth
            sx={{ mt: 0.5 }}
          />
        </DialogContent>
      </DraggableDialog>

      {/* Inline image / text preview dialog */}
      <DraggableDialog
        title={previewItem?.name || ""}
        showCancel
        cancelText="common:close"
        dialogProps={{
          open: Boolean(previewItem),
          onClose: () => setPreviewItem(null),
          fullWidth: true,
          maxWidth: "md",
        }}
      >
        <DialogContent>
          {previewItem && previewText === null && (
            <Box sx={{ textAlign: "center" }}>
              <Box
                component="img"
                src={buildSpaceDownloadUrl(id!, previewItem.id, true)}
                alt={previewItem.name}
                sx={{ maxWidth: "100%", maxHeight: "70vh", borderRadius: 1 }}
              />
            </Box>
          )}
          {previewText !== null && (
            <Box
              component="pre"
              sx={{
                p: 2,
                m: 0,
                maxHeight: "65vh",
                overflow: "auto",
                bgcolor: tokens.canvas,
                border: `1px solid ${tokens.border}`,
                borderRadius: "8px",
                fontSize: "0.875rem",
                whiteSpace: "pre-wrap",
                wordBreak: "break-word",
              }}
            >
              {previewText}
            </Box>
          )}
        </DialogContent>
      </DraggableDialog>

      <SpaceDialog
        open={editSpaceOpen}
        editing={space}
        onClose={() => setEditSpaceOpen(false)}
        onSaved={(updated) => {
          setSpace(updated);
          setEditSpaceOpen(false);
        }}
      />
    </PageContainer>
  );
};

export default SpaceDetailPage;
