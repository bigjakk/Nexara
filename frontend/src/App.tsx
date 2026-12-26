import { lazy, Suspense } from "react";
import { createBrowserRouter, type RouteObject } from "react-router-dom";
import { AppRoot } from "@/components/AppRoot";
import { ProtectedRoute } from "@/components/auth/ProtectedRoute";
import { RequirePermission } from "@/components/auth/RequirePermission";
import { ErrorBoundary } from "@/components/ErrorBoundary";
import { NotFoundPage } from "@/components/NotFoundPage";
import { onDemand } from "@/components/on-demand";
import { RouteErrorPage } from "@/components/RouteErrorPage";
import { LoadSavedPreferences } from "@/features/settings/components/LoadSavedPreferences";
import { PageLoader, WindowLoader } from "@/components/PageLoader";
import { CONSOLE_SESSION_PATH } from "@/features/console/lib/console-session";
import { PORTAL_CONSOLE_ROUTE } from "@/features/portal/lib/console-page";
import { LoginPage } from "@/features/auth/pages/LoginPage";
import { SetupPasswordPage } from "@/features/auth/pages/SetupPasswordPage";
import { ForgotPasswordPage } from "@/features/auth/pages/ForgotPasswordPage";
import { RegisterPage } from "@/features/auth/pages/RegisterPage";
import { OIDCCallbackPage } from "@/features/auth/pages/OIDCCallbackPage";
import { getStoredUser } from "@/lib/api-client";
import { hasShownStaffApp, noteStaffAppShown } from "@/lib/staff-app";

// What the staff app opens with, its frame and the dashboard: most of the code
// there is, and none that the sign-in page or the portal draws.
const DashboardPage = onDemand(
  () =>
    import("@/features/dashboard/pages/DashboardPage").then(
      (m) => m.DashboardPage,
    ),
  PageLoader,
);
const AppShell = onDemand(() => {
  DashboardPage.fetchAhead();
  return import("@/components/layout/AppShell").then((m) => {
    noteStaffAppShown();
    return m.AppShell;
  });
}, WindowLoader);

/** Staff wait for it once: a browser that has shown it asks for it ahead. */
function fetchStaffAppAhead() {
  if (hasShownStaffApp()) AppShell.fetchAhead();
}
// While the session is resumed. With none, the sign-in page asks, once its form
// is there: on a slow line the form would wait for all of it.
if (getStoredUser()) fetchStaffAppAhead();

