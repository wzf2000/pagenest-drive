import { SearchOutlined } from "@mui/icons-material";
import {
  alpha,
  Box,
  debounce,
  Dialog,
  Divider,
  Grow,
  IconButton,
  InputBase,
  List,
  ListItem,
  ListItemButton,
  ListItemIcon,
  ListItemText,
  Stack,
  styled,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { TransitionProps } from "@mui/material/transitions";
import Fuse from "fuse.js";
import React, { forwardRef, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
// @ts-ignore
import Highlighter from "react-highlight-words";
import { Trans, useTranslation } from "react-i18next";
import { useLocation, useNavigate } from "react-router-dom";
import { FileResponse, FileType, Metadata } from "../../../api/explorer.ts";
import { GroupPermission } from "../../../api/user.ts";
import { defaultPath } from "../../../hooks/useNavigation.tsx";
import { ContextMenuTypes, Layouts } from "../../../redux/fileManagerSlice.ts";
import {
  closeSidebar,
  CreateNewDialogType,
  selectForUpload,
  setDarkMode,
  setSearchPopup,
  setSidebar,
  setUploadFromClipboardDialog,
} from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { createNew } from "../../../redux/thunks/file.ts";
import { navigateToPath, openAdvancedSearch, quickSearch, refreshFileList, setLayoutSetting } from "../../../redux/thunks/filemanager.ts";
import { openViewers } from "../../../redux/thunks/viewer.ts";
import SessionManager, { UserSettings } from "../../../session";
import { GroupBS } from "../../../session/utils.ts";
import { sizeToString } from "../../../util";
import CrUri, { Filesystem } from "../../../util/uri.ts";
import { PageVariant, PageVariantContext } from "../../Frame/NavBarFrame.tsx";
import { KeyIndicator } from "../../Frame/NavBar/SearchBar.tsx";
import ArrowSync from "../../Icons/ArrowSync.tsx";
import BookInformation from "../../Icons/BookInformation.tsx";
import Clipboard from "../../Icons/Clipboard.tsx";
import CloudDownloadOutlined from "../../Icons/CloudDownloadOutlined.tsx";
import CubeSync from "../../Icons/CubeSync.tsx";
import DarkTheme from "../../Icons/DarkTheme.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import FileAdd from "../../Icons/FileAdd.tsx";
import FolderAdd from "../../Icons/FolderAdd.tsx";
import FolderArrowUp from "../../Icons/FolderArrowUp.tsx";
import HomeOutlined from "../../Icons/HomeOutlined.tsx";
import Info from "../../Icons/Info.tsx";
import Options from "../../Icons/Options.tsx";
import PhoneLaptopOutlined from "../../Icons/PhoneLaptopOutlined.tsx";
import SettingsOutlined from "../../Icons/SettingsOutlined.tsx";
import ShareOutlined from "../../Icons/ShareOutlined.tsx";
import Upload from "../../Icons/Upload.tsx";
import WrenchSettings from "../../Icons/WrenchSettings.tsx";
import { SelectType } from "../../Uploader/core";
import { hasActiveBlockingOverlay } from "../../Uploader/clipboardPaste.ts";
import useActionDisplayOpt from "../ContextMenu/useActionDisplayOpt.ts";
import FileIcon from "../Explorer/FileIcon.tsx";
import FileBadge from "../FileBadge.tsx";
import { FileManagerIndex } from "../FileManager.tsx";
import {
  CommandActionDescriptor,
  filterCommandActions,
  formatPrimaryShortcut,
  isMacPlatform,
  nextActiveIndex,
  resolvePaletteShortcut,
} from "./commandPaletteLogic.ts";

export const GrowDialogTransition = forwardRef(function Transition(
  props: TransitionProps & {
    children: React.ReactElement<any, any>;
  },
  ref: React.Ref<unknown>,
) {
  return <Grow ref={ref} {...props} />;
});

const StyledCommandDialog = styled(Dialog)(({ theme }) => ({
  "& .MuiDialog-container": {
    alignItems: "flex-start",
    paddingTop: "10vh",
    [theme.breakpoints.down("sm")]: {
      paddingTop: "2vh",
    },
  },
  "& .MuiDialog-paper": {
    borderRadius: 12,
    border: `1px solid ${theme.palette.divider}`,
    boxShadow: theme.shadows[8],
    overflow: "hidden",
    backgroundImage: "none",
    maxHeight: "76vh",
    display: "flex",
    flexDirection: "column",
  },
  zIndex: theme.zIndex.modal + 1,
}));

const SectionLabel = styled(Typography)(({ theme }) => ({
  padding: theme.spacing(1.25, 2, 0.5),
  fontSize: "0.7rem",
  fontWeight: 600,
  letterSpacing: "0.06em",
  textTransform: "uppercase",
  color: theme.palette.text.secondary,
}));

const PaletteRowButton = styled(ListItemButton)<{ active?: number }>(({ theme, active }) => ({
  borderRadius: 8,
  margin: "1px 8px",
  padding: theme.spacing(0.75, 1.25),
  minHeight: 40,
  backgroundColor: active ? theme.palette.action.selected : "transparent",
  transition: theme.transitions.create(["background-color"], {
    duration: theme.transitions.duration.shortest,
  }),
  "&:hover": {
    backgroundColor: active ? theme.palette.action.selected : theme.palette.action.hover,
  },
}));

interface ExecutableCommand extends CommandActionDescriptor {
  icon: React.ReactNode;
  shortcut?: string;
  run: () => void;
}

type PaletteEntry =
  | { kind: "server-search"; key: string; base: string; run: () => void }
  | { kind: "advanced-search"; key: string; run: () => void }
  | { kind: "file"; key: string; file: FileResponse; run: () => void; openParent: () => void }
  | { kind: "command"; key: string; command: ExecutableCommand; run: () => void };

const CommandPalette = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const navigate = useNavigate();
  const location = useLocation();
  const theme = useTheme();
  const pageVariant = useContext(PageVariantContext);
  const prefersDarkMode = useMediaQuery("(prefers-color-scheme: dark)");

  const inputRef = useRef<HTMLInputElement>(null);
  const itemRefs = useRef<Record<string, HTMLElement | null>>({});

  const [keywords, setKeywords] = useState("");
  const [searchedKeyword, setSearchedKeyword] = useState("");
  const [treeSearchResults, setTreeSearchResults] = useState<FileResponse[]>([]);
  const [activeIndex, setActiveIndex] = useState(0);

  const open = useAppSelector((state) => !!state.globalState.searchPopupOpen);
  const globalState = useAppSelector((state) => state.globalState);
  const darkMode = useAppSelector((state) => state.globalState.darkMode);
  const sidebarOpen = useAppSelector((state) => !!state.globalState.sidebarOpen);
  const appPromotionEnabled = useAppSelector((state) => state.siteConfig.basic.config.app_promotion);

  const fmState = useAppSelector((state) => state.fileManager[FileManagerIndex.main]);
  const tree = fmState?.tree;
  const path = fmState?.path;
  const parent = fmState?.list?.parent;
  const singleFileView = fmState?.list?.single_file_view;
  const selectedMap = fmState?.selected;

  const isHomeRoute = location.pathname === "/home";
  const isDashboard = pageVariant === PageVariant.dashboard;

  const selectedTargets = useMemo(
    () => (selectedMap ? Object.values(selectedMap) : []),
    [selectedMap],
  );

  const emptyDisplayOpt = useActionDisplayOpt([], ContextMenuTypes.empty, parent, FileManagerIndex.main);

  const isMac = useMemo(
    () =>
      typeof navigator !== "undefined"
        ? isMacPlatform(navigator.platform, navigator.userAgent)
        : false,
    [],
  );

  const user = SessionManager.currentLoginOrNull();
  const isLogin = !!user;
  const isAdmin = useMemo(
    () => GroupBS(user?.user).enabled(GroupPermission.is_admin),
    [user?.user?.group?.permission],
  );
  const remoteDownloadEnabled = useMemo(
    () => GroupBS(user?.user).enabled(GroupPermission.remote_download),
    [user?.user?.group?.permission],
  );
  const connectEnabled = useMemo(
    () => GroupBS(user?.user).enabled(GroupPermission.webdav) || !!appPromotionEnabled,
    [user?.user?.group?.permission, appPromotionEnabled],
  );

  const effectiveDark = darkMode === undefined ? prefersDarkMode : darkMode;

  const onClose = useCallback(() => {
    dispatch(setSearchPopup(false));
    setKeywords("");
    setSearchedKeyword("");
    setTreeSearchResults([]);
    setActiveIndex(0);
  }, [dispatch]);

  // Global keyboard listener: Cmd/Ctrl+K (always toggles unless another modal/viewer is blocking)
  // and `/` when not typing in an input (active even when files are selected).
  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      const hasBlockingOverlay = hasActiveBlockingOverlay(
        {
          globalState,
          fileManagerMain: fmState,
        },
        { ignoreSearchPopup: true },
      );

      const action = resolvePaletteShortcut(e, {
        isOpen: open,
        hasBlockingOverlay,
        activeElement: document.activeElement,
      });

      if (!action) {
        return;
      }

      e.preventDefault();
      e.stopPropagation();

      if (action === "toggle") {
        if (open) {
          onClose();
        } else {
          dispatch(setSearchPopup(true));
        }
      } else if (action === "open") {
        dispatch(setSearchPopup(true));
      }
    };

    window.addEventListener("keydown", handleKeyDown, true);
    return () => {
      window.removeEventListener("keydown", handleKeyDown, true);
    };
  }, [open, globalState, fmState, dispatch, onClose]);

  // Focus input cleanly whenever palette opens
  useEffect(() => {
    if (open) {
      setActiveIndex(0);
      const timer = window.setTimeout(() => {
        inputRef.current?.focus();
      }, 20);
      return () => window.clearTimeout(timer);
    }
  }, [open]);

  // Fuse.js search across cached directory tree
  const searchTree = useMemo(
    () =>
      debounce((request: { input: string }, callback: (results?: FileResponse[]) => void) => {
        const items = tree ? Object.values(tree) : [];
        if (items.length === 0) {
          callback([]);
          return;
        }
        const fuse = new Fuse(items, {
          includeScore: true,
          threshold: 0.4,
          keys: ["file.name", "file.path"],
        });
        const query = request.input
          .split(" ")
          .filter((k) => k !== "")
          .join(" ");
        const result = fuse.search(query, { limit: 15 });
        const res: FileResponse[] = [];
        result.forEach((r) => {
          if (r.item.file) {
            res.push(r.item.file);
          }
        });
        callback(res);
      }, 160),
    [tree],
  );

  useEffect(() => {
    let active = true;
    const trimmed = keywords.trim();

    if (!open || trimmed.length === 0) {
      setTreeSearchResults([]);
      setSearchedKeyword("");
      return undefined;
    }

    searchTree({ input: trimmed }, (results?: FileResponse[]) => {
      if (active) {
        setTreeSearchResults(results ?? []);
        setSearchedKeyword(trimmed);
      }
    });

    return () => {
      active = false;
      searchTree.clear();
    };
  }, [open, keywords, searchTree]);

  const fullSearchOptions = useMemo(() => {
    const trimmed = keywords.trim();
    if (!open || !trimmed) {
      return [];
    }

    const res: string[] = [];
    if (isHomeRoute && path) {
      try {
        const current = new CrUri(path);
        if (!current.is_root()) {
          res.push(current.toString());
        }
        if (!singleFileView) {
          res.push(current.base());
        }
        if (isLogin && current.fs() !== Filesystem.my) {
          res.push(defaultPath);
        }
      } catch {
        if (isLogin) {
          res.push(defaultPath);
        }
      }
    } else if (isLogin) {
      res.push(defaultPath);
    }

    return Array.from(new Set(res));
  }, [open, keywords, isHomeRoute, path, singleFileView, isLogin]);

  const quickActions = useMemo<ExecutableCommand[]>(() => {
    const actions: ExecutableCommand[] = [];

    if (isHomeRoute && emptyDisplayOpt.showCreateFolder) {
      actions.push({
        id: "action-new-folder",
        group: "action",
        title: t("application:fileManager.newFolder"),
        subtitle: t("application:navbar.commandPaletteSectionActions"),
        keywords: ["new folder", "create folder", "mkdir", "新建文件夹", "创建目录"],
        icon: <FolderAdd fontSize="small" />,
        run: () => {
          onClose();
          dispatch(createNew(FileManagerIndex.main, CreateNewDialogType.folder));
        },
      });
    }

    if (isHomeRoute && emptyDisplayOpt.showCreateFile) {
      actions.push({
        id: "action-new-file",
        group: "action",
        title: t("application:fileManager.newFile"),
        subtitle: t("application:navbar.commandPaletteSectionActions"),
        keywords: ["new file", "create file", "touch", "新建文件", "创建文件"],
        icon: <FileAdd fontSize="small" />,
        run: () => {
          onClose();
          dispatch(createNew(FileManagerIndex.main, CreateNewDialogType.file));
        },
      });
    }

    if (isHomeRoute && emptyDisplayOpt.showUpload) {
      actions.push({
        id: "action-upload-file",
        group: "action",
        title: t("application:fileManager.uploadFile"),
        keywords: ["upload", "file", "上传文件"],
        icon: <Upload fontSize="small" />,
        run: () => {
          onClose();
          dispatch(selectForUpload({ type: SelectType.File }));
        },
      });
      actions.push({
        id: "action-upload-clipboard",
        group: "action",
        title: t("application:uploader.uploadFromClipboard"),
        keywords: ["paste", "clipboard", "upload", "剪贴板", "粘贴上传"],
        icon: <Clipboard fontSize="small" />,
        run: () => {
          onClose();
          dispatch(setUploadFromClipboardDialog(true));
        },
      });
    }

    const inspectorTarget = selectedTargets[0] ?? parent;
    if (isHomeRoute && (sidebarOpen || inspectorTarget)) {
      actions.push({
        id: "action-toggle-inspector",
        group: "action",
        title: t("application:navbar.commandPaletteToggleInspector"),
        keywords: ["inspector", "sidebar", "details", "info", "metadata", "详情", "侧边栏", "检查器"],
        icon: <Info fontSize="small" />,
        run: () => {
          onClose();
          if (sidebarOpen) {
            dispatch(closeSidebar());
          } else if (inspectorTarget) {
            dispatch(setSidebar({ open: true, target: inspectorTarget }));
          }
        },
      });
    }

    if (!isDashboard) {
      actions.push({
        id: "action-advanced-search",
        group: "action",
        title: t("application:navbar.advancedSearch"),
        keywords: ["advanced search", "filter", "tags", "高级搜索", "筛选"],
        icon: <Options fontSize="small" />,
        run: () => {
          const q = keywords.trim();
          onClose();
          dispatch(openAdvancedSearch(FileManagerIndex.main, q || undefined));
        },
      });
    }

    actions.push({
      id: "action-toggle-theme",
      group: "action",
      title: t("application:navbar.commandPaletteToggleTheme"),
      subtitle: effectiveDark ? t("application:navbar.toLightMode") : t("application:navbar.toDarkMode"),
      keywords: ["theme", "dark", "light", "mode", "外观", "深色", "浅色", "夜间模式", "主题"],
      icon: <DarkTheme fontSize="small" />,
      run: () => {
        const next = !effectiveDark;
        dispatch(setDarkMode(next));
        SessionManager.set(UserSettings.PreferredDarkMode, next);
        onClose();
      },
    });

    if (isHomeRoute) {
      actions.push({
        id: "action-bookshelf-view",
        group: "action",
        title: t("application:navbar.commandPaletteBookshelfView"),
        keywords: ["bookshelf", "reading", "library", "ebook", "书架", "文库", "阅读视图"],
        icon: <BookInformation fontSize="small" />,
        run: () => {
          onClose();
          dispatch(setLayoutSetting(FileManagerIndex.main, Layouts.bookshelf));
        },
      });
      actions.push({
        id: "action-refresh",
        group: "action",
        title: t("application:fileManager.refresh"),
        keywords: ["refresh", "reload", "刷新"],
        icon: <ArrowSync fontSize="small" />,
        run: () => {
          onClose();
          dispatch(refreshFileList(FileManagerIndex.main));
        },
      });
    }

    // Navigation commands
    actions.push({
      id: "nav-home",
      group: "navigation",
      title: t("application:navbar.myFiles"),
      subtitle: "/home",
      keywords: ["home", "files", "my files", "首页", "我的文件"],
      icon: <HomeOutlined fontSize="small" />,
      run: () => {
        onClose();
        navigate("/home");
      },
    });

    if (isLogin) {
      actions.push({
        id: "nav-shares",
        group: "navigation",
        title: t("application:navbar.myShare"),
        subtitle: "/shares",
        keywords: ["shares", "shared", "links", "我的分享", "分享"],
        icon: <ShareOutlined fontSize="small" />,
        run: () => {
          onClose();
          navigate("/shares");
        },
      });

      actions.push({
        id: "nav-file-requests",
        group: "navigation",
        title: t("application:navbar.fileRequests"),
        subtitle: "/file-requests",
        keywords: ["file", "request", "collect", "inbox", "收集箱", "收集链接"],
        icon: <FolderArrowUp fontSize="small" />,
        run: () => {
          onClose();
          navigate("/file-requests");
        },
      });

      actions.push({
        id: "nav-tasks",
        group: "navigation",
        title: t("application:navbar.taskQueue"),
        subtitle: "/tasks",
        keywords: ["tasks", "queue", "background", "后台任务", "任务队列"],
        icon: <CubeSync fontSize="small" />,
        run: () => {
          onClose();
          navigate("/tasks");
        },
      });

      if (remoteDownloadEnabled) {
        actions.push({
          id: "nav-downloads",
          group: "navigation",
          title: t("application:navbar.remoteDownload"),
          subtitle: "/downloads",
          keywords: ["downloads", "remote", "aria2", "离线下载"],
          icon: <CloudDownloadOutlined fontSize="small" />,
          run: () => {
            onClose();
            navigate("/downloads");
          },
        });
      }

      if (connectEnabled) {
        actions.push({
          id: "nav-connect",
          group: "navigation",
          title: t("application:navbar.connect"),
          subtitle: "/connect",
          keywords: ["connect", "webdav", "mount", "devices", "连接", "挂载"],
          icon: <PhoneLaptopOutlined fontSize="small" />,
          run: () => {
            onClose();
            navigate("/connect");
          },
        });
      }

      actions.push({
        id: "nav-settings",
        group: "navigation",
        title: t("application:navbar.setting"),
        subtitle: "/settings",
        keywords: ["settings", "preferences", "account", "profile", "设置", "偏好"],
        icon: <SettingsOutlined fontSize="small" />,
        run: () => {
          onClose();
          navigate("/settings");
        },
      });

      if (isAdmin) {
        actions.push({
          id: "nav-admin",
          group: "navigation",
          title: t("application:navbar.dashboard"),
          subtitle: "/admin/home",
          keywords: ["admin", "dashboard", "console", "管理面板", "后台", "管理"],
          icon: <WrenchSettings fontSize="small" />,
          run: () => {
            onClose();
            navigate("/admin/home");
          },
        });
      }
    }

    return actions;
  }, [
    isHomeRoute,
    isDashboard,
    isLogin,
    isAdmin,
    remoteDownloadEnabled,
    connectEnabled,
    emptyDisplayOpt.showCreateFolder,
    emptyDisplayOpt.showCreateFile,
    emptyDisplayOpt.showUpload,
    selectedTargets,
    parent,
    sidebarOpen,
    effectiveDark,
    keywords,
    t,
    dispatch,
    navigate,
    onClose,
  ]);

  const filteredCommands = useMemo(
    () => filterCommandActions(quickActions, keywords),
    [quickActions, keywords],
  );

  const actionCommands = useMemo(
    () => filteredCommands.filter((c) => c.group === "action"),
    [filteredCommands],
  );
  const navCommands = useMemo(
    () => filteredCommands.filter((c) => c.group === "navigation"),
    [filteredCommands],
  );

  const openFileItem = useCallback(
    (file: FileResponse) => {
      onClose();
      if (file.type === FileType.folder) {
        dispatch(navigateToPath(FileManagerIndex.main, file.path));
      } else {
        dispatch(openViewers(FileManagerIndex.main, file));
      }
    },
    [dispatch, onClose],
  );

  const openFileParent = useCallback(
    (file: FileResponse) => {
      onClose();
      try {
        const parentUri = new CrUri(file.path).parent().toString();
        dispatch(navigateToPath(FileManagerIndex.main, parentUri));
      } catch {
        dispatch(navigateToPath(FileManagerIndex.main, defaultPath));
      }
    },
    [dispatch, onClose],
  );

  // Build unified flat list of keyboard-selectable entries
  const flatEntries = useMemo<PaletteEntry[]>(() => {
    const entries: PaletteEntry[] = [];
    const trimmed = keywords.trim();

    if (trimmed) {
      fullSearchOptions.forEach((base) => {
        entries.push({
          kind: "server-search",
          key: `server-search:${base}`,
          base,
          run: () => {
            dispatch(quickSearch(FileManagerIndex.main, base, trimmed));
            onClose();
          },
        });
      });

      if (!isDashboard) {
        entries.push({
          kind: "advanced-search",
          key: "advanced-search",
          run: () => {
            dispatch(openAdvancedSearch(FileManagerIndex.main, trimmed));
            onClose();
          },
        });
      }

      treeSearchResults.forEach((file) => {
        entries.push({
          kind: "file",
          key: `file:${file.path}`,
          file,
          run: () => openFileItem(file),
          openParent: () => openFileParent(file),
        });
      });
    }

    actionCommands.forEach((command) => {
      entries.push({
        kind: "command",
        key: command.id,
        command,
        run: command.run,
      });
    });

    navCommands.forEach((command) => {
      entries.push({
        kind: "command",
        key: command.id,
        command,
        run: command.run,
      });
    });

    return entries;
  }, [
    keywords,
    fullSearchOptions,
    isDashboard,
    treeSearchResults,
    actionCommands,
    navCommands,
    dispatch,
    onClose,
    openFileItem,
    openFileParent,
  ]);

  useEffect(() => {
    setActiveIndex(flatEntries.length > 0 ? 0 : -1);
  }, [keywords, flatEntries.length]);

  useEffect(() => {
    if (activeIndex < 0 || activeIndex >= flatEntries.length) {
      return;
    }
    const activeKey = flatEntries[activeIndex]?.key;
    if (activeKey && itemRefs.current[activeKey]) {
      itemRefs.current[activeKey]?.scrollIntoView({ block: "nearest" });
    }
  }, [activeIndex, flatEntries]);

  const handleInputKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.key === "ArrowDown") {
        e.preventDefault();
        setActiveIndex((prev) => nextActiveIndex(prev, 1, flatEntries.length));
      } else if (e.key === "ArrowUp") {
        e.preventDefault();
        setActiveIndex((prev) => nextActiveIndex(prev, -1, flatEntries.length));
      } else if (e.key === "Enter") {
        e.preventDefault();
        e.stopPropagation();
        const entry = flatEntries[activeIndex];
        if (entry) {
          entry.run();
        } else if (keywords.trim() && fullSearchOptions.length > 0) {
          dispatch(quickSearch(FileManagerIndex.main, fullSearchOptions[0], keywords.trim()));
          onClose();
        }
      }
    },
    [flatEntries, activeIndex, keywords, fullSearchOptions, dispatch, onClose],
  );

  const getFileSubtitle = useCallback(
    (file: FileResponse) => {
      if (file.metadata?.[Metadata.share_redirect]) {
        return t("application:fileManager.symbolicFile");
      }
      if (file.type === FileType.folder) {
        return t("application:fileManager.folder");
      }
      return sizeToString(file.size);
    },
    [t],
  );

  const indexMap = useMemo(() => {
    const map: Record<string, number> = {};
    flatEntries.forEach((entry, idx) => {
      map[entry.key] = idx;
    });
    return map;
  }, [flatEntries]);

  const trimmedKeywords = keywords.trim();
  const hasSearchSection = Boolean(trimmedKeywords) && (fullSearchOptions.length > 0 || !isDashboard);
  const hasFileSection = Boolean(trimmedKeywords) && treeSearchResults.length > 0;

  return (
    <StyledCommandDialog
      TransitionComponent={GrowDialogTransition}
      fullWidth
      maxWidth="sm"
      open={open}
      onClose={onClose}
      PaperProps={
        {
          "data-pagenest-command-palette": "true",
        } as any
      }
      aria-label={t("application:navbar.commandPaletteTrigger")}
    >
      {/* Search / Command Input Header */}
      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          px: 2,
          py: 1.25,
          gap: 1.25,
        }}
      >
        <SearchOutlined
          sx={{
            color: "primary.main",
            fontSize: 22,
            flexShrink: 0,
          }}
        />
        <InputBase
          inputRef={inputRef}
          fullWidth
          autoFocus
          value={keywords}
          onChange={(e) => setKeywords(e.target.value)}
          onKeyDown={handleInputKeyDown}
          placeholder={t("application:navbar.commandPalettePlaceholder")}
          sx={{
            fontSize: "0.95rem",
            "& input::placeholder": {
              color: "text.secondary",
              opacity: 0.8,
            },
          }}
        />
        {keywords && (
          <IconButton size="small" onClick={() => setKeywords("")} aria-label="clear">
            <Dismiss sx={{ fontSize: 16 }} />
          </IconButton>
        )}
        {!isDashboard && (
          <Tooltip title={t("application:navbar.advancedSearch")}>
            <IconButton
              size="small"
              onClick={() => {
                dispatch(openAdvancedSearch(FileManagerIndex.main, trimmedKeywords || undefined));
                onClose();
              }}
            >
              <Options fontSize="small" />
            </IconButton>
          </Tooltip>
        )}
        <KeyIndicator
          sx={{
            fontSize: "0.7rem",
            color: "text.secondary",
            flexShrink: 0,
            display: { xs: "none", sm: "inline-flex" },
          }}
        >
          ESC
        </KeyIndicator>
      </Box>

      <Divider />

      {/* Scrollable Results List */}
      <Box
        sx={{
          overflowY: "auto",
          flexGrow: 1,
          pb: 1,
        }}
      >
        {hasSearchSection && (
          <>
            <SectionLabel>{t("application:navbar.searchFilesTitle")}</SectionLabel>
            <List dense disablePadding>
              {fullSearchOptions.map((base) => {
                const key = `server-search:${base}`;
                const idx = indexMap[key];
                const isActive = activeIndex === idx;
                return (
                  <ListItem key={key} disablePadding>
                    <PaletteRowButton
                      ref={(node) => {
                        itemRefs.current[key] = node;
                      }}
                      active={isActive ? 1 : 0}
                      onMouseEnter={() => setActiveIndex(idx)}
                      onClick={() => {
                        dispatch(quickSearch(FileManagerIndex.main, base, trimmedKeywords));
                        onClose();
                      }}
                    >
                      <ListItemIcon sx={{ minWidth: 34, color: "primary.main" }}>
                        <SearchOutlined fontSize="small" />
                      </ListItemIcon>
                      <ListItemText
                        primary={
                          <Trans
                            ns="application"
                            i18nKey="navbar.searchIn"
                            values={{ keywords: trimmedKeywords }}
                            components={[<Box component="span" sx={{ fontWeight: 600 }} />]}
                          />
                        }
                        slotProps={{ primary: { variant: "body2", noWrap: true } }}
                      />
                      <FileBadge
                        variant="outlined"
                        sx={{ px: 1, ml: 1, flexShrink: 0 }}
                        simplifiedFile={{ path: base, type: FileType.folder }}
                      />
                    </PaletteRowButton>
                  </ListItem>
                );
              })}

              {!isDashboard && (
                <ListItem disablePadding>
                  <PaletteRowButton
                    ref={(node) => {
                      itemRefs.current["advanced-search"] = node;
                    }}
                    active={activeIndex === indexMap["advanced-search"] ? 1 : 0}
                    onMouseEnter={() => setActiveIndex(indexMap["advanced-search"])}
                    onClick={() => {
                      dispatch(openAdvancedSearch(FileManagerIndex.main, trimmedKeywords));
                      onClose();
                    }}
                  >
                    <ListItemIcon sx={{ minWidth: 34, color: "text.secondary" }}>
                      <Options fontSize="small" />
                    </ListItemIcon>
                    <ListItemText
                      primary={t("application:navbar.advancedSearch")}
                      slotProps={{ primary: { variant: "body2" } }}
                    />
                  </PaletteRowButton>
                </ListItem>
              )}
            </List>
          </>
        )}

        {hasFileSection && (
          <>
            {hasSearchSection && <Divider sx={{ my: 0.5 }} />}
            <SectionLabel>{t("application:navbar.commandPaletteSectionFiles")}</SectionLabel>
            <List dense disablePadding>
              {treeSearchResults.map((file) => {
                const key = `file:${file.path}`;
                const idx = indexMap[key];
                const isActive = activeIndex === idx;
                let parentPath = defaultPath;
                try {
                  parentPath = new CrUri(file.path).parent().toString();
                } catch {
                  parentPath = defaultPath;
                }
                return (
                  <ListItem key={key} disablePadding>
                    <PaletteRowButton
                      ref={(node) => {
                        itemRefs.current[key] = node;
                      }}
                      active={isActive ? 1 : 0}
                      onMouseEnter={() => setActiveIndex(idx)}
                      onClick={() => openFileItem(file)}
                    >
                      <ListItemIcon sx={{ minWidth: 36 }}>
                        <FileIcon
                          variant="default"
                          file={file}
                          sx={{ p: 0 }}
                          iconProps={{
                            sx: {
                              fontSize: "20px",
                              height: "24px",
                              width: "24px",
                            },
                          }}
                        />
                      </ListItemIcon>
                      <ListItemText
                        primary={
                          <Highlighter
                            highlightClassName="highlight-marker"
                            searchWords={searchedKeyword.split(" ").filter(Boolean)}
                            autoEscape
                            textToHighlight={file.name}
                          />
                        }
                        secondary={getFileSubtitle(file)}
                        slotProps={{
                          primary: { variant: "body2", noWrap: true },
                          secondary: { variant: "caption", noWrap: true },
                        }}
                      />
                      <Tooltip title={t("application:navbar.openParentFolder")}>
                        <Box
                          onClick={(e) => {
                            e.stopPropagation();
                            openFileParent(file);
                          }}
                          sx={{ ml: 1, flexShrink: 0 }}
                        >
                          <FileBadge
                            clickable
                            variant="outlined"
                            sx={{ px: 1 }}
                            simplifiedFile={{ path: parentPath, type: FileType.folder }}
                          />
                        </Box>
                      </Tooltip>
                    </PaletteRowButton>
                  </ListItem>
                );
              })}
            </List>
          </>
        )}

        {actionCommands.length > 0 && (
          <>
            {(hasSearchSection || hasFileSection) && <Divider sx={{ my: 0.5 }} />}
            <SectionLabel>{t("application:navbar.commandPaletteSectionActions")}</SectionLabel>
            <List dense disablePadding>
              {actionCommands.map((cmd) => {
                const idx = indexMap[cmd.id];
                const isActive = activeIndex === idx;
                return (
                  <ListItem key={cmd.id} disablePadding>
                    <PaletteRowButton
                      ref={(node) => {
                        itemRefs.current[cmd.id] = node;
                      }}
                      active={isActive ? 1 : 0}
                      onMouseEnter={() => setActiveIndex(idx)}
                      onClick={cmd.run}
                    >
                      <ListItemIcon
                        sx={{
                          minWidth: 34,
                          color: isActive ? "primary.main" : "text.secondary",
                        }}
                      >
                        {cmd.icon}
                      </ListItemIcon>
                      <ListItemText
                        primary={cmd.title}
                        slotProps={{ primary: { variant: "body2", noWrap: true } }}
                      />
                      {cmd.subtitle && (
                        <Typography
                          variant="caption"
                          color="text.secondary"
                          sx={{ ml: 1, flexShrink: 0 }}
                        >
                          {cmd.subtitle}
                        </Typography>
                      )}
                    </PaletteRowButton>
                  </ListItem>
                );
              })}
            </List>
          </>
        )}

        {navCommands.length > 0 && (
          <>
            {(hasSearchSection || hasFileSection || actionCommands.length > 0) && <Divider sx={{ my: 0.5 }} />}
            <SectionLabel>{t("application:navbar.commandPaletteSectionNavigation")}</SectionLabel>
            <List dense disablePadding>
              {navCommands.map((cmd) => {
                const idx = indexMap[cmd.id];
                const isActive = activeIndex === idx;
                return (
                  <ListItem key={cmd.id} disablePadding>
                    <PaletteRowButton
                      ref={(node) => {
                        itemRefs.current[cmd.id] = node;
                      }}
                      active={isActive ? 1 : 0}
                      onMouseEnter={() => setActiveIndex(idx)}
                      onClick={cmd.run}
                    >
                      <ListItemIcon
                        sx={{
                          minWidth: 34,
                          color: isActive ? "primary.main" : "text.secondary",
                        }}
                      >
                        {cmd.icon}
                      </ListItemIcon>
                      <ListItemText
                        primary={cmd.title}
                        slotProps={{ primary: { variant: "body2", noWrap: true } }}
                      />
                      {cmd.subtitle && (
                        <Typography
                          variant="caption"
                          color="text.secondary"
                          sx={{ ml: 1, fontFamily: "monospace", opacity: 0.75, flexShrink: 0 }}
                        >
                          {cmd.subtitle}
                        </Typography>
                      )}
                    </PaletteRowButton>
                  </ListItem>
                );
              })}
            </List>
          </>
        )}

        {flatEntries.length === 0 && (
          <Box sx={{ px: 3, py: 4, textAlign: "center" }}>
            <Typography variant="body2" color="text.secondary">
              {t("application:navbar.commandPaletteEmpty")}
            </Typography>
          </Box>
        )}
      </Box>

      {/* Editorial Footer Shortcut Bar */}
      <Box
        sx={{
          px: 2,
          py: 1,
          borderTop: `1px solid ${theme.palette.divider}`,
          bgcolor:
            theme.palette.mode === "light"
              ? alpha(theme.palette.background.default, 0.7)
              : alpha(theme.palette.background.default, 0.5),
          display: { xs: "none", sm: "flex" },
          alignItems: "center",
          justifyContent: "space-between",
          gap: 2,
        }}
      >
        <Stack direction="row" spacing={2} alignItems="center">
          <Stack direction="row" spacing={0.5} alignItems="center">
            <KeyIndicator sx={{ fontSize: "0.7rem" }}>↑↓</KeyIndicator>
            <Typography variant="caption" color="text.secondary">
              {t("application:navbar.commandPaletteHintNavigate")}
            </Typography>
          </Stack>
          <Stack direction="row" spacing={0.5} alignItems="center">
            <KeyIndicator sx={{ fontSize: "0.7rem" }}>↵</KeyIndicator>
            <Typography variant="caption" color="text.secondary">
              {t("application:navbar.commandPaletteHintSelect")}
            </Typography>
          </Stack>
          <Stack direction="row" spacing={0.5} alignItems="center">
            <KeyIndicator sx={{ fontSize: "0.7rem" }}>ESC</KeyIndicator>
            <Typography variant="caption" color="text.secondary">
              {t("application:navbar.commandPaletteHintClose")}
            </Typography>
          </Stack>
        </Stack>
        <KeyIndicator sx={{ fontSize: "0.7rem", color: "text.secondary" }}>
          {formatPrimaryShortcut(isMac)}
        </KeyIndicator>
      </Box>
    </StyledCommandDialog>
  );
};

export default CommandPalette;
