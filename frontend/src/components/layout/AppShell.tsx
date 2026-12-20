import { useEffect, useMemo, useState } from "react";
import { Outlet, useLocation, useNavigate } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { useQuery } from "@tanstack/react-query";
import { ErrorBoundary } from "@/components/ErrorBoundary";
import {
  Info,
  Key,
  LogOut,
  LogOutIcon,
  Menu,
  PanelLeftOpen,
  ShieldCheck,
  Sparkles,
  User,
} from "lucide-react";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { useAuth } from "@/hooks/useAuth";
import { usePermissions } from "@/hooks/usePermissions";
import { useIsMobile } from "@/hooks/useIsMobile";
import { useLiveUpdates } from "@/hooks/useLiveUpdates";
import { useLoadBranding } from "@/hooks/useLoadBranding";
import { useClusters } from "@/features/dashboard/api/dashboard-queries";
import { useBrandingStore } from "@/stores/branding-store";
import { MyMachinesMenuItem } from "@/features/portal/components/MyMachinesMenuItem";
import { TwoFactorRecommendedDot } from "@/features/settings/components/TwoFactorRecommendedDot";
import { useSidebarStore } from "@/stores/sidebar-store";
import { useTreeVisibility } from "@/hooks/useTreeVisibility";
import { useChangelogStore } from "@/stores/changelog-store";
import {
  extractBaseVersion,
  getEntriesToShow,
  type ChangelogEntry,
} from "@/lib/changelog";
import { MAIN_CONTENT_ID } from "@/lib/constants";
import { useChangelog } from "@/features/changelog/api/changelog-queries";
import { MobileNav } from "./MobileNav";
import { NavRail } from "./NavRail";
import { TreePanel } from "./TreePanel";
import { TaskLogPanel } from "./TaskLogPanel";
import { TaskProgressDialog } from "./TaskProgressDialog";
import { HistoryDrawerHost } from "@/features/history/components/HistoryDrawer";
import { ThemeToggle } from "./ThemeToggle";
import { ChangelogDialog } from "./ChangelogDialog";
import { AboutDialog } from "./AboutDialog";
import { AppToaster } from "./AppToaster";
import { FloatingConsole } from "@/features/console/components/FloatingConsole";
import { PendingPBSKeyNavigationGuard } from "@/features/storage/components/PendingPBSKey";
import { VMContextDialogs } from "@/features/vms/components/VMContextDialogs";
import { SearchBar } from "./SearchBar";
import { CreateResourceMenu } from "./CreateResourceMenu";
import { CreateResourceDialogs } from "./CreateResourceDialogs";
import { GlobalHealthIndicator } from "./GlobalHealthIndicator";
import { useUpsPowerToasts } from "@/features/power/hooks/useUpsPowerToasts";

function getInitials(name: string): string {
  return name
    .split(" ")
    .map((part) => part[0])
    .filter(Boolean)
    .slice(0, 2)
    .join("")
    .toUpperCase();
}

/**
 * A store's page belongs to the Storage tree's grouping (a cluster's Storage
 * tab links to it too), so the tree shows that grouping whenever one is open.
 * Cluster and inventory pages are in every grouping and leave the choice alone.
 */
function useStorageTreeOnStorageRoutes() {
  const { pathname } = useLocation();
  const setPerspective = useSidebarStore((s) => s.setPerspective);
  useEffect(() => {
    if (pathname.startsWith("/storage/")) setPerspective("storage");
  }, [pathname, setPerspective]);
}

// The two below read the tree's visibility with a selector of their own, so
// the shell and the routed page do not re-render with every tree change.

function DesktopTree() {
  const { visible } = useTreeVisibility();
  return visible ? <TreePanel /> : null;
}

/** Brings the tree back; the panel's own header holds the button that hides it. */
function ShowTreeButton() {
  const { visible, show } = useTreeVisibility();
  if (visible) return null;
  return (
    <Button
      variant="ghost"
      size="icon"
      className="h-8 w-8 shrink-0"
      aria-label="Show inventory tree"
      onClick={show}
    >
      <PanelLeftOpen />
    </Button>
  );
}

