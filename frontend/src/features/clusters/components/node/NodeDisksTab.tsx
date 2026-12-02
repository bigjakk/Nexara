import { useState } from "react";
import { MoreHorizontal, X } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { usePermissions } from "@/hooks/usePermissions";
import type { QueryStateLike } from "@/hooks/useSettledQueryError";
import { formatBytes } from "@/lib/format";
import { cn } from "@/lib/utils";
import {
  useDiskSMART,
  useInitializeGPT,
  useLiveDisks,
  useNodeDisks,
  useWipeDisk,
  type LiveDiskResponse,
} from "../../api/cluster-queries";
import {
  DirectorySection,
  LVMSection,
  LVMThinSection,
  ZFSPoolsSection,
} from "./NodeStorageSections";
import { NoValue, StateText, type StateTone } from "./StateText";

const ROOT_ONLY_REASON =
  "Proxmox allows this only for root@pam, and Nexara connects with an API token.";

/**
 * How a S.M.A.R.T. verdict reads: a pass is quiet, no verdict is not a fault,
 * and anything else is one.
 */
function healthTone(health: string): StateTone {
  const verdict = health.toUpperCase();
  if (verdict === "PASSED" || verdict === "OK") return "ok";
  if (verdict === "" || verdict === "UNKNOWN") return "off";
  return "bad";
}

/** "PASSED" as "Passed"; an abbreviation such as a SAS disk's "OK" as it is. */
function healthLabel(health: string): string {
  if (health === "") return "Unknown";
  if (health.length <= 2) return health;
  return health.charAt(0).toUpperCase() + health.slice(1).toLowerCase();
}

/** A column folded away below md. */
const FOLD = "hidden md:table-cell";

/** Proxmox's Type column (widget-toolkit panel/DiskList.js renderDiskType). */
const DISK_TYPE_LABELS: Record<string, string> = {
  ssd: "SSD",
  hdd: "Hard Disk",
  usb: "USB",
};

/**
 * Proxmox's Usage column (DiskList.js renderDiskUsage): what uses the disk,
 * then the Ceph OSDs, journals, DBs and WALs on it; "" when nothing does.
 */
function diskUsage(d: LiveDiskResponse): string {
  if (d.used === "") return "";
  const ceph =
    d.osdid_list.length > 0
      ? [...d.osdid_list].sort((a, b) => a - b).map((id) => `OSD.${String(id)}`)
      : d.osdid >= 0
        ? [`OSD.${String(d.osdid)}`]
        : [];
  if (d.journals > 0) ceph.push("Journal");
  if (d.db > 0) ceph.push("DB");
  if (d.wal > 0) ceph.push("WAL");
  return ceph.length > 0 ? `${d.used}, Ceph (${ceph.join(", ")})` : d.used;
}

/**
 * Wearout as Proxmox shows it (DiskList.js): the endurance used, 100 less the
 * share left that the disk reports, or null when it reports none ("N/A").
 */
function wearUsed(wearout: string): string | null {
  const left = Number(wearout);
  if (wearout.trim() === "" || !Number.isFinite(left)) return null;
  return `${String(Math.round((100 - left) * 100) / 100)}%`;
}

/**
 * Proxmox's tree (DiskList.js onLoad): each disk, then the partitions that
 * name it as their parent, whatever order the list came in.
 */
function nestPartitions(
  disks: readonly LiveDiskResponse[],
): LiveDiskResponse[] {
  const listed = new Set(
    disks.filter((d) => d.parent === "").map((d) => d.dev_path),
  );
  const nested = (d: LiveDiskResponse) =>
    d.parent !== "" && listed.has(d.parent);
  return disks
    .filter((d) => !nested(d))
    .flatMap((d) => [
      d,
      ...disks.filter((p) => nested(p) && p.parent === d.dev_path),
    ]);
}

/** A row of the disk table: what both lists hold, and the live entry if read. */
interface DiskRow {
  disk: Pick<
    LiveDiskResponse,
    | "dev_path"
    | "disk_type"
    | "size"
    | "model"
    | "serial"
    | "health"
    | "wearout"
  >;
  /** Null for an offline node's stored disk, whose usage Proxmox cannot say. */
  live: LiveDiskResponse | null;
}

