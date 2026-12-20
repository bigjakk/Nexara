import { useId, useState, type ReactNode } from "react";
import { Play, RotateCw, ScrollText, Square } from "lucide-react";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import type { HostRef } from "@/lib/host-ref";
import {
  useNodeServices,
  useServiceAction,
  type NodeServiceResponse,
} from "../../api/cluster-queries";
import { ServiceLogDialog } from "./ServiceLogDialog";
import { NoValue, StateText, type StateTone } from "./StateText";

// A service that is not running and whose unit is one of these has no Start,
// as in Proxmox's view (widget-toolkit node/ServiceView.js set_button_status).
const UNSTARTABLE_UNITS = new Set(["masked", "unknown", "not-found"]);

function isInstalled(svc: NodeServiceResponse): boolean {
  return svc["unit-state"] !== "not-found";
}

/** Proxmox's Status column: a masked unit is disabled, a missing one not installed. */
function statusLabel(svc: NodeServiceResponse): string {
  if (svc["unit-state"] === "masked") return "disabled";
  if (svc["unit-state"] === "not-found") return "not installed";
  return svc.state;
}

/** Running is fine, failed is a fault, and anything else is simply not running. */
function serviceTone(state: string): StateTone {
  if (state === "running") return "ok";
  return state === "failed" ? "bad" : "off";
}

/**
 * A host's services as Proxmox's service view shows them (widget-toolkit
 * node/ServiceView.js): a node's, or a PBS server's. The host decides the
 * reads and the writes; what differs between products is passed in.
 */
