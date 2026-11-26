import { useId, useState } from "react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import { ConfirmNameField } from "@/components/TypeToConfirmDialog";
import { describeError } from "@/lib/api-error";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useTranslation } from "react-i18next";
import { useDeleteCephPool } from "../api/ceph-queries";
import { storageAllocateHint } from "../lib/pool-options";

interface PoolDeleteDialogProps {
  clusterId: string;
  poolName: string;
  open: boolean;
  onClose: () => void;
}

/**
 * Proxmox's pool Destroy (ceph/Pool.js): the name typed, and the storages that
 * use the pool removed with it, as Proxmox's always does (remove_storages=1).
 * Proxmox refuses inside its task while such a storage holds disks.
 */
export function PoolDeleteDialog({
  clusterId,
  poolName,
  open,
  onClose,
}: PoolDeleteDialogProps) {
  const { t } = useTranslation("ceph");
  const id = useId();
  const [typed, setTyped] = useState("");
  const [removeStorages, setRemoveStorages] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const deletePool = useDeleteCephPool();
  const settle = useSaveOutcome();

  function handleDelete() {
    setError(null);
    settle(deletePool.mutateAsync({ clusterId, poolName, removeStorages }), {
      action: t("poolDeleteDialogActions.destroyingPoolName", {
        name: poolName,
      }),
      onSuccess: onClose,
      onError: (err) => {
        const hint = removeStorages
          ? storageAllocateHint(err, "Also remove the storages")
          : undefined;
        setError(
          [describeError(err) || "Destroying the pool failed.", hint]
            .filter(Boolean)
            .join(" "),
        );
      },
    });
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(v: boolean) => {
        if (!v) onClose();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Destroy pool {poolName}?</DialogTitle>
          <DialogDescription>
            This permanently deletes the Ceph pool and all data stored in it.
            This action cannot be undone.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <div className="flex items-center gap-2">
            <Checkbox
              id={`${id}-storages`}
              checked={removeStorages}
              onCheckedChange={(checked) => {
                setRemoveStorages(checked === true);
              }}
            />
            <Label htmlFor={`${id}-storages`} className="text-sm font-normal">
              Also remove the storages that use this pool
            </Label>
          </div>
          <ConfirmNameField
            id={id}
            name={poolName}
            value={typed}
            onChange={setTyped}
          />
          {error !== null && (
            <p className="text-sm text-destructive">{error}</p>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button
            variant="destructive"
            onClick={handleDelete}
            disabled={typed !== poolName || deletePool.isPending}
          >
            {deletePool.isPending ? "Destroying..." : "Destroy pool"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
