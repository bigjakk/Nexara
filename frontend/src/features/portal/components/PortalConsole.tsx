import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Loader2, Monitor, X } from "lucide-react";
import RFB from "@novnc/novnc";

import { Button } from "@/components/ui/button";
import { wsAuthProtocols } from "@/features/console/api/console-queries";
import {
  ACCESS_REMOVED_CLOSE,
  consoleSessionEnded,
  SESSION_ENDED_CLOSE,
} from "@/features/console/lib/session-ended";
import { useIsMobile } from "@/hooks/useIsMobile";
import { cn } from "@/lib/utils";
import { mintPortalConsoleToken } from "../api/portal-queries";

type Phase =
  | "idle"
  | "connecting"
  | "connected"
  | "closed"
  | "failed"
  | "tooMany"
  | "removed";

/** The server's refusal when the machine already has its consoles open: its code, else its text. */
const TOO_MANY_CODE = "too_many_consoles";
const TOO_MANY = /too many consoles/i;

/** The only socket the portal opens: the server's own path, on this host. */
function socketUrl(wsPath: string): string | null {
  if (!wsPath.startsWith("/ws/vnc?")) return null;
  const scheme = window.location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${window.location.host}${wsPath}`;
}

interface PortalConsoleProps {
  machineId: string;
  /** Whether the machine is running: a console of a stopped one has nothing to show. */
  running: boolean;
}

/**
 * The machine's console, forked from VMConsolePreview and made interactive.
 * It mints its token through the portal route when asked, hands it to the one
 * socket in the subprotocol header, and keeps it nowhere else: not in the URL
 * beyond the server's ws_path, a log, a toast or the query cache.
 */
export function PortalConsole({ machineId, running }: PortalConsoleProps) {
  const { t } = useTranslation("portal");
  const isMobile = useIsMobile();
  const containerRef = useRef<HTMLDivElement>(null);
  const [phase, setPhase] = useState<Phase>("idle");
  // 0 is "not asked for"; each open or reconnect takes the next number.
  const [attempt, setAttempt] = useState(0);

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
              setPhase("closed");
            });
            next.addEventListener("securityfailure", () => {
              if (!closed && !over) setPhase("failed");
            });
            rfb = next;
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
    };
  }, [machineId, attempt]);

  const live = phase === "connecting" || phase === "connected";
  const fullScreen = live && isMobile;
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

  return (
    <div className="space-y-3">
      {failure !== null && (
        <p role="status" className="text-sm text-muted-foreground">
          {failure}
        </p>
      )}
      {/* Mounted while live only, so a closed console leaves no stale canvas. */}
      {live && (
        <div
          className={cn(
            "relative overflow-hidden bg-black",
            fullScreen
              ? "fixed inset-0 z-50 flex flex-col"
              : "aspect-video w-full rounded-lg border",
          )}
        >
          {fullScreen && (
            <div className="flex shrink-0 items-center justify-between bg-background px-3 py-1.5">
              <span className="text-sm">{t("console.title")}</span>
              <Button
                variant="ghost"
                size="sm"
                onClick={() => {
                  setPhase("idle");
                  setAttempt(0);
                }}
              >
                <X className="h-4 w-4" />
                {t("console.close")}
              </Button>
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
        className="flex flex-wrap items-center gap-2"
        aria-hidden={fullScreen || undefined}
        inert={fullScreen}
      >
        {live ? (
          <>
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setPhase("idle");
                setAttempt(0);
              }}
            >
              <X className="h-4 w-4" />
              {t("console.close")}
            </Button>
            {phase === "connected" && !isMobile && (
              <span className="text-xs text-muted-foreground">
                {t("console.keyboardHint")}
              </span>
            )}
          </>
        ) : phase === "removed" ? null : (
          <Button
            variant="outline"
            size="sm"
            disabled={!running}
            onClick={() => {
              setAttempt((n) => n + 1);
            }}
          >
            <Monitor className="h-4 w-4" />
            {phase === "idle" ? t("console.open") : t("console.reconnect")}
          </Button>
        )}
        {!running && !live && phase !== "removed" && (
          <span className="text-xs text-muted-foreground">
            {t("console.notRunning")}
          </span>
        )}
      </div>
    </div>
  );
}
