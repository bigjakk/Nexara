import { useEffect, useRef, useState } from "react";
import RFB from "@novnc/novnc";
import { Maximize2 } from "lucide-react";
import { cn } from "@/lib/utils";
import {
  buildVncWsUrl,
  mintConsoleToken,
  wsAuthProtocols,
} from "@/features/console/api/console-queries";

interface VMConsolePreviewProps {
  clusterId: string;
  node: string;
  vmid: number;
  /** Gets the click, whose Ctrl/⌘ asks for the console in a new tab. */
  onOpen: (event: React.MouseEvent<HTMLButtonElement>) => void;
  /** Overrides the default thumbnail size. */
  className?: string | undefined;
}

type PreviewStatus = "connecting" | "connected" | "paused" | "error";

export function VMConsolePreview({
  clusterId,
  node,
  vmid,
  onOpen,
  className,
}: VMConsolePreviewProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const rfbRef = useRef<RFB | null>(null);
  const [status, setStatus] = useState<PreviewStatus>("connecting");
  const [visible, setVisible] = useState(
    () =>
      typeof document === "undefined" || document.visibilityState === "visible",
  );

  // Pause the stream when the tab is hidden so we don't burn a Proxmox VNC slot
  // for a thumbnail no one is looking at. Resume on visible.
  useEffect(() => {
    const onVisibility = () => {
      setVisible(document.visibilityState === "visible");
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, []);

  useEffect(() => {
    if (!visible) {
      if (rfbRef.current) {
        rfbRef.current.disconnect();
        rfbRef.current = null;
      }
      setStatus("paused");
      return;
    }
    if (!node) return;

    setStatus("connecting");
    let ws: WebSocket | null = null;
    let cancelled = false;

    const connect = async () => {
      // /ws/vnc requires a scoped console token (security review fix #1).
      // The mint endpoint enforces per-cluster RBAC.
      let token: string;
      try {
        const minted = await mintConsoleToken({
          clusterId,
          node,
          type: "vm_vnc",
          vmid,
          silent: true,
        });
        token = minted.token;
      } catch {
        if (!cancelled) setStatus("error");
        return;
      }

      if (cancelled) return;

      ws = new WebSocket(
        buildVncWsUrl(clusterId, node, vmid),
        wsAuthProtocols(token),
      );
      ws.binaryType = "arraybuffer";

      const localWs = ws;

      localWs.onmessage = (event: MessageEvent) => {
        if (typeof event.data === "string") {
          try {
            const msg = JSON.parse(event.data) as {
              type: string;
              password?: string;
            };
            if (msg.type === "connected") {
              if (!containerRef.current) return;
              const options: Record<string, unknown> = {};
              if (msg.password) {
                options["credentials"] = { password: msg.password };
              }
              const rfbInstance = new RFB(
                containerRef.current,
                localWs,
                options,
              );
              rfbInstance.scaleViewport = true;
              rfbInstance.resizeSession = false;
              rfbInstance.viewOnly = true;
              rfbInstance.focusOnClick = false;

              rfbInstance.addEventListener("connect", () => {
                setStatus("connected");
              });
              // A disconnect this effect asked for (the tab hidden, another
              // guest) is no failure: the next state is the effect's own.
              rfbInstance.addEventListener("disconnect", () => {
                if (!cancelled) setStatus("error");
                rfbRef.current = null;
              });
              rfbInstance.addEventListener("securityfailure", () => {
                setStatus("error");
              });

              rfbRef.current = rfbInstance;
              return;
            }
            if (msg.type === "error") {
              setStatus("error");
            }
          } catch {
            // not JSON
          }
        }
      };

      localWs.onclose = () => {
        if (!cancelled && !rfbRef.current) setStatus("error");
      };
      localWs.onerror = () => {
        if (!cancelled) setStatus("error");
      };
    };

    void connect();

    return () => {
      cancelled = true;
      if (rfbRef.current) {
        rfbRef.current.disconnect();
        rfbRef.current = null;
      } else {
        ws?.close();
      }
    };
  }, [clusterId, node, vmid, visible]);

  return (
    <button
      type="button"
      onClick={onOpen}
      className={cn(
        "group relative block h-[140px] w-[240px] shrink-0 overflow-hidden rounded-lg border bg-black ring-offset-background transition hover:ring-2 hover:ring-ring focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2",
        className,
      )}
      title="Open VNC console"
      aria-label="Open VNC console"
    >
      <div ref={containerRef} className="pointer-events-none h-full w-full" />
      {status !== "connected" && (
        <div className="absolute inset-0 flex items-center justify-center bg-black/60 text-xs text-muted-foreground">
          {status === "connecting" && "Connecting…"}
          {status === "paused" && "Paused"}
          {status === "error" && "Console unavailable"}
        </div>
      )}
      <div className="pointer-events-none absolute bottom-2 right-2 flex items-center gap-1 rounded bg-background/90 px-2 py-1 text-xs font-medium opacity-0 transition-opacity group-hover:opacity-100">
        <Maximize2 className="h-3 w-3" />
        Open console
      </div>
    </button>
  );
}