export function DisksTab({
  clusterId,
  nodeId,
  nodeName,
  isOnline,
}: {
  clusterId: string;
  nodeId: string;
  nodeName: string;
  isOnline: boolean;
}) {
  const { t } = useTranslation("clusters");
  // Online, the list is Proxmox's, read live as its Disks view reads it, with
  // the partitions; offline, the disks last collected.
  const liveQuery = useLiveDisks(clusterId, nodeName, isOnline);
  const storedQuery = useNodeDisks(clusterId, nodeId, !isOnline);
  const disksQuery = isOnline ? liveQuery : storedQuery;
  const rows: DiskRow[] = isOnline
    ? nestPartitions(liveQuery.data ?? []).map((d) => ({ disk: d, live: d }))
    : (storedQuery.data ?? []).map((d) => ({ disk: d, live: null }));
  const [smartDisk, setSmartDisk] = useState<string | null>(null);
  const initGPT = useInitializeGPT(clusterId, nodeName);
  const wipeDisk = useWipeDisk(clusterId, nodeName);
  // Every write on this tab takes manage:node: a disk's GPT and wipe, and the
  // create and destroy of a pool, a volume group and a directory.
  const canEdit = usePermissions().canManage("node");
  const rowActions = isOnline && canEdit;
  // Both row actions only set this; the disk is touched from its confirmation.
  const [pending, setPending] = useState<{
    disk: string;
    action: "gpt" | "wipe";
  } | null>(null);
  const count = rows.filter((r) => !r.live?.parent).length;

  return (
    <div className="space-y-4">
      <Panel
        flush
        title="Physical disks"
        aside={
          count > 0
            ? `${String(count)} ${count === 1 ? "disk" : "disks"}. Select a device for its S.M.A.R.T. data.`
            : undefined
        }
      >
        {rows.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={disksQuery}
              subject="this node's physical disks"
              empty="No physical disks found."
              skeletonClassName="h-48 w-full"
            />
          </div>
        ) : (
          <Table className="whitespace-nowrap">
            <TableHeader>
              <TableRow>
                <TableHead>{t("nodeDisks.device")}</TableHead>
                <TableHead>{t("nodeDisks.type")}</TableHead>
                <TableHead>{t("nodeDisks.usage")}</TableHead>
                <TableHead>{t("nodeDisks.size")}</TableHead>
                <TableHead className={FOLD}>{t("nodeDisks.gpt")}</TableHead>
                <TableHead className={FOLD}>{t("nodeDisks.model")}</TableHead>
                <TableHead className={FOLD}>{t("nodeDisks.serial")}</TableHead>
                <TableHead>{t("nodeDisks.smart")}</TableHead>
                <TableHead className={FOLD}>{t("nodeDisks.mounted")}</TableHead>
                <TableHead>{t("nodeDisks.wearout")}</TableHead>
                {rowActions && <TableHead className="w-12" />}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map(({ disk: d, live }) => {
                const partition = live !== null && live.parent !== "";
                // Proxmox initializes only an unused whole disk (Disks.pm
                // initgpt; DiskList.js offers its button for no other).
                const gptAllowed =
                  live !== null && live.parent === "" && live.used === "";
                const yesNo = (on: boolean) =>
                  on ? t("common:yes") : t("common:no");
                return (
                  <TableRow
                    key={d.dev_path}
                    data-state={
                      smartDisk === d.dev_path && isOnline
                        ? "selected"
                        : undefined
                    }
                  >
                    <TableCell
                      className={cn(
                        "font-mono text-[13px]",
                        partition && "pl-8",
                      )}
                    >
                      {partition ? (
                        d.dev_path
                      ) : (
                        <button
                          type="button"
                          aria-expanded={smartDisk === d.dev_path}
                          className="text-primary underline-offset-4 hover:underline"
                          onClick={() => {
                            setSmartDisk(
                              smartDisk === d.dev_path ? null : d.dev_path,
                            );
                          }}
                        >
                          {d.dev_path}
                        </button>
                      )}
                    </TableCell>
                    <TableCell>
                      {DISK_TYPE_LABELS[d.disk_type] ??
                        (d.disk_type || t("common:unknown"))}
                    </TableCell>
                    <TableCell>
                      {live ? diskUsage(live) || t("common:no") : <NoValue />}
                    </TableCell>
                    <TableCell className="whitespace-nowrap tabular-nums">
                      {formatBytes(d.size)}
                    </TableCell>
                    <TableCell className={FOLD}>
                      {live ? yesNo(live.gpt !== 0) : <NoValue />}
                    </TableCell>
                    <TableCell className={FOLD}>
                      {d.model || <NoValue />}
                    </TableCell>
                    <TableCell
                      className={cn(
                        FOLD,
                        "font-mono text-[12.5px] text-muted-foreground",
                      )}
                    >
                      {d.serial || <NoValue />}
                    </TableCell>
                    <TableCell>
                      {partition ? (
                        <NoValue />
                      ) : (
                        <StateText tone={healthTone(d.health)}>
                          {healthLabel(d.health)}
                        </StateText>
                      )}
                    </TableCell>
                    <TableCell className={FOLD}>
                      {live ? yesNo(live.mounted) : <NoValue />}
                    </TableCell>
                    <TableCell className="tabular-nums">
                      {wearUsed(d.wearout) ?? <NoValue />}
                    </TableCell>
                    {rowActions && (
                      <TableCell>
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <Button
                              aria-label={`Actions for ${d.dev_path}`}
                              variant="ghost"
                              size="icon"
                              className="h-7 w-7 text-muted-foreground"
                            >
                              <MoreHorizontal />
                            </Button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            {gptAllowed && (
                              <DropdownMenuItem
                                onClick={() => {
                                  setPending({
                                    disk: d.dev_path,
                                    action: "gpt",
                                  });
                                }}
                              >
                                Initialize with GPT
                              </DropdownMenuItem>
                            )}
                            {/* Proxmox's wipedisk declares no permissions, so only
                                root@pam passes; a disabled item's title never shows,
                                so the reason is text in the item. */}
                            <DropdownMenuItem
                              disabled
                              className="flex-col items-start"
                            >
                              Wipe disk
                              <span className="max-w-60 text-xs font-normal text-muted-foreground">
                                {ROOT_ONLY_REASON}
                              </span>
                            </DropdownMenuItem>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Panel>

      {smartDisk && isOnline && (
        <PVEDiskSMARTPanel
          clusterId={clusterId}
          nodeName={nodeName}
          disk={smartDisk}
          onClose={() => {
            setSmartDisk(null);
          }}
        />
      )}

      {/* ZFS / LVM / LVM-Thin / Directory sections (only when online) */}
      {isOnline && (
        <>
          <ZFSPoolsSection
            clusterId={clusterId}
            nodeName={nodeName}
            canEdit={canEdit}
          />
          <LVMSection
            clusterId={clusterId}
            nodeName={nodeName}
            canEdit={canEdit}
          />
          <LVMThinSection
            clusterId={clusterId}
            nodeName={nodeName}
            canEdit={canEdit}
          />
          <DirectorySection
            clusterId={clusterId}
            nodeName={nodeName}
            canEdit={canEdit}
          />
        </>
      )}

      <ConfirmDeleteDialog
        target={pending}
        onClose={() => {
          setPending(null);
        }}
        onConfirm={(p) => {
          if (p.action === "gpt") initGPT.mutate(p.disk);
          else wipeDisk.mutate(p.disk);
        }}
        title={(p) =>
          p.action === "gpt"
            ? `Initialize ${p.disk} with GPT?`
            : `Wipe ${p.disk}?`
        }
        description={(p) =>
          p.action === "gpt"
            ? "This will create a new GPT partition table on the disk. All existing data will be lost."
            : "This will wipe all data from the disk. This action cannot be undone."
        }
        confirmLabel={(p) => (p.action === "gpt" ? "Initialize" : "Wipe")}
      />
    </div>
  );
}

/** One S.M.A.R.T. attribute as the panel draws it; PVE's and PBS's both fit. */
export interface SMARTAttributeView {
  id: number | string;
  name: string;
  value: number | string;
  worst?: number | undefined;
  threshold?: number | undefined;
  raw: string;
}

/** What the panel draws: a verdict, and the attributes or the plain text. */
export interface DiskSMARTView {
  health: string;
  text?: string | undefined;
  attributes?: readonly SMARTAttributeView[] | undefined;
}

function PVEDiskSMARTPanel({
  clusterId,
  nodeName,
  disk,
  onClose,
}: {
  clusterId: string;
  nodeName: string;
  disk: string;
  onClose: () => void;
}) {
  const smartQuery = useDiskSMART(clusterId, nodeName, disk);
  return (
    <DiskSMARTPanel
      disk={disk}
      smart={smartQuery.data}
      query={smartQuery}
      onClose={onClose}
    />
  );
}

/**
 * A disk's S.M.A.R.T. data, for the caller's own read of it (a node's, a PBS
 * server's): `smart` is what the read holds and `query` its state, which says
 * why there is nothing to show.
 */
export function DiskSMARTPanel({
  disk,
  smart,
  query,
  onClose,
}: {
  disk: string;
  smart: DiskSMARTView | undefined;
  query: QueryStateLike;
  onClose: () => void;
}) {
  const close = (
    <Button
      aria-label="Close S.M.A.R.T. data"
      variant="ghost"
      size="icon"
      className="h-7 w-7 text-muted-foreground"
      onClick={onClose}
    >
      <X />
    </Button>
  );

  // The panel is opened by clicking a disk, so it has to appear whatever the
  // read does. Returning null on failure looked exactly like the click not
  // registering, and left the operator with no reason for it.
  if (!smart) {
    return (
      <Panel title={`S.M.A.R.T. data for ${disk}`} actions={close}>
        <QueryStateNotice
          query={query}
          subject={`S.M.A.R.T. data for ${disk}`}
          empty="No S.M.A.R.T. data available for this disk."
          identity={disk}
          skeletonClassName="h-24 w-full"
        />
      </Panel>
    );
  }

  const attributes = smart.attributes ?? [];
  return (
    <Panel
      flush={attributes.length > 0}
      title={`S.M.A.R.T. data for ${disk}`}
      aside={
        <StateText tone={healthTone(smart.health)}>
          {healthLabel(smart.health)}
        </StateText>
      }
      actions={close}
    >
      {attributes.length > 0 ? (
        <Table className="whitespace-nowrap">
          <TableHeader>
            <TableRow>
              <TableHead>ID</TableHead>
              <TableHead>Attribute</TableHead>
              <TableHead className="text-right">Value</TableHead>
              <TableHead className="text-right">Worst</TableHead>
              <TableHead className="text-right">Threshold</TableHead>
              <TableHead>Raw</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {attributes.map((attr) => {
              const failing =
                typeof attr.value === "number" &&
                attr.threshold !== undefined &&
                attr.value <= attr.threshold;
              return (
                <TableRow
                  key={`${String(attr.id)}:${attr.name}`}
                  className={cn(failing && "bg-destructive/10")}
                >
                  <TableCell className="py-1.5 font-mono text-[12.5px] text-muted-foreground">
                    {attr.id}
                  </TableCell>
                  <TableCell className="py-1.5">{attr.name}</TableCell>
                  <TableCell className="py-1.5 text-right font-mono text-[12.5px]">
                    {attr.value}
                  </TableCell>
                  <TableCell className="py-1.5 text-right font-mono text-[12.5px]">
                    {attr.worst}
                  </TableCell>
                  <TableCell className="py-1.5 text-right font-mono text-[12.5px]">
                    {attr.threshold}
                  </TableCell>
                  <TableCell className="py-1.5 font-mono text-[12.5px]">
                    {attr.raw}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      ) : smart.text ? (
        <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded-md bg-foreground/[0.05] p-3 text-xs">
          {smart.text}
        </pre>
      ) : (
        <p className="text-sm text-muted-foreground">
          No S.M.A.R.T. attributes available.
        </p>
      )}
    </Panel>
  );
}
