import { Box, LinearProgress, Skeleton, Stack } from "@mui/material";
import { lazy, Suspense, type ComponentType, type LazyExoticComponent } from "react";
import { createBrowserRouter, Navigate } from "react-router-dom";
import { App } from "../App.tsx";
import ErrorBoundary from "../component/Common/ErrorBoundary.tsx";
import HeadlessFrame from "../component/Frame/HeadlessFrame.tsx";
import { HomeRedirect } from "../component/Pages/HomeRedirect.tsx";
import Activate from "../component/Pages/Login/Activate.tsx";
import OidcCallback from "../component/Pages/Login/OidcCallback.tsx";
import Reset from "../component/Pages/Login/Reset.tsx";
import SessionIntro from "../component/Pages/Login/SessionIntro.tsx";
import SignIn from "../component/Pages/Login/Signin/SignIn.tsx";
import SignUp from "../component/Pages/Login/Signup.tsx";
import NoMatch from "../component/Pages/NoMatch.tsx";

const RouteFallback = () => (
  <Box sx={{ width: "100%", p: { xs: 2, sm: 3 } }}>
    <LinearProgress sx={{ mb: 3, borderRadius: 999, height: 2 }} />
    <Stack spacing={1.5} sx={{ maxWidth: 960 }}>
      <Skeleton variant="text" width={220} height={36} />
      <Skeleton variant="rounded" height={112} sx={{ borderRadius: 2 }} />
      <Skeleton variant="rounded" height={180} sx={{ borderRadius: 2 }} />
    </Stack>
  </Box>
);

function lazyRoute(loader: () => Promise<{ default: ComponentType<any> }>) {
  const LazyComponent: LazyExoticComponent<ComponentType<any>> = lazy(loader);
  return (
    <Suspense fallback={<RouteFallback />}>
      <LazyComponent />
    </Suspense>
  );
}

const CollectPageElement = lazyRoute(() => import("../component/Pages/Collect/CollectPage.tsx"));
const TaskListElement = lazyRoute(() => import("../component/Pages/Tasks/TaskList.tsx"));
const DownloadListElement = lazyRoute(() => import("../component/Pages/Tasks/DownloadList.tsx"));
const ShareListElement = lazyRoute(() => import("../component/Pages/Shares/ShareList.tsx"));
const FileRequestListElement = lazyRoute(() => import("../component/Pages/FileRequests/FileRequestList.tsx"));
const SmartViewsPageElement = lazyRoute(() => import("../component/Pages/SmartViews/SmartViewsPage.tsx"));
const DuplicateCleanerPageElement = lazyRoute(() => import("../component/Pages/Duplicates/DuplicateCleanerPage.tsx"));
const StorageInsightsPageElement = lazyRoute(() => import("../component/Pages/StorageInsights/StorageInsightsPage.tsx"));
const KnowledgeHubPageElement = lazyRoute(() => import("../component/Pages/Knowledge/KnowledgeHubPage.tsx"));
const MediaMapPageElement = lazyRoute(() => import("../component/Pages/MediaMap/MediaMapPage.tsx"));
const VaultPageElement = lazyRoute(() => import("../component/Pages/Vault/VaultPage.tsx"));
const GuidePageElement = lazyRoute(() => import("../component/Pages/Guide/GuidePage.tsx"));
const SpacesPageElement = lazyRoute(() => import("../component/Pages/Spaces/SpacesPage.tsx"));
const SpaceDetailPageElement = lazyRoute(() => import("../component/Pages/Spaces/SpaceDetailPage.tsx"));
const DevicesElement = lazyRoute(() => import("../component/Pages/Devices/Devices.tsx"));
const SettingElement = lazyRoute(() => import("../component/Pages/Setting/Setting.tsx"));
const ProfileElement = lazyRoute(() => import("../component/Pages/Profile/Profile.tsx"));

