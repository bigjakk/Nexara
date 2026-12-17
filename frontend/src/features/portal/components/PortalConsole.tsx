import { useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { ExternalLink, Loader2, Monitor, X } from "lucide-react";
import RFB from "@novnc/novnc";

import { Button } from "@/components/ui/button";
import { wsAuthProtocols } from "@/features/console/api/console-queries";
import { ConsoleInputControls } from "@/features/console/components/ConsoleInputControls";
import {
  ACCESS_REMOVED_CLOSE,
  consoleSessionEnded,
  SESSION_ENDED_CLOSE,
} from "@/features/console/lib/session-ended";
import { useIsMobile } from "@/hooks/useIsMobile";
import { useShownOnce } from "@/hooks/useShownOnce";
import { cn } from "@/lib/utils";
import { mintPortalConsoleToken } from "../api/portal-queries";
import { portalConsoleHref } from "../lib/console-page";

type Phase =
  | "idle"
  | "connecting"
  | "connected"
  | "closed"
  | "failed"
  | "tooMany"
  | "removed";

/**
 * Why a console is down on purpose: the person closed it, or moved it to a tab
 * of its own. Either keeps it down until they open it here again.
 */
type Hold = "closed" | "elsewhere" | null;

/**
 * A quiet control in a console's bar: as tall as the buttons beside it (the
 * page's toolbar is slimmer), and a touch-sized icon on a phone.
 */
const TOOL =
  "shrink-0 gap-1.5 text-[12.5px] font-normal text-muted-foreground hover:text-foreground";
const TOOL_SIZE = "h-8 px-2";
const PAGE_TOOL_SIZE = "h-7 px-2";
const TOUCH_SIZE = "h-8 w-8 p-0";

/** The phases a console that should be up dials again from by itself. */
const REDIAL: readonly Phase[] = ["idle", "closed", "failed"];

/** The server's refusal when the machine already has its consoles open: its code, else its text. */
const TOO_MANY_CODE = "too_many_consoles";
const TOO_MANY = /too many consoles/i;

/** The only socket the portal opens: the server's own path, on this host. */
function socketUrl(wsPath: string): string | null {
  if (!wsPath.startsWith("/ws/vnc?")) return null;
  const scheme = window.location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${window.location.host}${wsPath}`;
}

/** A console that is not up, on its dark screen: why, and the way back in. */
function DownScreen({
  className,
  message,
  action,
}: {
  className: string;
  message: string | null;
  action: ReactNode;
}) {
  return (
    <div
      className={cn(
        "flex flex-col items-center justify-center gap-3 p-4 text-center text-sm text-neutral-300",
        className,
      )}
    >
      {message !== null && <p role="status">{message}</p>}
      {action}
    </div>
  );
}

interface PortalConsoleProps {
  machineId: string;
  /** The machine's name, for the screenshot's file. */
  name?: string;
  /** Whether the machine is running: a console of a stopped one has nothing to show. */
  running: boolean;
  /** "panel" sits on the machine's page; "page" fills a browser tab of its own. */
  variant?: "panel" | "page";
  /** Changes when a power request settles: a console that should be up dials again. */
  wake?: number;
  /** Whether the panel is on screen: it dials by itself only once it has been. */
  active?: boolean;
  /**
   * Where a "page" console's controls go: its page's toolbar, null until that
   * has mounted. A panel keeps them in its own bar.
   */
  toolbarSlot?: HTMLElement | null;
}

/**
 * The machine's console, forked from VMConsolePreview and made interactive.
 * It mints its token through the portal route when it dials, hands it to the
 * one socket in the subprotocol header, and keeps it nowhere else: not in the
 * URL beyond the server's ws_path, a log, a toast or the query cache.
 *
 * It is up whenever it can be: it dials once shown with the machine running,
 * and again when the machine starts or a power request settles, unless the
 * person closed it, moved it to its own tab, or the server refused it. On a
 * phone the machine's page waits for a tap, as the console opens full screen.
 */
export function PortalConsole({
  machineId,
  name = "",
  running,
  variant = "panel",
  wake = 0,
  active = true,
  toolbarSlot = null,
}: PortalConsoleProps) {
  const { t } = useTranslation("portal");
  const isMobile = useIsMobile();
  const shown = useShownOnce();
  const containerRef = useRef<HTMLDivElement>(null);
  const [phase, setPhase] = useState<Phase>("idle");
  const [hold, setHold] = useState<Hold>(null);
  // The connected display, for the controls (keys, paste…).
  const [display, setDisplay] = useState<RFB | null>(null);
  // 0 is "not asked for"; each open or reconnect takes the next number.
  const [attempt, setAttempt] = useState(0);
  const page = variant === "page";
  const auto = page || !isMobile;

  // First looked at: the browser tab shown and the panel on screen. A link
  // straight to another of the machine's tabs keeps it hidden until then.
  const [seen, setSeen] = useState(false);
  useEffect(() => {
    if (shown && active) setSeen(true);
  }, [shown, active]);

  // Read by the redial below, so that a change of phase is not itself a
  // reason to dial: a refused or failed dial must not dial again on its own.
  const latest = useRef({ phase, hold });
  useEffect(() => {
    latest.current = { phase, hold };
  });
  useEffect(() => {
    if (!auto || !seen || !running) return;
    const now = latest.current;
    if (now.hold !== null || !REDIAL.includes(now.phase)) return;
    // "connecting" at once: a second trigger in the next render (a start's
    // state, then its settled request) must see a dial under way, not idle.
    setPhase("connecting");
    setAttempt((n) => n + 1);
  }, [auto, seen, running, wake]);

  useEffect(() => {
    if (attempt === 0) return;
    let closed = false;
    // 3000 and 3003 are final: nothing after them may change what is shown.
    let over = false;
    let ws: WebSocket | null = null;
    let rfb: RFB | null = null;
    setPhase("connecting");

    const open = async () => {
      let minted;
      try {
        minted = await mintPortalConsoleToken(machineId);
      } catch {
        if (!closed) setPhase("failed");
        return;
      }
      if (closed) return;
      const url = socketUrl(minted.ws_path);
      if (url === null) {
        setPhase("failed");
        return;
      }
      const socket = new WebSocket(url, wsAuthProtocols(minted.token));
      ws = socket;
      socket.binaryType = "arraybuffer";

      // A listener, not onclose: RFB takes onclose over and its disconnect
      // event carries no code. Added first, so it runs before that event.
      socket.addEventListener("close", (event: CloseEvent) => {
        if (closed || over) return;
        if (event.code === SESSION_ENDED_CLOSE) {
          over = true;
          setPhase("closed");
          consoleSessionEnded();
        } else if (event.code === 1011 && TOO_MANY.test(event.reason)) {
          over = true;
          setPhase("tooMany");
        } else if (event.code === ACCESS_REMOVED_CLOSE) {
          over = true;
          setPhase("removed");
        }
      });

      socket.onmessage = (event: MessageEvent) => {
        if (closed || typeof event.data !== "string") return;
        try {
          const msg = JSON.parse(event.data) as {
            type: string;
            message?: string;
            code?: string;
            password?: string;
          };
          if (msg.type === "connected") {
            if (containerRef.current === null) return;
            const options: Record<string, unknown> = {};
            if (msg.password)
              options["credentials"] = { password: msg.password };
            const next = new RFB(containerRef.current, socket, options);
            next.scaleViewport = true;
            next.resizeSession = false;
            next.focusOnClick = true;
            // The desktop's own name (noVNC's "desktopname") can carry the
            // guest's id on the host, and is never shown: no handler for it.
            next.addEventListener("connect", () => {
              if (!closed && !over) setPhase("connected");
            });
            next.addEventListener("disconnect", () => {
              if (closed || over) return;
              rfb = null;
              setDisplay(null);
              setPhase("closed");
            });
            next.addEventListener("securityfailure", () => {
              if (!closed && !over) setPhase("failed");
            });
            rfb = next;
            setDisplay(next);
          } else if (msg.type === "error" && !over) {
            setPhase(
              msg.code === TOO_MANY_CODE || TOO_MANY.test(msg.message ?? "")
                ? "tooMany"
                : "failed",
            );
          }
        } catch {
          // Not a control frame.
        }
      };
      socket.onerror = () => {
        if (!closed && !over) setPhase("failed");
      };
    };
    void open();

    return () => {
      closed = true;
      if (rfb !== null) rfb.disconnect();
      else ws?.close();
      setDisplay(null);
    };
  }, [machineId, attempt]);

  const open = () => {
    setHold(null);
    setPhase("connecting");
    setAttempt((n) => n + 1);
  };
  const stop = (why: Exclude<Hold, null>) => {
    setHold(why);
    setPhase("idle");
    setAttempt(0);
  };

  const live = phase === "connecting" || phase === "connected";
  const fullScreen = live && isMobile && !page;
  // Keys, paste, screenshot and scale: only for a display that is up.
  const controls = (className: string, wordClassName: string) =>
    phase === "connected" && display !== null ? (
      <ConsoleInputControls
        rfb={display}
        name={name}
        className={className}
        wordClassName={wordClassName}
      />
    ) : null;
  const failure =
    phase === "removed"
      ? t("console.removed")
      : phase === "tooMany"
        ? t("console.tooMany")
        : phase === "failed"
          ? t("console.failed")
          : phase === "closed"
            ? t("console.disconnected")
            : null;
  const notice =
    !live && hold === "elsewhere" ? t("console.elsewhere") : failure;
  const openLabel =
    hold === "elsewhere"
      ? t("console.openHere")
      : phase === "idle"
        ? t("console.open")
        : t("console.reconnect");

  const downMessage = notice ?? (running ? null : t("console.notRunning"));
  const openButton = phase !== "removed" && (
    <Button variant="secondary" size="sm" disabled={!running} onClick={open}>
      <Monitor className="h-4 w-4" />
      {openLabel}
    </Button>
  );

  if (page) {
    const pageControls = controls(
      cn(TOOL, isMobile ? TOUCH_SIZE : PAGE_TOOL_SIZE),
      "hidden @3xl:inline",
    );
    return (
      <div className="relative h-full w-full">
        {toolbarSlot !== null &&
          pageControls !== null &&
          createPortal(pageControls, toolbarSlot)}
        {/* Mounted while live only, so a closed console leaves no stale canvas. */}
        {live && <div ref={containerRef} className="absolute inset-0" />}
        {phase === "connecting" && (
          <div className="absolute inset-0 flex items-center justify-center gap-2 bg-black/60 text-sm text-white">
            <Loader2 className="h-4 w-4 animate-spin" />
            {t("console.connecting")}
          </div>
        )}
        {!live && (
          <DownScreen
            className="absolute inset-0"
            message={downMessage}
            action={openButton}
          />
        )}
      </div>
    );
  }

  // On a computer a console that is not up keeps its place beside the rest
  // of the overview: the dark screen says why. The way back stays in the bar
  // below, the same button as Close, so a keyboard keeps its place.
  const screen = !live && !isMobile;
  // Full screen, the controls sit in the bar above instead.
  const barControls = fullScreen
    ? null
    : controls(cn(TOOL, TOOL_SIZE), "hidden @3xl:inline");
  const screenMessage =
    downMessage ?? (hold === "closed" ? t("console.disconnected") : null);
  return (
    <div className="space-y-3">
      {!screen && notice !== null && (
        <p role="status" className="text-sm text-muted-foreground">
          {notice}
        </p>
      )}
      {screen && (
        <DownScreen
          className="aspect-video w-full rounded-lg border bg-black"
          message={screenMessage}
          action={null}
        />
      )}
      {/* Mounted while live only, so a closed console leaves no stale canvas. */}
      {live && (
        <div
          className={cn(
            "relative overflow-hidden bg-black",
            fullScreen
              ? // Within what an on-screen keyboard leaves of the screen
                // (set by ConsoleInputControls while it is up).
                "fixed inset-0 z-50 flex max-h-[var(--console-visible-height)] flex-col"
              : "aspect-video w-full rounded-lg border",
          )}
        >
          {fullScreen && (
            <div className="flex shrink-0 items-center justify-between gap-2 bg-background px-3 py-1.5">
              <span className="min-w-0 truncate text-sm">
                {t("console.title")}
              </span>
              <div className="flex items-center gap-0.5">
                {controls(cn(TOOL, TOUCH_SIZE), "hidden")}
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    stop("closed");
                  }}
                >
                  <X className="h-4 w-4" />
                  {t("console.close")}
                </Button>
              </div>
            </div>
          )}
          <div ref={containerRef} className="h-full min-h-0 w-full flex-1" />
          {phase === "connecting" && (
            <div className="absolute inset-0 flex items-center justify-center gap-2 bg-black/60 text-sm text-white">
              <Loader2 className="h-4 w-4 animate-spin" />
              {t("console.connecting")}
            </div>
          )}
        </div>
      )}
      {/* Full screen, the bar above holds the one Close: this copy is hidden from the a11y tree and the tab order. */}
      <div
        className="@container flex flex-wrap items-center gap-2 empty:hidden"
        aria-hidden={fullScreen || undefined}
        inert={fullScreen}
      >
        {live ? (
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              stop("closed");
            }}
          >
            <X className="h-4 w-4" />
            {t("console.close")}
          </Button>
        ) : phase === "removed" ? null : (
          <Button
            variant="outline"
            size="sm"
            disabled={!running}
            onClick={open}
          >
            <Monitor className="h-4 w-4" />
            {openLabel}
          </Button>
        )}
        {/* A tab of its own takes the console over, so one person holds one. */}
        {running && phase !== "removed" && !isMobile && (
          <Button variant="outline" size="sm" asChild>
            <a
              href={portalConsoleHref(machineId)}
              target="_blank"
              rel="noopener"
              onClick={() => {
                stop("elsewhere");
              }}
              // A middle click opens the tab too.
              onAuxClick={(e) => {
                if (e.button === 1) stop("elsewhere");
              }}
            >
              <ExternalLink className="h-4 w-4" />
              {t("console.openInTab")}
            </a>
          </Button>
        )}
        {phase === "connected" && !isMobile && (
          <span className="text-xs text-muted-foreground">
            {t("console.keyboardHint")}
          </span>
        )}
        {!screen && !running && !live && phase !== "removed" && (
          <span className="text-xs text-muted-foreground">
            {t("console.notRunning")}
          </span>
        )}
        {barControls !== null && (
          <div className="ml-auto flex items-center gap-0.5">{barControls}</div>
        )}
      </div>
    </div>
  );
}