// Lazy-loaded route pages — keeps initial bundle small.
const ClustersListPage = lazy(() =>
  import("@/features/clusters/pages/ClustersListPage").then((m) => ({
    default: m.ClustersListPage,
  })),
);
const ClusterDetailPage = lazy(() =>
  import("@/features/clusters/pages/ClusterDetailPage").then((m) => ({
    default: m.ClusterDetailPage,
  })),
);
const NodeDetailPage = lazy(() =>
  import("@/features/clusters/pages/NodeDetailPage").then((m) => ({
    default: m.NodeDetailPage,
  })),
);
const InventoryPage = lazy(() =>
  import("@/features/inventory/pages/InventoryPage").then((m) => ({
    default: m.InventoryPage,
  })),
);
const VMDetailPage = lazy(() =>
  import("@/features/vms/pages/VMDetailPage").then((m) => ({
    default: m.VMDetailPage,
  })),
);
const SnapshotsPage = lazy(() =>
  import("@/features/snapshots/pages/SnapshotsPage").then((m) => ({
    default: m.SnapshotsPage,
  })),
);
const FolderDetailPage = lazy(() =>
  import("@/features/vms/pages/FolderDetailPage").then((m) => ({
    default: m.FolderDetailPage,
  })),
);
const StoragePage = lazy(() =>
  import("@/features/storage/pages/StoragePage").then((m) => ({
    default: m.StoragePage,
  })),
);
const StorageDetailPage = lazy(() =>
  import("@/features/storage/pages/StorageDetailPage").then((m) => ({
    default: m.StorageDetailPage,
  })),
);
const PowerPage = lazy(() =>
  import("@/features/power/pages/PowerPage").then((m) => ({
    default: m.PowerPage,
  })),
);
const UpsDetailPage = lazy(() =>
  import("@/features/power/pages/UpsDetailPage").then((m) => ({
    default: m.UpsDetailPage,
  })),
);
const BackupDashboardPage = lazy(() =>
  import("@/features/backup/pages/BackupDashboardPage").then((m) => ({
    default: m.BackupDashboardPage,
  })),
);
const PBSServerPage = lazy(() =>
  import("@/features/pbs-server/pages/PBSServerPage").then((m) => ({
    default: m.PBSServerPage,
  })),
);
const EventsPage = lazy(() =>
  import("@/features/events/pages/EventsPage").then((m) => ({
    default: m.EventsPage,
  })),
);
const ConsolePage = lazy(() =>
  import("@/features/console/pages/ConsolePage").then((m) => ({
    default: m.ConsolePage,
  })),
);
const ConsoleSessionPage = lazy(() =>
  import("@/features/console/pages/ConsoleSessionPage").then((m) => ({
    default: m.ConsoleSessionPage,
  })),
);
const UsersPage = lazy(() =>
  import("@/features/admin/pages/UsersPage").then((m) => ({
    default: m.UsersPage,
  })),
);
const RolesPage = lazy(() =>
  import("@/features/admin/pages/RolesPage").then((m) => ({
    default: m.RolesPage,
  })),
);
const LDAPPage = lazy(() =>
  import("@/features/admin/pages/LDAPPage").then((m) => ({
    default: m.LDAPPage,
  })),
);
const OIDCPage = lazy(() =>
  import("@/features/admin/pages/OIDCPage").then((m) => ({
    default: m.OIDCPage,
  })),
);
const BrandingPage = lazy(() =>
  import("@/features/admin/pages/BrandingPage").then((m) => ({
    default: m.BrandingPage,
  })),
);
const TrustedCAsPage = lazy(() =>
  import("@/features/admin/pages/TrustedCAsPage").then((m) => ({
    default: m.TrustedCAsPage,
  })),
);
const LogsPage = lazy(() =>
  import("@/features/admin/pages/LogsPage").then((m) => ({
    default: m.LogsPage,
  })),
);
const AdminPortalPage = lazy(() =>
  import("@/features/portal-admin/pages/AdminPortalPage").then((m) => ({
    default: m.AdminPortalPage,
  })),
);
const SecurityPage = lazy(() =>
  import("@/features/settings/pages/SecurityPage").then((m) => ({
    default: m.SecurityPage,
  })),
);
const AppearancePage = lazy(() =>
  import("@/features/settings/pages/AppearancePage").then((m) => ({
    default: m.AppearancePage,
  })),
);
const MigrationsPage = lazy(() =>
  import("@/features/migrations/pages/MigrationsPage").then((m) => ({
    default: m.MigrationsPage,
  })),
);
const ImportsPage = lazy(() =>
  import("@/features/vms/pages/ImportsPage").then((m) => ({
    default: m.ImportsPage,
  })),
);
const ProfilePage = lazy(() =>
  import("@/features/settings/pages/ProfilePage").then((m) => ({
    default: m.ProfilePage,
  })),
);
const APIKeysPage = lazy(() =>
  import("@/features/settings/pages/APIKeysPage").then((m) => ({
    default: m.APIKeysPage,
  })),
);
const APIDocsPage = lazy(() =>
  import("@/features/settings/pages/APIDocsPage").then((m) => ({
    default: m.APIDocsPage,
  })),
);
const DocsPage = lazy(() =>
  import("@/features/docs/pages/DocsPage").then((m) => ({
    default: m.DocsPage,
  })),
);
const SecurityDashboardPage = lazy(() =>
  import("@/features/security/pages/SecurityDashboardPage").then((m) => ({
    default: m.SecurityDashboardPage,
  })),
);
const AlertsPage = lazy(() =>
  import("@/features/alerts/pages/AlertsPage").then((m) => ({
    default: m.AlertsPage,
  })),
);
const ReportsPage = lazy(() =>
  import("@/features/reports/pages/ReportsPage").then((m) => ({
    default: m.ReportsPage,
  })),
);
const ReportViewerPage = lazy(() =>
  import("@/features/reports/pages/ReportViewerPage").then((m) => ({
    default: m.ReportViewerPage,
  })),
);
const TopologyPage = lazy(() =>
  import("@/features/topology/pages/TopologyPage").then((m) => ({
    default: m.TopologyPage,
  })),
);

const PortalLayout = lazy(() =>
  import("@/features/portal/components/PortalLayout").then((m) => ({
    default: m.PortalLayout,
  })),
);
const PortalHomePage = lazy(() =>
  import("@/features/portal/pages/PortalHomePage").then((m) => ({
    default: m.PortalHomePage,
  })),
);
const PortalMachinePage = lazy(() =>
  import("@/features/portal/pages/PortalMachinePage").then((m) => ({
    default: m.PortalMachinePage,
  })),
);
const PortalConsolePage = lazy(() =>
  import("@/features/portal/pages/PortalConsolePage").then((m) => ({
    default: m.PortalConsolePage,
  })),
);

