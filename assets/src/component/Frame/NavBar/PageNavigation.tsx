import { Icon as Iconify } from "@iconify/react";
import { Box, Collapse, IconButton, SvgIconProps, Tooltip, Typography, useTheme } from "@mui/material";
import SvgIcon from "@mui/material/SvgIcon/SvgIcon";
import { memo, useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useLocation, useNavigate } from "react-router-dom";
import { PinnedFolderDTO, sendListPinnedFolders, sendUnpinFolders } from "../../../api/extFolderPins.ts";
import { sendListSmartViews, SmartViewDTO } from "../../../api/extSearch.ts";
import { GroupPermission } from "../../../api/user.ts";
import { increaseFolderPinsGeneration } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { getPinnedFolderAccent } from "../../FileManager/folderPinLogic.ts";
import Dismiss from "../../Icons/Dismiss.tsx";
import PinOutlined from "../../Icons/PinOutlined.tsx";
import SessionManager from "../../../session";
import { GroupBS } from "../../../session/utils.ts";
import BoxMultiple from "../../Icons/BoxMultiple.tsx";
import BoxMultipleFilled from "../../Icons/BoxMultipleFilled.tsx";
import Book from "../../Icons/Book.tsx";
import BookInformation from "../../Icons/BookInformation.tsx";
import Broom from "../../Icons/Broom.tsx";
import CaretDown from "../../Icons/CaretDown.tsx";
import CaretRight from "../../Icons/CaretRight.tsx";
import CloudDownload from "../../Icons/CloudDownload.tsx";
import CloudDownloadOutlined from "../../Icons/CloudDownloadOutlined.tsx";
import CubeSync from "../../Icons/CubeSync.tsx";
import CubeSyncFilled from "../../Icons/CubeSyncFilled.tsx";
import CubeTree from "../../Icons/CubeTree.tsx";
import CubeTreeFilled from "../../Icons/CubeTreeFilled.tsx";
import DataHistogram from "../../Icons/DataHistogram.tsx";
import DataHistogramFilled from "../../Icons/DataHistogramFilled.tsx";
import Filter from "../../Icons/Filter.tsx";
import Folder from "../../Icons/Folder.tsx";
import FolderArrowUp from "../../Icons/FolderArrowUp.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import Globe from "../../Icons/Globe.tsx";
import HistoryOutlined from "../../Icons/HistoryOutlined.tsx";
import SendLogging from "../../Icons/SendLogging.tsx";
import SendLoggingFilled from "../../Icons/SendLoggingFilled.tsx";
import HomeOutlined from "../../Icons/HomeOutlined.tsx";
import LockClosed from "../../Icons/LockClosed.tsx";
import LockClosedOutlined from "../../Icons/LockClosedOutlined.tsx";
import People from "../../Icons/People.tsx";
import PeopleFilled from "../../Icons/PeopleFilled.tsx";
import PeopleTeam from "../../Icons/PeopleTeam.tsx";
import PeopleTeamOutlined from "../../Icons/PeopleTeamOutlined.tsx";
import Person from "../../Icons/Person.tsx";
import PersonOutlined from "../../Icons/PersonOutlined.tsx";
import PhoneLaptop from "../../Icons/PhoneLaptop.tsx";
import PhoneLaptopOutlined from "../../Icons/PhoneLaptopOutlined.tsx";
import Pulse from "../../Icons/Pulse.tsx";
import Server from "../../Icons/Server.tsx";
import ServerFilled from "../../Icons/ServerFilled.tsx";
import Setting from "../../Icons/Setting.tsx";
import SettingsOutlined from "../../Icons/SettingsOutlined.tsx";
import ShareAndroid from "../../Icons/ShareAndroid.tsx";
import ShareOutlined from "../../Icons/ShareOutlined.tsx";
import Shield from "../../Icons/Shield.tsx";
import ShieldFilled from "../../Icons/ShieldFilled.tsx";
import Sparkle from "../../Icons/Sparkle.tsx";
import SparkleFilled from "../../Icons/SparkleFilled.tsx";
import Storage from "../../Icons/Storage.tsx";
import StorageOutlined from "../../Icons/StorageOutlined.tsx";
import WrenchSettings from "../../Icons/WrenchSettings.tsx";
import NavIconTransition from "./NavIconTransition.tsx";
import SideNavItem from "./SideNavItem.tsx";

