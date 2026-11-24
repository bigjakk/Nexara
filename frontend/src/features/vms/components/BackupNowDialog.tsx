import { useState, useMemo } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { useTriggerBackup } from "@/features/backup/api/backup-queries";
import { useClusterStorage } from "@/features/clusters/api/cluster-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { TaskProgressBanner } from "./TaskProgressBanner";
import { Loader2 } from "lucide-react";

/**
 * A vzdump backup of one guest to any storage that holds backups, PBS or not.
 * Opened from the guest's Backups tab, above the providers' panels, because it
 * writes to whichever the operator picks.
 */
interface BackupNowDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  clusterId: string;
  nodeName: string;
  vmid: number;
  kind: "vm" | "ct";
}

export function BackupNowDialog({
  open,
  onOpenChange,
  clusterId,
  nodeName,
  vmid,
  kind,
}: BackupNowDialogProps) {
  const { t } = useTranslation("backup");
  const [storage, setStorage] = useState("");
  const [mode, setMode] = useState("snapshot");
  const [compress, setCompress] = useState("zstd");
  const [prune, setPrune] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [backupUpid, setBackupUpid] = useState<string | null>(null);

  const storageQuery = useClusterStorage(clusterId);
  const allStorage = useMemo(
    () => storageQuery.data ?? [],
    [storageQuery.data],
  );

  // Deduplicate shared storage, only show backup-capable storage
  // Sort: PBS first (recommended), then others
  const backupStorage = useMemo(() => {
    const seen = new Set<string>();
    const filtered = allStorage.filter((s) => {
      if (!s.active || !s.enabled) return false;
      if (!s.content.includes("backup")) return false;
      if (seen.has(s.storage)) return false;
      seen.add(s.storage);
      return true;
    });
    // PBS storage first
    return filtered.sort((a, b) => {
      if (a.type === "pbs" && b.type !== "pbs") return -1;
      if (a.type !== "pbs" && b.type === "pbs") return 1;
      return a.storage.localeCompare(b.storage);
    });
  }, [allStorage]);

  // Auto-select first PBS storage, or first backup storage
  const defaultStorage = useMemo(() => {
    const pbs = backupStorage.find((s) => s.type === "pbs");
    if (pbs) return pbs.storage;
    return backupStorage[0]?.storage ?? "";
  }, [backupStorage]);

  // Set storage to default when dialog opens
  const effectiveStorage = storage || defaultStorage;

  const triggerBackup = useTriggerBackup();
  // The dialog shows a failure itself (the hook opts out of the app's toast),
  // and one that lands after it was closed is toasted instead.
  const settle = useSaveOutcome(open);

  const handleBackup = () => {
    if (!effectiveStorage || !nodeName) return;
    setError(null);
    settle(
      triggerBackup.mutateAsync({
        clusterId,
        body: {
          vmid: String(vmid),
          node: nodeName,
          storage: effectiveStorage,
          mode,
          compress,
          // Always sent: omitted, vzdump prunes by the storage's retention policy.
          remove: prune,
        },
      }),
      {
        action: t("guestBackupNowAction", {
          vmid: String(vmid),
          storage: effectiveStorage,
        }),
        onSuccess: (data) => {
          setError(null);
          setBackupUpid(data.upid);
        },
        onError: (err) => {
          setError(describeError(err) || "Backup failed");
        },
      },
    );
  };

  const handleClose = (v: boolean) => {
    onOpenChange(v);
    if (!v) {
      setError(null);
      setBackupUpid(null);
      setStorage("");
      setPrune(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Back up now</DialogTitle>
          <DialogDescription>
            Start a vzdump backup of {kind.toUpperCase()} {String(vmid)} on{" "}
            {nodeName}.
          </DialogDescription>
        </DialogHeader>

        {backupUpid ? (
          <>
            <div className="py-2">
              <TaskProgressBanner
                clusterId={clusterId}
                upid={backupUpid}
                description={`Backing up ${kind}/${String(vmid)}`}
              />
            </div>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => {
                  handleClose(false);
                }}
              >
                Close
              </Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <div className="space-y-4 py-2">
              <div className="space-y-2">
                <Label>Storage</Label>
                <select
                  className="w-full rounded-md border bg-background px-3 py-2 text-sm"
                  value={effectiveStorage}
                  onChange={(e) => {
                    setStorage(e.target.value);
                  }}
                >
                  {backupStorage.length === 0 && (
                    <option value="">No backup storage available</option>
                  )}
                  {backupStorage.map((s) => (
                    <option key={s.storage} value={s.storage}>
                      {s.storage} ({s.type})
                      {s.type === "pbs" ? " - Recommended" : ""}
                    </option>
                  ))}
                </select>
                {backupStorage.some((s) => s.type === "pbs") &&
                  effectiveStorage &&
                  (() => {
                    const selected = backupStorage.find(
                      (s) => s.storage === effectiveStorage,
                    );
                    if (selected?.type === "pbs") {
                      return (
                        <p className="text-xs text-muted-foreground">
                          PBS storage provides deduplication and incremental
                          backups.
                        </p>
                      );
                    }
                    return (
                      <p className="text-xs text-muted-foreground">
                        A PBS storage is available. Consider using it for
                        deduplication and incremental backups.
                      </p>
                    );
                  })()}
              </div>

              <div className="space-y-2">
                <Label>Mode</Label>
                <select
                  className="w-full rounded-md border bg-background px-3 py-2 text-sm"
                  value={mode}
                  onChange={(e) => {
                    setMode(e.target.value);
                  }}
                >
                  <option value="snapshot">Snapshot</option>
                  <option value="suspend">Suspend</option>
                  <option value="stop">Stop</option>
                </select>
              </div>

              <div className="space-y-2">
                <Label>Compression</Label>
                <select
                  className="w-full rounded-md border bg-background px-3 py-2 text-sm"
                  value={compress}
                  onChange={(e) => {
                    setCompress(e.target.value);
                  }}
                >
                  <option value="zstd">ZSTD (recommended)</option>
                  <option value="lzo">LZO</option>
                  <option value="gzip">GZIP</option>
                  <option value="0">None</option>
                </select>
              </div>

              <div className="space-y-1">
                <label className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={prune}
                    onChange={(e) => {
                      setPrune(e.target.checked);
                    }}
                    className="rounded"
                  />
                  {t("guestBackupNowPrune")}
                </label>
                <p className="text-xs text-muted-foreground">
                  {t("guestBackupNowPruneHint")}
                </p>
              </div>

              {error && <p className="text-sm text-destructive">{error}</p>}
            </div>

            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => {
                  handleClose(false);
                }}
              >
                Cancel
              </Button>
              <Button
                onClick={handleBackup}
                disabled={
                  triggerBackup.isPending || !effectiveStorage || !nodeName
                }
              >
                {triggerBackup.isPending ? (
                  <>
                    <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                    Starting...
                  </>
                ) : (
                  "Start backup"
                )}
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
