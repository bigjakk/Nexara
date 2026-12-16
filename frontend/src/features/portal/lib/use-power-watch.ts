import { useCallback, useEffect, useRef, useState } from "react";
import { usePortalMachine } from "../api/portal-queries";
import {
  isSettled,
  POWER_WAIT_MS,
  type Before,
  type PowerAction,
} from "./power";

export type PowerStatus = "idle" | "requested" | "stillWaiting";

interface Request {
  /** Each request has its own two minutes. */
  id: number;
  action: PowerAction;
  before: Before;
  sawDown: boolean;
  timedOut: boolean;
}

/**
 * The machine, read every 5 s, and the follow-up of one accepted power
 * request: "Requested…" while it is read every 2 s, up to two minutes, until
 * it shows what was asked; after that "Still waiting for the machine", on the
 * ordinary poll, until it does.
 */
export function usePowerWatch(id: string) {
  const [request, setRequest] = useState<Request | null>(null);
  // How many requests came to rest: the console dials again after one.
  const [settled, setSettled] = useState(0);
  const requested = request !== null && !request.timedOut;
  const query = usePortalMachine(id, requested);
  const machine = query.data;

  const latest = useRef(machine);
  useEffect(() => {
    latest.current = machine;
  });

  const nextId = useRef(0);
  const start = useCallback((action: PowerAction) => {
    const m = latest.current;
    // A reset leaves nothing to watch (see isSettled).
    if (action === "reset") return;
    setRequest({
      id: ++nextId.current,
      action,
      before: { state: m?.state ?? "", uptime: m?.uptime_seconds },
      sawDown: false,
      timedOut: false,
    });
  }, []);

  const requestId = request?.id;
  useEffect(() => {
    if (requestId === undefined) return;
    const timer = setTimeout(() => {
      setRequest((r) => (r?.id === requestId ? { ...r, timedOut: true } : r));
    }, POWER_WAIT_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [requestId]);

  useEffect(() => {
    if (request === null || machine === undefined) return;
    if (isSettled(request.action, request.before, machine, request.sawDown)) {
      setRequest(null);
      setSettled((n) => n + 1);
    } else if (machine.state !== "running" && !request.sawDown) {
      setRequest({ ...request, sawDown: true });
    }
  }, [machine, request]);

  const status: PowerStatus =
    request === null ? "idle" : request.timedOut ? "stillWaiting" : "requested";
  return { query, status, start, settled };
}