export interface NavigationItem {
  label: string;
  icon?: ((props: SvgIconProps) => JSX.Element)[] | (typeof SvgIcon)[];
  iconifyName?: string;
  path: string;
}

let NavigationItems: NavigationItem[];
NavigationItems = [
  {
    label: "navbar.knowledgeHub",
    icon: [Book, Book],
    path: "/knowledge",
  },
  {
    label: "navbar.myShare",
    icon: [ShareAndroid, ShareOutlined],
    path: "/shares",
  },
  {
    label: "navbar.sharedSpaces",
    icon: [PeopleTeam, PeopleTeamOutlined],
    path: "/spaces",
  },
  {
    label: "navbar.fileRequests",
    icon: [FolderArrowUp, FolderArrowUp],
    path: "/file-requests",
  },
  {
    label: "navbar.duplicateCleaner",
    icon: [Broom, Broom],
    path: "/duplicates",
  },
  {
    label: "navbar.storageInsights",
    icon: [DataHistogramFilled, DataHistogram],
    path: "/storage-insights",
  },
  {
    label: "navbar.photoMap",
    icon: [Globe, Globe],
    path: "/media-map",
  },
  {
    label: "navbar.vault",
    icon: [ShieldFilled, Shield],
    path: "/vault",
  },
  {
    label: "navbar.guide",
    icon: [BookInformation, BookInformation],
    path: "/guide",
  },
];

const ConnectNavigationItem: NavigationItem = {
  label: "navbar.connect",
  icon: [PhoneLaptop, PhoneLaptopOutlined],
  path: "/connect",
};

const TaskNavigationItem: NavigationItem = {
  label: "navbar.taskQueue",
  icon: [CubeSyncFilled, CubeSync],
  path: "/tasks",
};

const RemoteDownloadNavigationItem: NavigationItem = {
  label: "navbar.remoteDownload",
  icon: [CloudDownload, CloudDownloadOutlined],
  path: "/downloads",
};

export const SideNavItemComponent = ({ item }: { item: NavigationItem }) => {
  const { t } = useTranslation("application");
  const navigate = useNavigate();
  const location = useLocation();
  const theme = useTheme();
  const active = useMemo(() => {
    return location.pathname == item.path || location.pathname.startsWith(item.path + "/");
  }, [location.pathname, item.path]);
  return (
    <SideNavItem
      key={item.label}
      onClick={() => (item.iconifyName ? window.open(item.path, "_blank") : navigate(item.path))}
      label={t(item.label)}
      active={active}
      icon={
        !item.icon ? (
          <Box
            sx={{
              width: 20,
              height: 20,
            }}
          >
            <Iconify
              icon={item.iconifyName ?? ""}
              height={20}
              style={{
                color: theme.palette.action.active,
              }}
            />
          </Box>
        ) : (
          <NavIconTransition
            sx={{ px: 0, py: 0, pr: "14px", height: "20px" }}
            iconProps={{ fontSize: "small", color: "action" }}
            fileIcon={item.icon}
            active={active}
          />
        )
      }
    />
  );
};

