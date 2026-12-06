import { useEffect, useMemo, useState } from "react";
import { AlertTriangle, ShieldCheck, Trash2 } from "lucide-react";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { useQueryClient } from "@tanstack/react-query";
import type { StorageContentItem } from "../types/storage";
import { useDeleteContent } from "../api/storage-queries";
import { usePermissions } from "@/hooks/usePermissions";
import { sessionScope } from "@/lib/api-client";
import { formatDateTime } from "@/lib/format";
import { volumeKindName, volumeSizeText } from "../lib/store-rows";
import { DateTime } from "@/components/DateTime";
import { TypeToConfirmDialog } from "@/components/TypeToConfirmDialog";

interface StorageContentTableProps {
  items: StorageContentItem[];
  clusterId: string;
  storageId: string;
  /** What to say when there is nothing to list. */
  emptyText?: string | undefined;
  /**
   * The cluster's guests: a disk image of one that exists is not deletable
   * here. Undefined while they load; disk images are not offered until then.
   */
  guests?:
    readonly { vmid: number; name: string; node_id: string }[] | undefined;
  /** Whether the store is shared, and which node a local one sits on. */
  shared?: boolean | undefined;
  nodeId?: string | undefined;
  /** A Proxmox Backup Server store: its backups show encryption and verification. */
  pbs?: boolean | undefined;
}

/** A PBS backup's last verification, as Proxmox's Verify State column names it. */
function verifyStateText(state: string | undefined): string {
  if (!state) return "None";
  return state === "ok" ? "OK" : "Failed";
}

const VERIFY_STALE_SECONDS = 30 * 24 * 60 * 60;

/** Proxmox's Key fingerprint tooltip: its first 23 characters (render_pbs_fingerprint). */
function fingerprintTip(item: StorageContentItem): string | undefined {
  return item.encryption_fingerprint
    ? `Key fingerprint ${item.encryption_fingerprint.substring(0, 23)}`
    : undefined;
}

/** Proxmox's verification tooltip and warning: an OK verify older than 30 days. */
function verifyTip(item: StorageContentItem): {
  tip?: string;
  stale: boolean;
} {
  if (item.verify_state !== "ok" || !item.verified_at) return { stale: false };
  const when = formatDate(item.verified_at);
  const stale = Date.now() / 1000 - item.verified_at > VERIFY_STALE_SECONDS;
  return {
    stale,
    tip: stale
      ? `Last verify task over 30 days ago: ${when}`
      : `Last verify task started on ${when}`,
  };
}

/** A disk image: content kinds whose volume belongs to a guest's disks. */
function isDiskImage(item: StorageContentItem): boolean {
  return (
    (item.content === "images" || item.content === "rootdir") && !!item.vmid
  );
}

/** What is waiting for its VMID to be typed: the volumes and the VMIDs they belong to. */
interface DiskDeleteTarget {
  volids: string[];
  vmids: number[];
}

function formatDate(unixTs: number): string {
  return formatDateTime(unixTs * 1000);
}

/**
 * A store's content, with its own gutters: it sits flush in a panel, the
 * selection bar and the table running edge to edge.
 */
