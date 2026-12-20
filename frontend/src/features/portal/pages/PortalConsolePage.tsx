import { useEffect, useState, type ReactNode } from "react";
import { useParams } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { Loader2, Maximize, Minimize } from "lucide-react";

import { AppToaster } from "@/components/layout/AppToaster";
import { Button } from "@/components/ui/button";
import { useDocumentFullscreen } from "@/hooks/useDocumentFullscreen";
import { useLoadBranding } from "@/hooks/useLoadBranding";
import { ApiClientError } from "@/lib/api-client";
import { useBrandingStore } from "@/stores/branding-store";
import { usePortalMachine } from "../api/portal-queries";
import { usePortalSocket } from "../lib/use-portal-channel";
import { PortalConsole } from "../components/PortalConsole";
import { readOnlyReason, stateOf } from "../lib/machine-state";

function Message({ children }: { children: ReactNode }) {
  return (
    <div className="absolute inset-0 flex items-center justify-center p-4 text-center text-sm text-neutral-300">
      <p role="status">{children}</p>
    </div>
  );
}

/**
 * One machine's console in a browser tab of its own, outside the portal's
 * frame: where "Open in new tab" leads. The server decides access as for every
 * portal request; this page only shows what it answered.
 */
export function PortalConsolePage() {
  const { t } = useTranslation("portal");
  const { machineId = "" } = useParams();
  // Outside the portal's frame, so it holds the live socket open itself.
  usePortalSocket();
  const query = usePortalMachine(machineId, false);
  const fullscreen = useDocumentFullscreen();
  const brandingQuery = useLoadBranding();
  const appTitle = useBrandingStore((s) => s.appTitle);
  // The console's controls (keys, paste…) join this page's toolbar here.
  const [toolSlot, setToolSlot] = useState<HTMLDivElement | null>(null);

  // A 404 on a poll means access was removed or the machine detached: it is
  // gone. Any other failed poll keeps the last answer, and the open console.
  const gone =
    query.error instanceof ApiClientError && query.error.status === 404;
  const m = gone ? undefined : query.data;
  const name =
    m === undefined ? null : m.name.trim() === "" ? t("unnamed") : m.name;

  useEffect(() => {
    const title =
      name === null ? t("console.title") : t("console.pageTitle", { name });
    document.title = `${title} · ${appTitle}`;
  }, [t, name, appTitle, brandingQuery.data]);
  // The title names the machine, so it goes with the page.
  useEffect(
    () => () => {
      document.title = useBrandingStore.getState().appTitle;
    },
    [],
  );

  let body: ReactNode;
  if (query.isPending) {
    body = (
      <div className="absolute inset-0 flex items-center justify-center text-neutral-300">
        <Loader2 className="h-5 w-5 animate-spin" />
      </div>
    );
  } else if (m === undefined) {
    body = <Message>{gone ? t("notAvailable") : t("machineFailed")}</Message>;
  } else {
    const reason = readOnlyReason(m);
    if (reason !== null) {
      body = <Message>{t(`notice.${reason}`)}</Message>;
    } else if (!m.permissions.includes("control.console")) {
      body = <Message>{t("console.notAllowed")}</Message>;
    } else {
      body = (
        <PortalConsole
          machineId={m.id}
          name={m.name}
          running={m.state === "running"}
          variant="page"
          toolbarSlot={toolSlot}
        />
      );
    }
  }

  const fullscreenLabel = fullscreen.active
    ? t("console.exitFullscreen")
    : t("console.fullscreen");
  return (
    // Within what an on-screen keyboard leaves of the screen (set by
    // ConsoleInputControls while it is up).
    <div className="flex h-screen max-h-[var(--console-visible-height)] flex-col bg-background supports-[height:100dvh]:h-dvh">
      <header className="@container shrink-0 border-b bg-card">
        <div className="flex min-h-11 items-center gap-x-4 px-3 py-1 sm:px-4">
          <h1 className="min-w-0 shrink truncate text-sm font-semibold">
            {name ?? t("console.title")}
          </h1>
          {m !== undefined && (
            <span className="shrink-0 text-[12.5px] text-muted-foreground">
              {t(`state.${stateOf(m).key}`)}
            </span>
          )}
          <div className="ml-auto flex shrink-0 items-center gap-0.5">
            <div
              ref={setToolSlot}
              className="flex items-center gap-0.5 empty:hidden"
            />
            {fullscreen.supported && (
              <Button
                variant="ghost"
                size="sm"
                className="h-7 shrink-0 gap-1.5 px-2 text-[12.5px] font-normal text-muted-foreground hover:text-foreground"
                title={fullscreenLabel}
                aria-label={fullscreenLabel}
                onClick={fullscreen.toggle}
              >
                {fullscreen.active ? (
                  <Minimize className="h-3.5 w-3.5" />
                ) : (
                  <Maximize className="h-3.5 w-3.5" />
                )}
                <span className="hidden @3xl:inline">{fullscreenLabel}</span>
              </Button>
            )}
          </div>
        </div>
      </header>
      {/* The stage: flat and dark in both themes, as the staff console's. */}
      <main className="relative min-h-0 flex-1 bg-[#1a1b26]">{body}</main>
      <AppToaster />
    </div>
  );
}