let AdminNavigationItems: NavigationItem[];
AdminNavigationItems = [
  {
    label: "dashboard:nav.summary",
    icon: [DataHistogramFilled, DataHistogram],
    path: "/admin/home",
  },
  {
    label: "dashboard:nav.settings",
    icon: [Setting, SettingsOutlined],
    path: "/admin/settings",
  },
  {
    label: "dashboard:nav.fileSystem",
    icon: [CubeTreeFilled, CubeTree],
    path: "/admin/filesystem",
  },
  {
    label: "dashboard:nav.storagePolicy",
    icon: [Storage, StorageOutlined],
    path: "/admin/policy",
  },
  {
    label: "dashboard:nav.nodes",
    icon: [ServerFilled, Server],
    path: "/admin/node",
  },
  {
    label: "dashboard:nav.groups",
    icon: [PeopleFilled, People],
    path: "/admin/group",
  },
  {
    label: "dashboard:nav.users",
    icon: [Person, PersonOutlined],
    path: "/admin/user",
  },
  {
    label: "dashboard:nav.files",
    icon: [Folder, FolderOutlined],
    path: "/admin/file",
  },
  {
    label: "dashboard:nav.entities",
    icon: [BoxMultipleFilled, BoxMultiple],
    path: "/admin/blob",
  },
  {
    label: "dashboard:nav.shares",
    icon: [ShareAndroid, ShareOutlined],
    path: "/admin/share",
  },
  {
    label: "dashboard:nav.webhooks",
    icon: [SendLoggingFilled, SendLogging],
    path: "/admin/webhooks",
  },
  {
    label: "dashboard:nav.oidc",
    icon: [LockClosed, LockClosedOutlined],
    path: "/admin/oidc",
  },
  {
    label: "dashboard:nav.audit",
    icon: [ShieldFilled, Shield],
    path: "/admin/audit",
  },
  {
    label: "dashboard:nav.security",
    icon: [LockClosed, LockClosedOutlined],
    path: "/admin/security",
  },
  {
    label: "dashboard:nav.scrub",
    icon: [Broom, Broom],
    path: "/admin/scrub",
  },
  {
    label: "dashboard:nav.lifecycle",
    icon: [HistoryOutlined, HistoryOutlined],
    path: "/admin/lifecycle",
  },
  {
    label: "dashboard:nav.backup",
    icon: [CloudDownload, CloudDownloadOutlined],
    path: "/admin/backup",
  },
  {
    label: "dashboard:nav.observability",
    icon: [Pulse, Pulse],
    path: "/admin/observability",
  },
  {
    label: "dashboard:nav.intelligence",
    icon: [SparkleFilled, Sparkle],
    path: "/admin/intelligence",
  },
  {
    label: "dashboard:nav.tasks",
    icon: [CubeSyncFilled, CubeSync],
    path: "/admin/task",
  },
];

export const AdminPageNavigation = memo(() => {
  return (
    <>
      <SideNavItemComponent key={AdminNavigationItems[0].label} item={AdminNavigationItems[0]} />
      <Box>
        {AdminNavigationItems.slice(1).map((item) => (
          <SideNavItemComponent key={item.label} item={item} />
        ))}
      </Box>
      <SideNavItemComponent
        item={{
          label: "navbar.backToHomepage",
          icon: [HomeOutlined, HomeOutlined],
          path: "/home",
        }}
      />
    </>
  );
});