function LazyPage({ children }: { children: React.ReactNode }) {
  return <Suspense fallback={<PageLoader />}>{children}</Suspense>;
}

// Each top-level route's, in place of React Router's developer page, for
// whatever throws past the error boundaries under it (a layout, a loader).
const routeError = <RouteErrorPage />;

// eslint-disable-next-line react-refresh/only-export-components -- the route table, which its test renders
export const routes: RouteObject[] = [
  {
    path: "/login",
    element: <LoginPage onReady={fetchStaffAppAhead} />,
    errorElement: routeError,
  },
  {
    path: "/setup",
    element: <SetupPasswordPage />,
    errorElement: routeError,
  },
  {
    path: "/reset",
    element: <SetupPasswordPage kind="reset" />,
    errorElement: routeError,
  },
  {
    path: "/forgot-password",
    element: <ForgotPasswordPage />,
    errorElement: routeError,
  },
  {
    path: "/register",
    element: <RegisterPage />,
    errorElement: routeError,
  },
  {
    path: "/oidc-callback",
    element: <OIDCCallbackPage />,
    errorElement: routeError,
  },
  {
    element: <ProtectedRoute />,
    errorElement: routeError,
    children: [
      {
        element: (
          <>
            <LoadSavedPreferences />
            <AppShell />
          </>
        ),
        children: [
          {
            index: true,
            element: <DashboardPage />,
          },
          {
            path: "clusters",
            element: (
              <RequirePermission action="view" resource="cluster">
                <LazyPage>
                  <ClustersListPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "clusters/:clusterId",
            element: (
              <LazyPage>
                <ClusterDetailPage />
              </LazyPage>
            ),
          },
          {
            path: "clusters/:clusterId/nodes/:nodeId",
            element: (
              <LazyPage>
                <NodeDetailPage />
              </LazyPage>
            ),
          },
          {
            path: "clusters/:clusterId/folders/:folderId",
            element: (
              <RequirePermission action="view" resource="vm_folder">
                <LazyPage>
                  <FolderDetailPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "inventory",
            element: (
              <LazyPage>
                <InventoryPage />
              </LazyPage>
            ),
          },
          {
            path: "inventory/:kind/:clusterId/:vmId",
            element: (
              <LazyPage>
                <VMDetailPage />
              </LazyPage>
            ),
          },
          {
            path: "storage",
            element: (
              <LazyPage>
                <StoragePage />
              </LazyPage>
            ),
          },
          {
            path: "storage/:clusterId/:storageId",
            element: (
              <LazyPage>
                <StorageDetailPage />
              </LazyPage>
            ),
          },
          {
            path: "backup",
            element: (
              <LazyPage>
                <BackupDashboardPage />
              </LazyPage>
            ),
          },
          {
            path: "backup/pbs/:pbsId",
            element: (
              <LazyPage>
                <PBSServerPage />
              </LazyPage>
            ),
          },
          {
            path: "snapshots",
            element: (
              <LazyPage>
                <SnapshotsPage />
              </LazyPage>
            ),
          },
          {
            path: "power",
            element: (
              <RequirePermission action="view" resource="ups" global>
                <LazyPage>
                  <PowerPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "power/:upsId",
            element: (
              <RequirePermission action="view" resource="ups" global>
                <LazyPage>
                  <UpsDetailPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "events",
            element: (
              <RequirePermission action="view" resource="audit">
                <LazyPage>
                  <EventsPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "console",
            element: (
              <LazyPage>
                <ConsolePage />
              </LazyPage>
            ),
          },
          // Every route of the four admin pages below, reads included, takes
          // its grant install-wide (registry_users.go, registry_rbac.go,
          // registry_ldap.go, registry_oidc.go): one on a cluster opens nothing.
          {
            path: "admin/users",
            element: (
              <RequirePermission action="manage" resource="user" global>
                <LazyPage>
                  <UsersPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "admin/roles",
            element: (
              <RequirePermission action="manage" resource="role" global>
                <LazyPage>
                  <RolesPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "admin/ldap",
            element: (
              <RequirePermission action="manage" resource="user" global>
                <LazyPage>
                  <LDAPPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "admin/oidc",
            element: (
              <RequirePermission action="manage" resource="user" global>
                <LazyPage>
                  <OIDCPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "admin/trusted-cas",
            element: (
              <RequirePermission action="manage" resource="settings" global>
                <RequirePermission action="manage" resource="user" global>
                  <LazyPage>
                    <TrustedCAsPage />
                  </LazyPage>
                </RequirePermission>
              </RequirePermission>
            ),
          },
          {
            path: "admin/branding",
            element: (
              <RequirePermission action="manage" resource="settings" global>
                <LazyPage>
                  <BrandingPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "admin/logs",
            element: (
              <RequirePermission action="manage" resource="settings" global>
                <LazyPage>
                  <LogsPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "admin/portal",
            element: (
              <RequirePermission action="manage" resource="portal" global>
                <LazyPage>
                  <AdminPortalPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "alerts",
            element: (
              <RequirePermission action="view" resource="alert">
                <LazyPage>
                  <AlertsPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "reports",
            element: (
              <RequirePermission action="view" resource="report">
                <LazyPage>
                  <ReportsPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "reports/runs/:runId",
            element: (
              <RequirePermission action="view" resource="report">
                <LazyPage>
                  <ReportViewerPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "topology",
            element: (
              <LazyPage>
                <TopologyPage />
              </LazyPage>
            ),
          },
          {
            path: "security",
            element: (
              <RequirePermission action="view" resource="cve_scan">
                <LazyPage>
                  <SecurityDashboardPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "migrations",
            element: (
              <RequirePermission action="view" resource="migration">
                <LazyPage>
                  <MigrationsPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "imports",
            element: (
              <RequirePermission action="view" resource="vm_import">
                <LazyPage>
                  <ImportsPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "settings/profile",
            element: (
              <LazyPage>
                <ProfilePage />
              </LazyPage>
            ),
          },
          {
            path: "settings/security",
            element: (
              <LazyPage>
                <SecurityPage />
              </LazyPage>
            ),
          },
          {
            // Listing, creating and revoking your own keys all take
            // manage:api_key install-wide (registry_api_keys.go).
            path: "settings/api-keys",
            element: (
              <RequirePermission action="manage" resource="api_key" global>
                <LazyPage>
                  <APIKeysPage />
                </LazyPage>
              </RequirePermission>
            ),
          },
          {
            path: "settings/api-docs",
            element: (
              <LazyPage>
                <APIDocsPage />
              </LazyPage>
            ),
          },
          // The docs this build shipped with: for everyone signed in, as on GitHub.
          {
            path: "docs",
            element: (
              <LazyPage>
                <DocsPage />
              </LazyPage>
            ),
          },
          {
            path: "docs/:chapter",
            element: (
              <LazyPage>
                <DocsPage />
              </LazyPage>
            ),
          },
          {
            path: "settings/appearance",
            element: (
              <LazyPage>
                <AppearancePage />
              </LazyPage>
            ),
          },
          // An address no route takes, signed out too: ProtectedRoute sends
          // that visitor to sign in first.
          { path: "*", element: <NotFoundPage /> },
        ],
      },
      {
        // The self-service portal: signed in, outside the shell, with its own
        // frame (and no event socket). Its account pages are the app's own.
        path: "portal",
        element: (
          <ErrorBoundary>
            <LazyPage>
              <PortalLayout />
            </LazyPage>
          </ErrorBoundary>
        ),
        children: [
          { index: true, element: <PortalHomePage /> },
          { path: "machines/:machineId", element: <PortalMachinePage /> },
          {
            path: "machines/:machineId/snapshots",
            element: <PortalMachinePage tab="snapshots" />,
          },
          {
            path: "machines/:machineId/backups",
            element: <PortalMachinePage tab="backups" />,
          },
          {
            path: "machines/:machineId/people",
            element: <PortalMachinePage tab="people" />,
          },
          {
            path: "machines/:machineId/activity",
            element: <PortalMachinePage tab="activity" />,
          },
          {
            path: "machines/:machineId/settings",
            element: <PortalMachinePage tab="settings" />,
          },
          { path: "account/profile", element: <ProfilePage /> },
          { path: "account/security", element: <SecurityPage /> },
          // In the portal's frame, not the shell's, which a portal account
          // has no business in.
          { path: "*", element: <NotFoundPage portal /> },
        ],
      },
      {
        // A portal machine's console in a browser tab of its own, outside the
        // portal's frame as the staff console is outside the shell.
        path: PORTAL_CONSOLE_ROUTE,
        element: (
          <ErrorBoundary>
            <LazyPage>
              <PortalConsolePage />
            </LazyPage>
          </ErrorBoundary>
        ),
      },
      {
        // A console in a browser tab of its own: signed in, but outside the
        // shell. Its own boundary, as AppShell gives every page one.
        path: CONSOLE_SESSION_PATH,
        element: (
          <ErrorBoundary>
            <LazyPage>
              <ConsoleSessionPage />
            </LazyPage>
          </ErrorBoundary>
        ),
      },
    ],
  },
];

const router = createBrowserRouter(routes);

export default function App() {
  return <AppRoot router={router} />;
}