export function ServicesPanel({
  host,
  startOnly,
  restartCommand,
  canAct,
  canReadLog = true,
  notice,
  taskBanner,
}: {
  host: HostRef;
  /**
   * Services that can be restarted but not stopped: Proxmox refuses to stop
   * them (a PVE node's essential services; PBS's startOnlyServices).
   */
  startOnly: ReadonlySet<string>;
  /**
   * What Restart sends: Proxmox's own Restart button sends reload, which falls
   * back to a restart for a service that cannot reload.
   */
  restartCommand: "reload" | "restart";
  /** Start, Restart and Stop are offered; without it the list is read-only. */
  canAct: boolean;
  /** Each service's System log is offered (a PBS server's needs manage:pbs). */
  canReadLog?: boolean;
  /** Replaces the table for a read that failed, when it has something to say. */
  notice?: ((error: unknown) => ReactNode) | undefined;
  /** What follows a service action's task, when the host has tasks to follow. */
  taskBanner?: ((upid: string, onDone: () => void) => ReactNode) | undefined;
}) {
  const servicesQuery = useNodeServices(host);
  const services = servicesQuery.data;
  const serviceAction = useServiceAction(host);
  const [upid, setUpid] = useState<string | null>(null);
  const send = (params: { service: string; action: string }) => {
    serviceAction.mutate(params, {
      onSuccess: (data) => {
        // A host with no banner for the upid has no task to follow.
        if (taskBanner) setUpid(data.upid);
      },
    });
  };
  const onlyInstalledId = useId();
  const where = host.kind === "pve-node" ? host.node : "this server";
  // Proxmox's "Show only installed services", ticked as there.
  const [onlyInstalled, setOnlyInstalled] = useState(true);
  // Restart and Stop only set this and send from its confirmation; Start
  // sends at once. Restart sends restartCommand, reload where Proxmox's own
  // Restart does (pve-manager node/Config.js, PBS ServerAdministration.js).
  const [pendingAction, setPendingAction] = useState<{
    service: string;
    action: "reload" | "restart" | "stop";
  } | null>(null);
  const [logOf, setLogOf] = useState<string | null>(null);
  const installed = services?.filter(isInstalled) ?? [];
  const shown = onlyInstalled ? installed : (services ?? []);
  const count = installed.length;
  const running = installed.filter((s) => s.state === "running").length;
  const refusal = notice?.(servicesQuery.error) ?? null;
  // A reader who may neither act nor read a log gets no empty column.
  const anyRowAction = canAct || canReadLog;

  // The panel and its title are outside the branch so they stay whatever the
  // read does: a failure then reads as this section failing rather than as the
  // section not existing.
  return (
    <>
      <Panel
        flush
        title="Services"
        aside={
          count > 0
            ? running === count
              ? `${String(count)} services, all running`
              : `${String(running)} of ${String(count)} running`
            : undefined
        }
        actions={
          <div className="flex items-center gap-2">
            <Checkbox
              id={onlyInstalledId}
              checked={onlyInstalled}
              onCheckedChange={(checked) => {
                setOnlyInstalled(checked === true);
              }}
            />
            <Label htmlFor={onlyInstalledId} className="font-normal">
              Show only installed services
            </Label>
          </div>
        }
      >
        {upid !== null && taskBanner && (
          <div className="px-[18px] pb-3">
            {taskBanner(upid, () => {
              void servicesQuery.refetch();
            })}
          </div>
        )}
        {shown.length === 0 && refusal ? (
          <div className="px-[18px] pb-1">{refusal}</div>
        ) : shown.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={servicesQuery}
              subject={
                host.kind === "pve-node"
                  ? "this node's services"
                  : "this server's services"
              }
              empty="No services found."
              skeletonClassName="h-48 w-full"
            />
          </div>
        ) : (
          <Table className="whitespace-nowrap">
            <TableHeader>
              <TableRow>
                <TableHead>Service</TableHead>
                <TableHead>Description</TableHead>
                <TableHead>State</TableHead>
                {anyRowAction && <TableHead className="w-0" />}
              </TableRow>
            </TableHeader>
            <TableBody>
              {shown.map((svc) => {
                const isRunning = svc.state === "running";
                const startable =
                  !isRunning && !UNSTARTABLE_UNITS.has(svc["unit-state"] ?? "");
                return (
                  <TableRow key={svc.service}>
                    <TableCell className="font-mono text-[13px]">
                      {svc.service}
                    </TableCell>
                    <TableCell className="min-w-[14rem] whitespace-normal text-muted-foreground">
                      {svc.desc || svc.name || <NoValue />}
                    </TableCell>
                    <TableCell>
                      <StateText tone={serviceTone(svc.state)}>
                        {statusLabel(svc)}
                      </StateText>
                    </TableCell>
                    {anyRowAction && (
                      <TableCell className="py-1.5">
                        <div className="flex justify-end gap-1">
                          {canAct && startable && (
                            <Button
                              variant="ghost"
                              size="sm"
                              className="h-7 gap-1.5 px-2"
                              onClick={() => {
                                send({ service: svc.service, action: "start" });
                              }}
                              disabled={serviceAction.isPending}
                            >
                              <Play className="h-3.5 w-3.5" />
                              Start
                            </Button>
                          )}
                          {canAct && isRunning && (
                            <>
                              <Button
                                variant="ghost"
                                size="sm"
                                className="h-7 gap-1.5 px-2"
                                onClick={() => {
                                  setPendingAction({
                                    service: svc.service,
                                    action: restartCommand,
                                  });
                                }}
                                disabled={serviceAction.isPending}
                              >
                                <RotateCw className="h-3.5 w-3.5" />
                                Restart
                              </Button>
                              {!startOnly.has(svc.service) && (
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  className="h-7 gap-1.5 px-2"
                                  onClick={() => {
                                    setPendingAction({
                                      service: svc.service,
                                      action: "stop",
                                    });
                                  }}
                                  disabled={serviceAction.isPending}
                                >
                                  <Square className="h-3.5 w-3.5" />
                                  Stop
                                </Button>
                              )}
                            </>
                          )}
                          {canReadLog && (
                            <Button
                              variant="ghost"
                              size="sm"
                              className="h-7 gap-1.5 px-2"
                              onClick={() => {
                                setLogOf(svc.service);
                              }}
                            >
                              <ScrollText className="h-3.5 w-3.5" />
                              System log
                            </Button>
                          )}
                        </div>
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Panel>

      <ConfirmDeleteDialog
        target={pendingAction}
        onClose={() => {
          setPendingAction(null);
        }}
        onConfirm={send}
        title={(p) =>
          `${p.action === "stop" ? "Stop" : "Restart"} ${p.service} on ${where}?`
        }
        description={(p) =>
          p.action === "stop"
            ? `Proxmox stops ${p.service} on ${where} as soon as you confirm, and it stays stopped until it is started again. Whatever relies on it stops working until then.`
            : p.action === "reload"
              ? `Proxmox reloads ${p.service} on ${where} as soon as you confirm, or restarts it if it cannot reload. Whatever relies on it may be interrupted meanwhile.`
              : `Proxmox restarts ${p.service} on ${where} as soon as you confirm. Whatever relies on it is interrupted meanwhile.`
        }
        confirmLabel={(p) => (p.action === "stop" ? "Stop" : "Restart")}
      />
      <ServiceLogDialog
        host={host}
        service={logOf}
        notice={notice}
        onClose={() => {
          setLogOf(null);
        }}
      />
    </>
  );
}
