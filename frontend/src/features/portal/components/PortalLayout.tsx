import { Suspense, useEffect } from "react";
import { Link, Outlet, useLocation, useNavigate } from "react-router-dom";
import { useTranslation } from "react-i18next";
import {
  LogOut,
  Server,
  ShieldCheck,
  User as UserIcon,
  Wrench,
} from "lucide-react";

import { BrandingLogo } from "@/components/BrandingLogo";
import { ErrorBoundary } from "@/components/ErrorBoundary";
import { PageLoader } from "@/components/PageLoader";
import { AppToaster } from "@/components/layout/AppToaster";
import { ThemeToggle } from "@/components/layout/ThemeToggle";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useAuth } from "@/hooks/useAuth";
import { useLoadBranding } from "@/hooks/useLoadBranding";
import { MAIN_CONTENT_ID } from "@/lib/constants";
import { useAuthStore } from "@/stores/auth-store";
import { useBrandingStore } from "@/stores/branding-store";
import { holdsNoPermission } from "../lib/landing";
import { usePortalSocket } from "../lib/use-portal-channel";

/**
 * The key that resets a crashed page when the address changes. A machine's
 * tabs are one page, so they share it: a key per tab would remount the page on
 * every tab switch, and its console with it.
 */
function boundaryKey(pathname: string): string {
  return /^\/portal\/machines\/[^/]+/.exec(pathname)?.[0] ?? pathname;
}

/**
 * The portal's frame, outside the admin shell like a console tab: the
 * provider's name and logo, an account menu, its own toasts and main. It holds
 * the portal's live socket (/ws/portal) open while it is mounted; the pages
 * follow their channels on it and poll only while it is down.
 */
export function PortalLayout() {
  const { t } = useTranslation("portal");
  const navigate = useNavigate();
  const location = useLocation();
  const { user, logout } = useAuth();
  const permissions = useAuthStore((s) => s.permissions);
  const brandingQuery = useLoadBranding();
  const appTitle = useBrandingStore((s) => s.appTitle);
  const isStaff = user !== null && !holdsNoPermission(user, permissions);
  // The live socket, open while the portal is: its pages stop polling while
  // their channels are live.
  usePortalSocket();

  useEffect(() => {
    document.title = `${t("title")} · ${appTitle}`;
  }, [t, appTitle, brandingQuery.data]);
  useEffect(
    () => () => {
      document.title = useBrandingStore.getState().appTitle;
    },
    [],
  );

  return (
    <div className="flex min-h-screen flex-col bg-background">
      <a
        href={`#${MAIN_CONTENT_ID}`}
        className="sr-only focus:not-sr-only focus:absolute focus:left-2 focus:top-2 focus:z-50 focus:rounded-md focus:bg-background focus:px-3 focus:py-2"
      >
        {t("skip")}
      </a>
      <header className="flex h-14 shrink-0 items-center justify-between gap-2 border-b bg-card px-3 sm:px-6">
        <Link to="/portal" className="flex min-w-0 items-center gap-2.5">
          <BrandingLogo
            className="h-7 w-7 shrink-0 object-contain"
            fallback={<Server className="h-6 w-6 shrink-0" />}
          />
          <span className="truncate text-base font-semibold tracking-tight">
            {appTitle}
          </span>
        </Link>
        <div className="flex shrink-0 items-center gap-1">
          <ThemeToggle />
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" className="gap-2 px-2">
                <UserIcon className="h-4 w-4" />
                <span className="hidden max-w-40 truncate text-sm sm:inline">
                  {user?.display_name ?? t("account")}
                </span>
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-56">
              <div className="px-2 py-1.5">
                <p className="truncate text-sm font-medium">
                  {user?.display_name}
                </p>
                <p className="truncate text-xs text-muted-foreground">
                  {user?.email}
                </p>
              </div>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                onClick={() => {
                  void navigate("/portal/account/profile");
                }}
              >
                <UserIcon className="mr-2 h-4 w-4" />
                {t("profile")}
              </DropdownMenuItem>
              <DropdownMenuItem
                onClick={() => {
                  void navigate("/portal/account/security");
                }}
              >
                <ShieldCheck className="mr-2 h-4 w-4" />
                {t("security")}
              </DropdownMenuItem>
              {isStaff && (
                <DropdownMenuItem
                  onClick={() => {
                    void navigate("/");
                  }}
                >
                  <Wrench className="mr-2 h-4 w-4" />
                  {t("admin")}
                </DropdownMenuItem>
              )}
              <DropdownMenuSeparator />
              <DropdownMenuItem
                onClick={() => {
                  void logout();
                }}
              >
                <LogOut className="mr-2 h-4 w-4" />
                {t("signOut")}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </header>
      <main
        id={MAIN_CONTENT_ID}
        tabIndex={-1}
        // The account pages carry a "?" to /docs, which a portal user cannot open.
        className="mx-auto w-full max-w-7xl flex-1 p-4 outline-none sm:p-6 [&_a[href^='/docs']]:hidden"
      >
        <ErrorBoundary key={boundaryKey(location.pathname)}>
          <Suspense fallback={<PageLoader />}>
            <Outlet />
          </Suspense>
        </ErrorBoundary>
      </main>
      <AppToaster />
    </div>
  );
}