export function StorageContentTable({
  items,
  clusterId,
  storageId,
  emptyText = "This store holds no content yet.",
  guests,
  shared = false,
  nodeId = "",
  pbs = false,
}: StorageContentTableProps) {
  const deleteMutation = useDeleteContent();
  const queryClient = useQueryClient();
  // Deleting a volume takes delete:storage, and the selection is only for
  // that: without it the table has no checkboxes and no Delete.
  const canDelete = usePermissions().hasPermission("delete", "storage");
  const [deletingVolid, setDeletingVolid] = useState<string | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [bulkDeleting, setBulkDeleting] = useState(false);
  const [typedTarget, setTypedTarget] = useState<DiskDeleteTarget | null>(null);
  const [bulkProgress, setBulkProgress] = useState<{
    done: number;
    failed: number;
  } | null>(null);

  // Proxmox's own rule: a disk image of a guest that exists stays put, except
  // on a local store when that guest lives on another node. The server
  // enforces it too; this keeps the offer honest.
  const guestByVmid = useMemo(
    () => new Map((guests ?? []).map((g) => [g.vmid, g])),
    [guests],
  );
  function blockedBy(item: StorageContentItem): string | null {
    if (!isDiskImage(item)) return null;
    if (guests === undefined) return "Checking which guests exist.";
    const guest = guestByVmid.get(item.vmid ?? 0);
    if (!guest || (!shared && guest.node_id !== nodeId)) return null;
    return `Guest ${String(guest.vmid)} exists. Remove the disk from its Hardware/Resources tab.`;
  }
  const deletable = items.filter((i) => blockedBy(i) === null);

  // Drop selections that no longer exist in items (e.g. after a delete or
  // when the parent re-tabs), or that the guest list has since blocked: a
  // blocked row has no checkbox to untick.
  useEffect(() => {
    setSelected((prev) => {
      const valid = new Set(deletable.map((i) => i.volid));
      let changed = false;
      const next = new Set<string>();
      for (const v of prev) {
        if (valid.has(v)) next.add(v);
        else changed = true;
      }
      return changed ? next : prev;
    });
    // deletable is rebuilt each render; its inputs are these.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [items, guests, shared, nodeId]);

  function toggleAll() {
    if (selected.size === deletable.length) setSelected(new Set());
    else setSelected(new Set(deletable.map((i) => i.volid)));
  }

  function toggleRow(volid: string) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(volid)) next.delete(volid);
      else next.add(volid);
      return next;
    });
  }

  function handleDelete(volid: string) {
    const item = items.find((i) => i.volid === volid);
    if (item && isDiskImage(item)) {
      setTypedTarget({ volids: [volid], vmids: [item.vmid ?? 0] });
      return;
    }
    if (!confirm(`Delete ${volid}?`)) return;
    runDelete(volid);
  }

  function runDelete(volid: string) {
    setDeletingVolid(volid);
    deleteMutation.mutate(
      { clusterId, storageId, volume: volid },
      {
        onSuccess: (data) => {
          if (data.upid) {
            void queryClient.invalidateQueries({
              queryKey: ["recent-activity"],
            });
          }
        },
        onSettled: () => {
          setDeletingVolid(null);
        },
      },
    );
  }

  function handleBulkDelete() {
    const volids = Array.from(selected);
    if (volids.length === 0) return;
    const vmids = [
      ...new Set(
        items
          .filter((i) => selected.has(i.volid) && isDiskImage(i))
          .map((i) => i.vmid ?? 0),
      ),
    ].sort((a, b) => a - b);
    if (vmids.length > 0) {
      setTypedTarget({ volids, vmids });
      return;
    }
    if (
      !confirm(
        `Delete ${String(volids.length)} ${volids.length === 1 ? "item" : "items"}?\n\nThis cannot be undone.`,
      )
    ) {
      return;
    }
    void runBulkDelete(volids);
  }

  async function runBulkDelete(volids: string[]) {
    setBulkDeleting(true);
    setBulkProgress({ done: 0, failed: 0 });

    // The session that chose these volumes. The loop outlives the table, and a
    // sign-out with it: once that session has ended, nothing more is deleted
    // for it — each is a volume gone for good, and the request would carry
    // whoever signs in next's token.
    const ended = sessionScope();

    let done = 0;
    let failed = 0;
    for (const volid of volids) {
      if (ended()) break;
      try {
        await deleteMutation.mutateAsync({
          clusterId,
          storageId,
          volume: volid,
        });
        done += 1;
      } catch {
        failed += 1;
      }
      setBulkProgress({ done, failed });
    }
    setBulkDeleting(false);
    setSelected(new Set());
    void queryClient.invalidateQueries({ queryKey: ["recent-activity"] });
  }

  if (items.length === 0) {
    return (
      <p className="px-[18px] py-8 text-center text-sm text-muted-foreground">
        {emptyText}
      </p>
    );
  }

  const allSelected =
    deletable.length > 0 && selected.size === deletable.length;
  const someSelected = selected.size > 0 && !allSelected;

  return (
    <div>
      {selected.size > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-y bg-primary/[0.06] px-[18px] py-2 text-sm">
          <span>
            {selected.size} {selected.size === 1 ? "item" : "items"} selected
            {bulkProgress && bulkDeleting
              ? `, deleting ${String(bulkProgress.done + bulkProgress.failed + 1)} of ${String(selected.size)}`
              : ""}
          </span>
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                setSelected(new Set());
              }}
              disabled={bulkDeleting}
            >
              Clear
            </Button>
            <Button
              size="sm"
              variant="destructive"
              onClick={handleBulkDelete}
              disabled={bulkDeleting}
            >
              <Trash2 className="mr-1.5 h-3.5 w-3.5" />
              Delete selected
            </Button>
          </div>
        </div>
      )}

      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className="w-10">
              {canDelete && (
                <Checkbox
                  checked={
                    allSelected ? true : someSelected ? "indeterminate" : false
                  }
                  onCheckedChange={toggleAll}
                  aria-label="Select all items"
                />
              )}
            </TableHead>
            <TableHead>Volume</TableHead>
            <TableHead className="hidden md:table-cell">Kind</TableHead>
            <TableHead className="hidden md:table-cell">Format</TableHead>
            <TableHead className="text-right">Size</TableHead>
            <TableHead className="hidden md:table-cell">Created</TableHead>
            {pbs && (
              <>
                <TableHead className="hidden md:table-cell">
                  Encrypted
                </TableHead>
                <TableHead className="hidden md:table-cell">
                  Verify state
                </TableHead>
              </>
            )}
            <TableHead className="hidden md:table-cell">Guest</TableHead>
            <TableHead className="w-12" />
          </TableRow>
        </TableHeader>
        <TableBody>
          {items.map((item) => (
            <TableRow
              key={item.volid}
              data-state={selected.has(item.volid) ? "selected" : undefined}
            >
              <TableCell>
                {canDelete && blockedBy(item) === null && (
                  <Checkbox
                    checked={selected.has(item.volid)}
                    onCheckedChange={() => {
                      toggleRow(item.volid);
                    }}
                    aria-label={`Select ${item.volid}`}
                  />
                )}
              </TableCell>
              <TableCell className="max-w-[28rem]">
                <div className="flex items-center gap-1.5">
                  <div
                    className="font-mono text-[12.5px] [overflow-wrap:anywhere] md:truncate"
                    title={item.volid}
                  >
                    {item.volid}
                  </div>
                  {item.protected && (
                    <ShieldCheck
                      className="h-3.5 w-3.5 shrink-0 text-muted-foreground"
                      role="img"
                      aria-label="Protected"
                    />
                  )}
                </div>
                {item.notes && (
                  <div
                    className="text-[12.5px] text-muted-foreground md:truncate"
                    title={item.notes}
                  >
                    {item.notes}
                  </div>
                )}
                {/* A phone has no room for these as columns. */}
                <div className="mt-0.5 text-[12.5px] text-muted-foreground md:hidden">
                  {[
                    volumeKindName(item),
                    item.format,
                    ...(item.ctime === 0 ? [] : [formatDate(item.ctime)]),
                    ...(item.vmid ? [`guest ${String(item.vmid)}`] : []),
                  ].join(", ")}
                </div>
              </TableCell>
              <TableCell className="hidden whitespace-nowrap md:table-cell">
                {volumeKindName(item)}
              </TableCell>
              <TableCell className="hidden text-muted-foreground md:table-cell">
                {item.format}
              </TableCell>
              <TableCell className="whitespace-nowrap text-right tabular-nums">
                {volumeSizeText(item)}
              </TableCell>
              <TableCell className="hidden whitespace-nowrap text-muted-foreground md:table-cell">
                <DateTime value={item.ctime * 1000} />
              </TableCell>
              {pbs && (
                <>
                  <TableCell
                    className="hidden text-muted-foreground md:table-cell"
                    title={fingerprintTip(item)}
                  >
                    {item.content === "backup"
                      ? item.encrypted
                        ? "Yes"
                        : "No"
                      : "—"}
                  </TableCell>
                  <TableCell
                    className="hidden text-muted-foreground md:table-cell"
                    title={verifyTip(item).tip}
                  >
                    {item.content === "backup"
                      ? verifyStateText(item.verify_state)
                      : "—"}
                    {item.content === "backup" && verifyTip(item).stale && (
                      <AlertTriangle
                        aria-label="Verified over 30 days ago"
                        className="ml-1 inline h-3.5 w-3.5 text-amber-500"
                      />
                    )}
                  </TableCell>
                </>
              )}
              <TableCell className="hidden tabular-nums text-muted-foreground md:table-cell">
                {item.vmid ? item.vmid : "—"}
              </TableCell>
              <TableCell>
                {canDelete && blockedBy(item) !== null && (
                  <span className="block max-w-40 text-right text-xs text-muted-foreground">
                    {blockedBy(item)}
                  </span>
                )}
                {canDelete && blockedBy(item) === null && (
                  <div className="flex items-center justify-end">
                    <Button
                      aria-label={`Delete ${item.volid}`}
                      variant="ghost"
                      size="icon"
                      className="h-7 w-7 text-muted-foreground hover:text-destructive"
                      onClick={() => {
                        handleDelete(item.volid);
                      }}
                      disabled={deletingVolid === item.volid || bulkDeleting}
                    >
                      <Trash2 className="h-4 w-4" />
                    </Button>
                  </div>
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <TypeToConfirmDialog
        target={typedTarget}
        onClose={() => {
          setTypedTarget(null);
        }}
        onConfirm={(target) => {
          setTypedTarget(null);
          const [only] = target.volids;
          if (target.volids.length === 1 && only !== undefined) runDelete(only);
          else void runBulkDelete(target.volids);
        }}
        title={(t) =>
          t.volids.length === 1
            ? "Delete this disk image?"
            : `Delete ${String(t.volids.length)} items?`
        }
        description={(t) =>
          `${t.volids.join(", ")} will be deleted for good. Disk images belong to VMID ${t.vmids.join(", ")}.`
        }
        name={(t) => t.vmids.join(", ")}
        confirmLabel="Delete"
      />
    </div>
  );
}
