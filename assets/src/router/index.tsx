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

export const router = createBrowserRouter([
  {
    path: "/",
    errorElement: <ErrorBoundary />,
    element: <App />,
    children: [
      { path: "/", element: <HomeRedirect /> },
      {
        path: "/collect/:token",
        async lazy() {
          let { default: CollectPage } = await import("../component/Pages/Collect/CollectPage.tsx");
          return { Component: CollectPage };
        },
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
            async lazy() {
              let { TaskList } = await import("../component/Pages/Pages");
              return { Component: TaskList };
            },
          },
          {
            path: "/downloads",
            async lazy() {
              let { DownloadList } = await import("../component/Pages/Pages");
              return { Component: DownloadList };
            },
          },
          {
            path: "/shares",
            async lazy() {
              let { ShareList } = await import("../component/Pages/Pages");
              return { Component: ShareList };
            },
          },
          {
            path: "/file-requests",
            async lazy() {
              let { FileRequestList } = await import("../component/Pages/Pages");
              return { Component: FileRequestList };
            },
          },
          {
            path: "/smart-views",
            async lazy() {
              let { SmartViewsPage } = await import("../component/Pages/Pages");
              return { Component: SmartViewsPage };
            },
          },
          {
            path: "/smart-views/:id",
            async lazy() {
              let { SmartViewsPage } = await import("../component/Pages/Pages");
              return { Component: SmartViewsPage };
            },
          },
          {
            path: "/duplicates",
            async lazy() {
              let { DuplicateCleanerPage } = await import("../component/Pages/Pages");
              return { Component: DuplicateCleanerPage };
            },
          },
          {
            path: "/knowledge",
            async lazy() {
              let { KnowledgeHubPage } = await import("../component/Pages/Pages");
              return { Component: KnowledgeHubPage };
            },
          },
          {
            path: "/media-map",
            async lazy() {
              let { MediaMapPage } = await import("../component/Pages/Pages");
              return { Component: MediaMapPage };
            },
          },
          {
            path: "/vault",
            async lazy() {
              let { VaultPage } = await import("../component/Pages/Pages");
              return { Component: VaultPage };
            },
          },
          {
            path: "/guide",
            async lazy() {
              let { GuidePage } = await import("../component/Pages/Pages");
              return { Component: GuidePage };
            },
          },
          {
            path: "/spaces",
            async lazy() {
              let { SpacesPage } = await import("../component/Pages/Pages");
              return { Component: SpacesPage };
            },
          },
          {
            path: "/spaces/:id",
            async lazy() {
              let { SpaceDetailPage } = await import("../component/Pages/Pages");
              return { Component: SpaceDetailPage };
            },
          },
          {
            path: "/connect",
            async lazy() {
              let { Devices } = await import("../component/Pages/Pages");
              return { Component: Devices };
            },
          },
          {
            path: "/settings",
            async lazy() {
              let { Setting } = await import("../component/Pages/Pages");
              return { Component: Setting };
            },
          },
          {
            path: "/profile/:id",
            async lazy() {
              let { Profile } = await import("../component/Pages/Pages");
              return { Component: Profile };
            },
          },
        ],
      },
    ],
  },
]);