export const router = createBrowserRouter([
  {
    path: "/",
    errorElement: <ErrorBoundary />,
    element: <App />,
    children: [
      { path: "/", element: <HomeRedirect /> },
      {
        path: "/collect/:token",
        element: CollectPageElement,
      },
      {
        path: "/",
        element: <HeadlessFrame />,
        children: [
          {
            path: "/session",
            element: <SessionIntro />,
            children: [
              {
                path: "/session",
                element: <SignIn />,
              },
              {
                path: "signup",
                element: <SignUp />,
              },
              {
                path: "activate",
                element: <Activate />,
              },
              {
                path: "reset",
                element: <Reset />,
              },
              {
                path: "oidc-callback",
                element: <OidcCallback />,
              },
            ],
          },
          {
            path: "*",
            element: <NoMatch />,
          },
        ],
      },
      {
        path: "/",
        async lazy() {
          let { AutoNavbarFrame } = await import("../component/Frame/FrameManagerBundle.tsx");
          return { Component: AutoNavbarFrame };
        },
        children: [
          {
            path: "/admin",
            children: [
              {
                path: "/admin",
                element: <Navigate to={"/admin/home"} />,
              },
              {
                path: "home",
                async lazy() {
                  let { Home } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: Home };
                },
              },
              {
                path: "settings",
                async lazy() {
                  let { Settings } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: Settings };
                },
              },

              {
                path: "policy",
                async lazy() {
                  let { StoragePolicySetting } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: StoragePolicySetting };
                },
              },
              {
                path: "policy/:id",
                async lazy() {
                  let { EditStoragePolicy } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: EditStoragePolicy };
                },
              },
              {
                path: "policy/oauth",
                async lazy() {
                  let { OauthCallback } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: OauthCallback };
                },
              },
              {
                path: "group",
                async lazy() {
                  let { GroupSetting } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: GroupSetting };
                },
              },
              {
                path: "group/:id",
                async lazy() {
                  let { EditGroup } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: EditGroup };
                },
              },
              {
                path: "node",
                async lazy() {
                  let { NodeSetting } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: NodeSetting };
                },
              },
              {
                path: "node/:id",
                async lazy() {
                  let { EditNode } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: EditNode };
                },
              },
              {
                path: "user",
                async lazy() {
                  let { UserSetting } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: UserSetting };
                },
              },
              {
                path: "file",
                async lazy() {
                  let { FileSetting } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: FileSetting };
                },
              },
              {
                path: "blob",
                async lazy() {
                  let { EntitySetting } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: EntitySetting };
                },
              },
              {
                path: "task",
                async lazy() {
                  let { TaskList } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: TaskList };
                },
              },
              {
                path: "share",
                async lazy() {
                  let { ShareList } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: ShareList };
                },
              },
              {
                path: "webhooks",
                async lazy() {
                  let { WebhookSetting } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: WebhookSetting };
                },
              },
              {
                path: "oidc",
                async lazy() {
                  let { OIDCSetting } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: OIDCSetting };
                },
              },
              {
                path: "audit",
                async lazy() {
                  let { AuditLogPage } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: AuditLogPage };
                },
              },
              {
                path: "scrub",
                async lazy() {
                  let { StorageScrubPage } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: StorageScrubPage };
                },
              },
              {
                path: "lifecycle",
                async lazy() {
                  let { LifecyclePage } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: LifecyclePage };
                },
              },
              {
                path: "backup",
                async lazy() {
                  let { BackupPage } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: BackupPage };
                },
              },
              {
                path: "observability",
                async lazy() {
                  let { ObservabilityPage } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: ObservabilityPage };
                },
              },
              {
                path: "security",
                async lazy() {
                  let { SecurityAdminPage } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: SecurityAdminPage };
                },
              },
              {
                path: "intelligence",
                async lazy() {
                  let { IntelligenceSetting } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: IntelligenceSetting };
                },
              },
              {
                path: "filesystem",
                async lazy() {
                  let { FileSystem } = await import("../component/Admin/AdminBundle.tsx");
                  return { Component: FileSystem };
                },
              },
            ],
          },
          {
            path: "/home",
            async lazy() {
              let { FileManager } = await import("../component/Frame/FrameManagerBundle.tsx");
              return { Component: FileManager };
            },
          },
          {
            path: "/tasks",
            element: TaskListElement,
          },
          {
            path: "/downloads",
            element: DownloadListElement,
          },
          {
            path: "/shares",
            element: ShareListElement,
          },
          {
            path: "/file-requests",
            element: FileRequestListElement,
          },
          {
            path: "/smart-views",
            element: SmartViewsPageElement,
          },
          {
            path: "/smart-views/:id",
            element: SmartViewsPageElement,
          },
          {
            path: "/duplicates",
            element: DuplicateCleanerPageElement,
          },
          {
            path: "/storage-insights",
            element: StorageInsightsPageElement,
          },
          {
            path: "/knowledge",
            element: KnowledgeHubPageElement,
          },
          {
            path: "/media-map",
            element: MediaMapPageElement,
          },
          {
            path: "/vault",
            element: VaultPageElement,
          },
          {
            path: "/guide",
            element: GuidePageElement,
          },
          {
            path: "/spaces",
            element: SpacesPageElement,
          },
          {
            path: "/spaces/:id",
            element: SpaceDetailPageElement,
          },
          {
            path: "/connect",
            element: DevicesElement,
          },
          {
            path: "/settings",
            element: SettingElement,
          },
          {
            path: "/profile/:id",
            element: ProfileElement,
          },
        ],
      },
    ],
  },
]);
