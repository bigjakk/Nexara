import { useState } from "react";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { describeError } from "@/lib/api-error";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useTranslation } from "react-i18next";
import {
  useCephCrushRules,
  useCephPoolStatus,
  useUpdateCephPool,
} from "../api/ceph-queries";
import {
  changedPoolOptions,
  checkPoolForm,
  poolFormFromStatus,
  type PoolForm,
} from "../lib/pool-options";
import type { CephPool, CephPoolStatus } from "../types/ceph";
import { PoolOptionFields } from "./PoolOptionFields";

interface PoolEditDialogProps {
  clusterId: string;
  pool: CephPool;
  onClose: () => void;
}

/**
 * Proxmox's pool Edit window (ceph/Pool.js): it reads the pool's status as it
 * opens and sends only what changed against that read.
 */
export function PoolEditDialog({
  clusterId,
  pool,
  onClose,
}: PoolEditDialogProps) {
  const status = useCephPoolStatus(clusterId, pool.pool_name);
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>Edit pool {pool.pool_name}</DialogTitle>
        </DialogHeader>
        {status.isPending && <Skeleton className="h-48 w-full" />}
        {status.isError && (
          <p className="text-sm text-destructive">
            {describeError(status.error) || "Couldn't read the pool."}
          </p>
        )}
        {status.data !== undefined && (
          <PoolEditForm
            clusterId={clusterId}
            pool={pool}
            status={status.data}
            onClose={onClose}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function PoolEditForm({
  clusterId,
  pool,
  status,
  onClose,
}: {
  clusterId: string;
  pool: CephPool;
  status: CephPoolStatus;
  onClose: () => void;
}) {
  const { t } = useTranslation("ceph");
  // The read the dialog opened with: a later refetch must not move the base
  // the change is worked out against.
  const [was] = useState(() => poolFormFromStatus(status));
  const [form, setForm] = useState<PoolForm>(was);
  const [error, setError] = useState<string | null>(null);
  const rules = useCephCrushRules(clusterId);
  const update = useUpdateCephPool();
  const settle = useSaveOutcome();

  const erasure = pool.type === "erasure";
  const errors = checkPoolForm(form, erasure, was);
  const body = changedPoolOptions(was, form, erasure);
  const unchanged = Object.keys(body).length === 0;
  const invalid = Object.keys(errors).length > 0;

  function save() {
    setError(null);
    settle(update.mutateAsync({ clusterId, poolName: pool.pool_name, body }), {
      action: t("poolEditDialogActions.savingPoolName", {
        name: pool.pool_name,
      }),
      onSuccess: onClose,
      onError: (err) => {
        setError(describeError(err) || "Saving the pool failed.");
      },
    });
  }

  return (
    <>
      <div className="space-y-4">
        <PoolOptionFields
          idPrefix="ceph-pool-edit"
          form={form}
          onChange={setForm}
          errors={errors}
          erasure={erasure}
          rules={(rules.data ?? []).map((r) => r.name)}
        />
        {erasure && (
          <p className="text-xs text-muted-foreground">
            An erasure-coded pool takes its size and rule from its profile.
          </p>
        )}
        {error !== null && <p className="text-sm text-destructive">{error}</p>}
      </div>
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button
          onClick={save}
          disabled={unchanged || invalid || update.isPending}
          title={unchanged ? "No changes to save" : undefined}
        >
          {update.isPending ? "Saving..." : "Save"}
        </Button>
      </DialogFooter>
    </>
  );
}
