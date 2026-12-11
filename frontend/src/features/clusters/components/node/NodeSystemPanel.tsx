import { useEffect, useState, type ReactNode } from "react";

import { Panel, PropertyList, PropertyRow } from "@/components/page/Panel";
import {
  formatDate,
  formatDateTime,
  formatNodeWallClock,
  formatUptime,
} from "@/lib/format";
import type { NodeResponse } from "@/types/api";
import {
  useNodeClock,
  useNodeStatus,
  useNodeSubscription,
  type NodeStatusResponse,
} from "../../api/node-status-queries";
import { NodeSubscriptionActions } from "./NodeSubscriptionActions";
import {
  DNSReadNote,
  EditDNSDialog,
  EditTimezoneDialog,
  TimezoneReadNote,
} from "./NodeSettingsDialogs";

/**
 * A value that is cut short when it is long, with all of it on hover, and
 * beside it the button that edits it.
 */
function Value({ children, edit }: { children: string; edit?: ReactNode }) {
  return (
    <span className="flex min-w-0 items-center justify-end gap-1">
      <span className="min-w-0 truncate" title={children}>
        {children}
      </span>
      {edit}
    </span>
  );
}

/**
 * The node's clock read at `readAt` (ms) as of now, ticking each second as
 * Proxmox's Server time does between its reads. 0 while there is no read.
 */
function useTickingClock(localtime: number | undefined, readAt: number) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (localtime === undefined) return;
    const id = setInterval(() => {
      setNow(Date.now());
    }, 1000);
    return () => {
      clearInterval(id);
    };
  }, [localtime, readAt]);
  if (localtime === undefined) return 0;
  return localtime + Math.max(0, Math.floor((now - readAt) / 1000));
}

/**
 * The kernel as Proxmox's Summary shows it, "Linux 6.8.12-4-pve (build date)",
 * from a node that reports current-kernel; else its kversion, live or stored.
 */
function kernelText(
  live: NodeStatusResponse | undefined,
  stored: string,
): string {
  const kernel = live?.["current-kernel"];
  if (kernel) {
    const built = /\((.+)\)\s*$/.exec(kernel.version)?.[1] ?? "unknown";
    return `${kernel.sysname} ${kernel.release} (${built})`;
  }
  return live?.kversion || stored || "—";
}

/** Proxmox's Boot Mode: Legacy BIOS, EFI or EFI (Secure Boot). */
function bootModeText(boot: NodeStatusResponse["boot-info"]): string {
  if (boot?.mode === "legacy-bios") return "Legacy BIOS";
  if (boot?.mode === "efi") {
    return boot.secureboot ? "EFI (Secure Boot)" : "EFI";
  }
  return "—";
}

/**
 * The software the node runs and how it is set up, as the node list reports
 * them and, while it is online, as the node reports its kernel, boot mode,
 * subscription and clock, with the two settings that can be changed from here:
 * its timezone and its DNS.
 *
 * `canEdit` is who is shown the timezone and DNS dialogs, and who makes the
 * reads they edit from. It gates what is DRAWN, not a flag the dialogs take:
 * they then unmount with the permission (or the node going offline), their
 * state with them, and nothing comes back from an old snapshot when it
 * returns.
 */
export function NodeSystemPanel({
  clusterId,
  node,
  canEdit,
}: {
  clusterId: string;
  node: NodeResponse;
  canEdit: boolean;
}) {
  const online = node.status === "online";
  const status = useNodeStatus(clusterId, node.name, online);
  const live = online ? status.data : undefined;
  const subscription = useNodeSubscription(clusterId, node.name, online);
  const sub = online ? subscription.data : undefined;
  const clock = useNodeClock(clusterId, node.name, online);
  const localtime = online ? clock.data?.localtime : undefined;
  const serverTime = useTickingClock(localtime, clock.dataUpdatedAt);
  // The subscription the node reports, or the node list's copy without it.
  const subStatus = sub?.status ?? node.subscription_status;
  const subLevel = sub ? (sub.level ?? "") : node.subscription_level;
  return (
    <Panel title="System">
      <PropertyList>
        <PropertyRow label="PVE version">
          <Value>{node.pve_version || "—"}</Value>
        </PropertyRow>
        <PropertyRow label="Kernel">
          <Value>{kernelText(live, node.kernel_version)}</Value>
        </PropertyRow>
        <PropertyRow label="Boot mode">
          {bootModeText(live?.["boot-info"])}
        </PropertyRow>
        <PropertyRow label="Uptime">{formatUptime(node.uptime)}</PropertyRow>
        {/* The timezone and DNS dialogs are keyed on the node, like the
            Options and Notes panels: the page is the same component for
            every node it is routed to, and a dialog that survived a change
            of node would PUT what it was opened with to the new one. */}
        <PropertyRow label="Timezone">
          <Value
            edit={
              canEdit ? (
                <EditTimezoneDialog
                  key={`timezone-${node.id}`}
                  clusterId={clusterId}
                  nodeName={node.name}
                />
              ) : undefined
            }
          >
            {node.timezone || "—"}
          </Value>
        </PropertyRow>
        <PropertyRow label="Server time">
          {formatNodeWallClock(serverTime)}
        </PropertyRow>
        <PropertyRow label="DNS servers">
          <Value
            edit={
              canEdit ? (
                <EditDNSDialog
                  key={`dns-${node.id}`}
                  clusterId={clusterId}
                  nodeName={node.name}
                />
              ) : undefined
            }
          >
            {node.dns_servers || "—"}
          </Value>
        </PropertyRow>
        <PropertyRow label="Search domain">
          <Value>{node.dns_search || "—"}</Value>
        </PropertyRow>
        {(subStatus || (canEdit && online)) && (
          <PropertyRow label="Subscription">
            <Value>{`${subStatus}${subLevel ? ` (${subLevel})` : ""}`}</Value>
            {/* Proxmox's Status row says why a subscription is not active. */}
            {sub && sub.status !== "active" && sub.message && (
              <span className="block text-xs text-muted-foreground">
                {sub.message}
              </span>
            )}
            {canEdit && online && (
              <NodeSubscriptionActions
                key={`subscription-${node.id}`}
                clusterId={clusterId}
                nodeName={node.name}
              />
            )}
          </PropertyRow>
        )}
        {sub?.productname && (
          <PropertyRow label="Type">
            <Value>{sub.productname}</Value>
          </PropertyRow>
        )}
        {sub?.sockets !== undefined && (
          <PropertyRow label="Sockets">{String(sub.sockets)}</PropertyRow>
        )}
        {sub?.nextduedate && (
          <PropertyRow label="Next due date">
            {formatDate(sub.nextduedate)}
          </PropertyRow>
        )}
        {sub?.checktime !== undefined && (
          <PropertyRow label="Last checked">
            {formatDateTime(sub.checktime * 1000)}
          </PropertyRow>
        )}
      </PropertyList>
      {/* Under the rows: what could not be read, and so cannot be edited. */}
      {canEdit && (
        <>
          <TimezoneReadNote clusterId={clusterId} nodeName={node.name} />
          <DNSReadNote clusterId={clusterId} nodeName={node.name} />
        </>
      )}
    </Panel>
  );
}