export function AppShell() {
  const { t } = useTranslation("navigation");
  const navigate = useNavigate();
  const location = useLocation();
  const { user, logout, logoutAll } = useAuth();
  // The API keys page and every route it calls take manage:api_key
  // install-wide (registry_api_keys.go).
  const canUseAPIKeys = usePermissions().hasGlobalPermission(
    "manage",
    "api_key",
  );
  const { data: clusters } = useClusters();
  const brandingQuery = useLoadBranding();
  const appTitle = useBrandingStore((s) => s.appTitle);
  useUpsPowerToasts();
  useStorageTreeOnStorageRoutes();

  // For dev builds, append "-Dev" to the browser tab title
  const { data: versionInfo } = useQuery({
    queryKey: ["version"],
    queryFn: () => apiClient.get<{ version: string }>(apiPath`/api/v1/version`),
    staleTime: Infinity,
  });
  useEffect(() => {
    if (versionInfo?.version === "dev") {
      const base = useBrandingStore.getState().appTitle;
      if (!base.includes("Dev")) {
        document.title = `${base}-Dev`;
      }
    }
  }, [versionInfo, brandingQuery.data]);

  // Changelog popup: show on a browser's first launch and after version bumps.
  // Not to the first admin: their sign-up marks the running version seen
  // (RegisterPage).
  const lastSeenVersion = useChangelogStore((s) => s.lastSeenVersion);
  const setLastSeenVersion = useChangelogStore((s) => s.setLastSeenVersion);
  const [changelogOpen, setChangelogOpen] = useState(false);
  const [changelogEntries, setChangelogEntries] = useState<ChangelogEntry[]>(
    [],
  );
  const [aboutOpen, setAboutOpen] = useState(false);
  const [logoutAllOpen, setLogoutAllOpen] = useState(false);
  const changelogQuery = useChangelog();

  useEffect(() => {
    if (!versionInfo) return;
    if (!changelogQuery.data) return;
    const base = extractBaseVersion(versionInfo.version);
    if (!base) return; // dev / unknown — no popup
    if (base === lastSeenVersion) return;

    const entries = getEntriesToShow(
      base,
      lastSeenVersion,
      changelogQuery.data,
    );
    // None: the running version has no release in the list (or the list could
    // not be read). Mark nothing: its release is created after the image is
    // pushed and the list is cached for an hour, so marking it seen now would
    // skip its popup for good. Closing the dialog marks it.
    if (entries.length === 0) return;
    setChangelogEntries(entries);
    setChangelogOpen(true);
  }, [versionInfo, lastSeenVersion, changelogQuery.data]);

  const handleChangelogOpenChange = (open: boolean) => {
    setChangelogOpen(open);
    if (!open) {
      const base = extractBaseVersion(versionInfo?.version);
      // Only once its notes were shown: opened from the menu before the running
      // version has a release, the dialog shows an older one, and marking the
      // version seen then would skip its popup for good.
      if (base && changelogEntries.some((e) => e.version === base)) {
        setLastSeenVersion(base);
      }
    }
  };

  const handleShowChangelog = () => {
    const base = extractBaseVersion(versionInfo?.version);
    const data = changelogQuery.data ?? [];
    const entry = base ? data.find((e) => e.version === base) : undefined;
    setChangelogEntries(entry ? [entry] : data.slice(0, 1));
    setChangelogOpen(true);
  };

  const clusterIds = useMemo(
    () => (clusters ?? []).map((c) => c.id),
    [clusters],
  );
  useLiveUpdates(clusterIds);

  const isMobile = useIsMobile();
  const [mobileNavOpen, setMobileNavOpen] = useState(false);

  // Close the nav drawer after any navigation and when leaving the mobile
  // layout (resize/rotation) — otherwise it would reopen stale later.
  useEffect(() => {
    setMobileNavOpen(false);
  }, [location, isMobile]);

  const handleLogout = () => {
    void logout();
  };

  const handleLogoutAll = () => {
    void logoutAll();
  };

  return (
    <div className="flex h-screen supports-[height:100dvh]:h-dvh">
      {isMobile ? (
        <Sheet open={mobileNavOpen} onOpenChange={setMobileNavOpen}>
          <SheetContent side="left" className="w-72 p-0">
            <SheetTitle className="sr-only">Navigation</SheetTitle>
            <MobileNav />
          </SheetContent>
        </Sheet>
      ) : (
        <>
          <NavRail />
          <DesktopTree />
        </>
      )}
      <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
        {/* 56px tall: the report viewer sizes its frame against it. Search is
              centred on the bar, not on the space left over. */}
        <header className="flex h-14 shrink-0 items-center gap-2 border-b px-3 md:px-4">
          {/* The title and version show only while this group has room for them,
              by its own width (the window and the tree panel both change it):
              squeezed to nothing, they spilled over the search box. */}
          <div className="@container flex min-w-9 items-center gap-2 md:flex-1">
            {isMobile ? (
              <Button
                variant="ghost"
                size="icon"
                className="shrink-0"
                aria-label="Open navigation"
                onClick={() => {
                  setMobileNavOpen(true);
                }}
              >
                <Menu className="h-5 w-5" />
              </Button>
            ) : (
              <ShowTreeButton />
            )}
            <span className="hidden truncate text-base font-semibold tracking-tight [font-stretch:112%] @min-[5rem]:inline">
              {appTitle}
            </span>
            {versionInfo?.version && (
              <span
                title={versionInfo.version}
                className="hidden max-w-24 shrink-0 truncate rounded-md bg-muted px-1.5 py-0.5 text-[10px] font-medium leading-none text-muted-foreground @min-[9rem]:inline"
              >
                {versionInfo.version}
              </span>
            )}
          </div>
          <div className="flex min-w-0 flex-1 justify-center md:flex-[0_1_28rem]">
            <SearchBar />
          </div>
          <div className="flex shrink-0 items-center justify-end gap-2 md:flex-1">
            <GlobalHealthIndicator />
            <CreateResourceMenu />
            <ThemeToggle />
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" className="gap-2 px-2 md:px-4">
                  <Avatar className="h-7 w-7">
                    <AvatarFallback className="text-xs">
                      {user ? getInitials(user.display_name) : "?"}
                    </AvatarFallback>
                  </Avatar>
                  <span className="hidden text-sm sm:inline">
                    {user?.display_name ?? "User"}
                  </span>
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-48">
                <div className="px-2 py-1.5">
                  <p className="text-sm font-medium">{user?.display_name}</p>
                  <p className="text-xs text-muted-foreground">{user?.email}</p>
                </div>
                <DropdownMenuSeparator />
                <DropdownMenuItem
                  onClick={() => {
                    void navigate("/settings/profile");
                  }}
                >
                  <User className="mr-2 h-4 w-4" />
                  {t("profile", { ns: "common" })}
                </DropdownMenuItem>
                <DropdownMenuItem
                  onClick={() => {
                    void navigate("/settings/security");
                  }}
                >
                  <ShieldCheck className="mr-2 h-4 w-4" />
                  {t("security")}
                  <TwoFactorRecommendedDot />
                </DropdownMenuItem>
                <MyMachinesMenuItem />
                {canUseAPIKeys && (
                  <DropdownMenuItem
                    onClick={() => {
                      void navigate("/settings/api-keys");
                    }}
                  >
                    <Key className="mr-2 h-4 w-4" />
                    API keys
                  </DropdownMenuItem>
                )}
                <DropdownMenuSeparator />
                <DropdownMenuItem onClick={handleShowChangelog}>
                  <Sparkles className="mr-2 h-4 w-4" />
                  What&apos;s new
                </DropdownMenuItem>
                <DropdownMenuItem
                  onClick={() => {
                    setAboutOpen(true);
                  }}
                >
                  <Info className="mr-2 h-4 w-4" />
                  About
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem onClick={handleLogout}>
                  <LogOut className="mr-2 h-4 w-4" />
                  {t("signOut", { ns: "common" })}
                </DropdownMenuItem>
                <DropdownMenuItem
                  onClick={() => {
                    setLogoutAllOpen(true);
                  }}
                >
                  <LogOutIcon className="mr-2 h-4 w-4" />
                  {t("signOutAllDevices", { ns: "common" })}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </header>
        <main
          id={MAIN_CONTENT_ID}
          tabIndex={-1}
          className="flex-1 overflow-auto p-4 outline-none md:p-6"
        >
          {/* Keyed by pathname, for two jobs. A crashed route must not hold
              every other route hostage, so navigation remounts a fresh
              boundary. And the routed page is rebuilt whenever the pathname
              changes, which is what keeps one cluster's, node's or VM's page
              state (a dialog left open, a draft typed into a form, a save in
              flight) off the next one's: each detail page is one route across
              its ids, and most of them key none of that on the id themselves.
              AppShell.remount.test.tsx pins it both ways. Key on more than the
              pathname (location.key, pathname + search) and choosing a tab
              rebuilds the page; on less, and a move to another id does not. */}
          <ErrorBoundary key={location.pathname}>
            <Outlet />
          </ErrorBoundary>
        </main>
        <TaskLogPanel />
        <TaskProgressDialog />
        <HistoryDrawerHost />
        <VMContextDialogs />
        <CreateResourceDialogs />
        <PendingPBSKeyNavigationGuard />
      </div>
      <FloatingConsole />
      <AppToaster />
      <ChangelogDialog
        open={changelogOpen}
        onOpenChange={handleChangelogOpenChange}
        entries={changelogEntries}
        loading={changelogQuery.isLoading && changelogEntries.length === 0}
        repoReleasesUrl="https://github.com/bigjakk/Nexara/releases"
      />
      <AboutDialog
        open={aboutOpen}
        onOpenChange={setAboutOpen}
        version={versionInfo?.version}
      />
      {/* Ends every session of the account at once, other people's devices
          included where they share it: asked first, as a shutdown is. */}
      <Dialog open={logoutAllOpen} onOpenChange={setLogoutAllOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Sign out all devices?</DialogTitle>
            <DialogDescription>
              Every session of your account ends, in this browser and on every
              other device. Each one has to sign in again.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2 sm:gap-0">
            <Button
              variant="outline"
              onClick={() => {
                setLogoutAllOpen(false);
              }}
            >
              Cancel
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                setLogoutAllOpen(false);
                handleLogoutAll();
              }}
            >
              Sign out all devices
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
