import { useState } from "react";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Input } from "@/components/ui/input";
import {
  useResizeDisk,
  useMoveDisk,
  useVM,
} from "@/features/vms/api/vm-queries";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { useNodeStorageFormats } from "@/features/storage/api/storage-queries";
import { STORAGE_TYPE_LABELS } from "@/features/storage/types/storage";
import type { StorageType } from "@/features/storage/types/storage";
import { DiskMoveOptions } from "@/features/storage/components/DiskMoveOptions";
import {
  parseBwlimit,
  resolveDiskFormat,
} from "@/features/storage/lib/disk-move";
import { useTaskLogStore } from "@/stores/task-log-store";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useTranslation } from "react-i18next";

// --- Resize Disk Dialog ---

interface ResizeDiskDialogProps {
  clusterId: string;
  vmId: string;
  diskName: string;
}

export function ResizeDiskDialog({
  clusterId,
  vmId,
  diskName,
}: ResizeDiskDialogProps) {
  const { t } = useTranslation("storage");
  const [open, setOpen] = useState(false);
  const [size, setSize] = useState("");
  const resizeMutation = useResizeDisk();
  const settle = useSaveOutcome(open);

  function handleResize() {
    if (!size) return;
    settle(
      resizeMutation.mutateAsync({ clusterId, vmId, disk: diskName, size }),
      {
        action: t("diskActionsActions.resizingDiskDiskName", { diskName }),
        onSuccess: () => {
          setOpen(false);
          setSize("");
        },
        // The dialog stays mounted while closed: put the size away too.
        onLateSuccess: (_result, now) => {
          if (!now.open) setSize("");
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm" variant="outline">
          Resize
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Resize disk {diskName}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="resize-size">New size (e.g. +10G or 50G)</Label>
            <Input
              id="resize-size"
              value={size}
              onChange={(e) => {
                setSize(e.target.value);
              }}
              placeholder="+10G"
            />
          </div>
          <Button
            onClick={handleResize}
            disabled={!size || resizeMutation.isPending}
            className="w-full"
          >
            {resizeMutation.isPending ? "Resizing..." : "Resize"}
          </Button>
          {resizeMutation.isError && (
            <p className="text-sm text-destructive">
              {resizeMutation.error instanceof Error
                ? resizeMutation.error.message
                : "Resize failed"}
            </p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

// --- Move Disk Dialog ---

/** A candidate target storage. `type` drives whether a format can be chosen. */
export interface MoveDiskStorageOption {
  storage: string;
  type: string;
}

interface MoveDiskDialogProps {
  clusterId: string;
  vmId: string;
  diskName: string;
  storageOptions: MoveDiskStorageOption[];
  currentStorage?: string;
  currentFormat?: string;
}

export function MoveDiskDialog({
  clusterId,
  vmId,
  diskName,
  storageOptions,
  currentStorage,
  currentFormat,
}: MoveDiskDialogProps) {
  const { t } = useTranslation("storage");
  const [open, setOpen] = useState(false);
  const [targetStorage, setTargetStorage] = useState("");
  // null = untouched, so the source format is used; "" is an explicit "let the
  // target storage decide".
  const [format, setFormat] = useState<string | null>(null);
  // Off by default, matching Proxmox: the source is kept as an unused disk on
  // the guest so the move can be undone by hand.
  const [deleteOriginal, setDeleteOriginal] = useState(false);
  const [bwlimit, setBwlimit] = useState("");
  const moveMutation = useMoveDisk();
  const settle = useSaveOutcome(open);
  const setFocusedTask = useTaskLogStore((s) => s.setFocusedTask);
  // The formats each store on the VM's node takes, as Proxmox's Move disk
  // reads them; while they are not known, a store's type decides. Read only
  // while open: the Hardware tab mounts a dialog per disk.
  const vmQuery = useVM(clusterId, open ? vmId : "", "vm");
  const nodesQuery = useClusterNodes(open ? clusterId : "");
  const nodeName =
    nodesQuery.data?.find((n) => n.id === vmQuery.data?.node_id)?.name ?? "";
  const nodeStorage = useNodeStorageFormats(
    clusterId,
    nodeName,
    "images",
    open,
  );

  // Proxmox rejects moving a disk onto the storage it already lives on.
  const filteredOptions = currentStorage
    ? storageOptions.filter((s) => s.storage !== currentStorage)
    : storageOptions;

  const target = filteredOptions.find((s) => s.storage === targetStorage);
  const targetFormats = nodeStorage.data?.find(
    (s) => s.storage === targetStorage,
  )?.formats;
  const { value: bwlimitKib, invalid: bwlimitInvalid } = parseBwlimit(bwlimit);

  function reset() {
    setTargetStorage("");
    setFormat(null);
    setDeleteOriginal(false);
    setBwlimit("");
  }

  function handleMove() {
    if (!targetStorage || bwlimitInvalid) return;
    const focus = (data: { upid: string }) => {
      if (data.upid) {
        setFocusedTask({
          clusterId,
          upid: data.upid,
          description: `Move disk ${diskName} → ${targetStorage}`,
        });
      }
    };
    settle(
      moveMutation.mutateAsync({
        clusterId,
        vmId,
        disk: diskName,
        storage: targetStorage,
        deleteOriginal,
        format: resolveDiskFormat(
          format,
          currentFormat,
          target?.type,
          targetFormats,
        ),
        bwlimitKib,
      }),
      {
        action: t("diskActionsActions.movingDiskDiskNameToTargetStorage", {
          diskName,
          targetStorage,
        }),
        onSuccess: (data) => {
          focus(data);
          setOpen(false);
          reset();
        },
        // The dialog stays mounted while closed: follow the task and put the
        // form away as onSuccess would have.
        onLateSuccess: (data, now) => {
          focus(data);
          if (!now.open) reset();
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm" variant="outline">
          Move
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Move disk {diskName}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          {currentStorage && (
            <p className="text-sm text-muted-foreground">
              Currently on{" "}
              <span className="font-mono font-medium">{currentStorage}</span>
              {currentFormat && (
                <>
                  {" "}
                  as{" "}
                  <span className="font-mono font-medium">{currentFormat}</span>
                </>
              )}
            </p>
          )}
          <div className="space-y-2">
            <Label htmlFor="target-storage">Target storage</Label>
            <select
              id="target-storage"
              className="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring"
              value={targetStorage}
              onChange={(e) => {
                setTargetStorage(e.target.value);
              }}
            >
              <option value="">Select storage...</option>
              {filteredOptions.map((s) => (
                <option key={s.storage} value={s.storage}>
                  {s.storage}
                  {STORAGE_TYPE_LABELS[s.type as StorageType]
                    ? ` (${STORAGE_TYPE_LABELS[s.type as StorageType]})`
                    : ""}
                </option>
              ))}
            </select>
          </div>
          <DiskMoveOptions
            idPrefix="move-disk"
            targetStorageType={target?.type}
            targetFormats={targetFormats}
            sourceFormat={currentFormat}
            format={format}
            onFormatChange={setFormat}
            bwlimit={bwlimit}
            onBwlimitChange={setBwlimit}
            deleteSource={deleteOriginal}
            onDeleteSourceChange={setDeleteOriginal}
            keptHint="The source volume is kept as an unused disk on this VM. Remove it later to reclaim the space."
          />
          {/* The hardware panel, which opens this, re-reads every field and
              drops what it has staged when the configuration it shows
              changes, as this move's does when it finishes. */}
          <p className="text-sm text-amber-700 dark:text-amber-400">
            When the move finishes this VM&apos;s configuration reloads, and
            unsaved changes in this panel are discarded. Save first to keep
            them.
          </p>
          <Button
            onClick={handleMove}
            disabled={
              !targetStorage || bwlimitInvalid || moveMutation.isPending
            }
            className="w-full"
          >
            {moveMutation.isPending ? "Moving disk..." : "Move disk"}
          </Button>
          {moveMutation.isError && (
            <p className="text-sm text-destructive">
              {moveMutation.error instanceof Error
                ? moveMutation.error.message
                : "Move failed"}
            </p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