const PageNavigation = () => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const navigate = useNavigate();
  const location = useLocation();
  const theme = useTheme();
  const appPromotionEnabled = useAppSelector((state) => state.siteConfig.basic.config.app_promotion);
  const smartViewGeneration = useAppSelector((state) => state.globalState.smartViewGeneration ?? 0);
  const folderPinsGeneration = useAppSelector((state) => state.globalState.folderPinsGeneration ?? 0);
  const user = SessionManager.currentLoginOrNull();
  const isAdmin = useMemo(() => {
    return GroupBS(user?.user).enabled(GroupPermission.is_admin);
  }, [user?.user?.group?.permission]);
  const remoteDownloadEnabled = useMemo(() => {
    return GroupBS(user?.user).enabled(GroupPermission.remote_download);
  }, [user?.user?.group?.permission]);
  const connectEnabled = useMemo(() => {
    return GroupBS(user?.user).enabled(GroupPermission.webdav) || appPromotionEnabled;
  }, [user?.user?.group?.permission, appPromotionEnabled]);
  const isLogin = !!user;
  const customNavItems = useAppSelector((state) => state.siteConfig.basic.config.custom_nav_items);

  const [smartViewsOpen, setSmartViewsOpen] = useState(true);
  const [pinnedViews, setPinnedViews] = useState<SmartViewDTO[]>([]);
  const [pinnedFoldersOpen, setPinnedFoldersOpen] = useState(true);
  const [pinnedFolders, setPinnedFolders] = useState<PinnedFolderDTO[]>([]);

  useEffect(() => {
    if (!isLogin) {
      setPinnedFolders([]);
      return;
    }
    let cancelled = false;
    dispatch(sendListPinnedFolders())
      .then((res) => {
        if (!cancelled) {
          setPinnedFolders(res.items ?? []);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setPinnedFolders([]);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [isLogin, dispatch, folderPinsGeneration]);

  const handleUnpinFolder = useCallback(
    async (e: React.MouseEvent, folder: PinnedFolderDTO) => {
      e.stopPropagation();
      try {
        await dispatch(sendUnpinFolders({ file_id: folder.id }));
        setPinnedFolders((prev) => prev.filter((item) => item.id !== folder.id));
        dispatch(increaseFolderPinsGeneration());
      } catch {
        // Error surfaced by request helper.
      }
    },
    [dispatch],
  );

  useEffect(() => {
    if (!isLogin) {
      setPinnedViews([]);
      return;
    }
    let cancelled = false;
    dispatch(sendListSmartViews())
      .then((res) => {
        if (!cancelled) {
          setPinnedViews((res.items ?? []).filter((v) => v.pinned));
        }
      })
      .catch(() => {
        if (!cancelled) {
          setPinnedViews([]);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [isLogin, dispatch, smartViewGeneration]);

  return (
    <>
      {isLogin && pinnedFolders.length > 0 && (
        <Box sx={{ mb: 0.75 }} data-testid="sidebar-pinned-folders">
          <SideNavItem
            onClick={() => setPinnedFoldersOpen((prev) => !prev)}
            label={
              <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", width: "100%" }}>
                <span>{t("pinnedFolders.sidebarTitle", { defaultValue: "Pinned" })}</span>
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{ fontVariantNumeric: "tabular-nums", px: 0.5 }}
                >
                  {pinnedFolders.length}
                </Typography>
              </Box>
            }
            active={false}
            icon={
              <Box
                sx={{
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  ml: "-16px",
                  width: "36px",
                }}
              >
                {pinnedFoldersOpen ? (
                  <CaretDown sx={{ fontSize: 12, color: theme.palette.text.secondary, flexShrink: 0 }} />
                ) : (
                  <CaretRight sx={{ fontSize: 12, color: theme.palette.text.secondary, flexShrink: 0 }} />
                )}
                <PinOutlined fontSize="small" color="action" sx={{ flexShrink: 0 }} />
              </Box>
            }
          />
          <Collapse in={pinnedFoldersOpen} timeout="auto" unmountOnExit>
            {pinnedFolders.map((folder) => {
              const targetUrl = `/home?path=${encodeURIComponent(folder.file_uri)}`;
              const searchPath = new URLSearchParams(location.search).get("path") ?? "";
              const isActive =
                location.pathname === "/home" &&
                (searchPath === folder.file_uri || decodeURIComponent(searchPath) === folder.file_uri);
              const accent = getPinnedFolderAccent(folder, theme.palette.mode, theme.palette.primary.main);
              return (
                <Box
                  key={folder.id}
                  sx={{
                    position: "relative",
                    "&:hover .pn-unpin-btn, &:focus-within .pn-unpin-btn": {
                      opacity: 1,
                    },
                  }}
                >
                  <SideNavItem
                    level={1}
                    active={isActive}
                    onClick={() => navigate(targetUrl)}
                    label={
                      <Box
                        sx={{
                          display: "flex",
                          alignItems: "center",
                          justifyContent: "space-between",
                          width: "100%",
                          minWidth: 0,
                          pr: 2.5,
                        }}
                      >
                        <Typography variant="body2" noWrap sx={{ fontSize: "0.84rem", fontWeight: isActive ? 600 : 400 }}>
                          {folder.name}
                        </Typography>
                      </Box>
                    }
                    icon={
                      folder.icon ? (
                        <Box
                          component="span"
                          sx={{
                            fontSize: 14,
                            lineHeight: 1,
                            mr: "10px",
                            ml: "4px",
                            width: 16,
                            textAlign: "center",
                            flexShrink: 0,
                          }}
                        >
                          {folder.icon}
                        </Box>
                      ) : (
                        <FolderOutlined
                          fontSize="small"
                          sx={{
                            color: accent,
                            mr: "10px",
                            ml: "4px",
                            flexShrink: 0,
                            fontSize: 18,
                          }}
                        />
                      )
                    }
                  />
                  <Tooltip title={t("pinnedFolders.unpinAction", { defaultValue: "Unpin from Quick Access" })}>
                    <IconButton
                      size="small"
                      className="pn-unpin-btn"
                      aria-label={t("pinnedFolders.unpinAction", { defaultValue: "Unpin from Quick Access" })}
                      onClick={(e) => void handleUnpinFolder(e, folder)}
                      sx={{
                        position: "absolute",
                        right: 6,
                        top: "50%",
                        transform: "translateY(-50%)",
                        opacity: { xs: 0.75, sm: 0 },
                        transition: "opacity 140ms ease",
                        p: 0.4,
                        color: "text.secondary",
                        "&:hover": { color: "text.primary" },
                      }}
                    >
                      <Dismiss sx={{ fontSize: 13 }} />
                    </IconButton>
                  </Tooltip>
                </Box>
              );
            })}
          </Collapse>
        </Box>
      )}
      {isLogin && (
        <Box>
          <>
            {NavigationItems.map((item) => (
              <SideNavItemComponent key={item.label} item={item} />
            ))}
            {connectEnabled && <SideNavItemComponent item={ConnectNavigationItem} />}
            <SideNavItemComponent item={TaskNavigationItem} />
            {remoteDownloadEnabled && <SideNavItemComponent item={RemoteDownloadNavigationItem} />}
          </>
        </Box>
      )}
      {isLogin && (
        <Box sx={{ mt: 0.5 }}>
          <SideNavItem
            onClick={() => setSmartViewsOpen((prev) => !prev)}
            label={
              <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", width: "100%" }}>
                <span>{t("navbar.smartViews")}</span>
                <Typography
                  variant="caption"
                  color="primary.main"
                  onClick={(e) => {
                    e.stopPropagation();
                    navigate("/smart-views");
                  }}
                  sx={{ fontWeight: 600, px: 0.5, "&:hover": { textDecoration: "underline" } }}
                >
                  {t("navbar.manageSmartViews")}
                </Typography>
              </Box>
            }
            active={location.pathname === "/smart-views"}
            icon={
              <Box sx={{ display: "flex", alignItems: "center", gap: 0.5, pr: "8px" }}>
                {smartViewsOpen ? (
                  <CaretDown sx={{ fontSize: 12, color: theme.palette.text.secondary }} />
                ) : (
                  <CaretRight sx={{ fontSize: 12, color: theme.palette.text.secondary }} />
                )}
                <Filter fontSize="small" color="action" />
              </Box>
            }
          />
          <Collapse in={smartViewsOpen} timeout="auto" unmountOnExit>
            {pinnedViews.map((view) => {
              const targetPath = `/smart-views/${encodeURIComponent(view.id)}`;
              const isActive =
                location.pathname === targetPath ||
                decodeURIComponent(location.pathname) === `/smart-views/${view.id}`;
              const displayName = view.is_preset
                ? t(`smartViews.presets.${view.id}`, { defaultValue: view.name })
                : view.name;
              return (
                <SideNavItem
                  key={view.id}
                  level={1}
                  active={isActive}
                  onClick={() => navigate(targetPath)}
                  label={displayName}
                  icon={
                    <Box
                      sx={{
                        width: 8,
                        height: 8,
                        borderRadius: "50%",
                        bgcolor: view.color || theme.palette.primary.main,
                        mr: "16px",
                        ml: "6px",
                        flexShrink: 0,
                      }}
                    />
                  }
                />
              );
            })}
          </Collapse>
        </Box>
      )}
      {customNavItems && customNavItems.length > 0 && (
        <Box>
          {customNavItems.map((item) => (
            <SideNavItemComponent
              key={item.name}
              item={{
                label: item.name,
                iconifyName: item.icon,
                path: item.url,
              }}
            />
          ))}
        </Box>
      )}
      {isLogin && isAdmin && (
        <SideNavItemComponent
          item={{
            label: "navbar.dashboard",
            icon: [WrenchSettings, WrenchSettings],
            path: "/admin/home",
          }}
        />
      )}
    </>
  );
};

export default PageNavigation;
