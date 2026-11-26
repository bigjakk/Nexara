import { useState } from "react";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Plus } from "lucide-react";
import { PGCalculator } from "./PGCalculator";
import { PoolOptionFields } from "./PoolOptionFields";
import {
  useCephCrushRules,
  useCephPoolDefaults,
  useCreateCephPool,
} from "../api/ceph-queries";
import {
  checkPoolForm,
  checkStorageID,
  createPoolRequest,
  newPoolForm,
  storageAllocateHint,
  type PoolForm,
} from "../lib/pool-options";
import type { CephPoolDefaults } from "../types/ceph";
import { describeError } from "@/lib/api-error";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePermissions } from "@/hooks/usePermissions";
import { useTranslation } from "react-i18next";

interface PoolCreateDialogProps {
  clusterId: string;
  osdCount: number;
}

/**
 * Proxmox's pool Create window (ceph/Pool.js): Size and Min. Size from the
 * cluster's defaults, the autoscaler on, Add as Storage ticked and the first
 * CRUSH rule, with the advanced fields beside them.
 */
export function PoolCreateDialog({
  clusterId,
  osdCount,
}: PoolCreateDialogProps) {
  const [open, setOpen] = useState(false);
  // Creating a pool takes manage:ceph on the cluster; without it there is no
  // Create pool at all.
  const canCreate = usePermissions().canManage("ceph");
  const defaults = useCephPoolDefaults(clusterId, open);

  if (!canCreate) return null;

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm">
          <Plus className="h-4 w-4" />
          Create pool
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[85vh] max-w-lg overflow-y-auto">
        <DialogHeader>
          <DialogTitle>Create Ceph pool</DialogTitle>
        </DialogHeader>
        {defaults.isPending ? (
          <Skeleton className="h-48 w-full" />
        ) : (
          <PoolCreateForm
            clusterId={clusterId}
            osdCount={osdCount}
            defaults={defaults.data}
            onClose={() => {
              setOpen(false);
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function PoolCreateForm({
  clusterId,
  osdCount,
  defaults,
  onClose,
}: {
  clusterId: string;
  osdCount: number;
  /** Undefined when the read failed: Proxmox's own 3 and 2 then. */
  defaults: CephPoolDefaults | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation("ceph");
  const [name, setName] = useState("");
  const [form, setForm] = useState<PoolForm>(() => newPoolForm(defaults));
  const [addStorage, setAddStorage] = useState(true);
  const [confirmOne, setConfirmOne] = useState<true | null>(null);
  const [error, setError] = useState<string | null>(null);
  const rules = useCephCrushRules(clusterId);
  const createPool = useCreateCephPool();
  const settle = useSaveOutcome();

  const ruleNames = (rules.data ?? []).map((r) => r.name);
  // Proxmox's rule picker starts on the first rule once they load.
  const shown: PoolForm = {
    ...form,
    crushRule: form.crushRule || (ruleNames[0] ?? ""),
  };
  const errors = checkPoolForm(shown, false);
  const nameError =
    name.trim() === ""
      ? undefined
      : addStorage
        ? checkStorageID(name.trim())
        : undefined;
  const ready =
    name.trim() !== "" &&
    nameError === undefined &&
    Object.keys(errors).length === 0;

  function create() {
    setError(null);
    settle(
      createPool.mutateAsync({
        clusterId,
        body: createPoolRequest(name.trim(), shown, addStorage),
      }),
      {
        action: t("poolCreateDialogActions.creatingPoolName", {
          name: name.trim(),
        }),
        onSuccess: onClose,
        onError: (err) => {
          const hint = addStorage
            ? storageAllocateHint(err, "Add as Storage")
            : undefined;
          setError(
            [describeError(err) || "Creating the pool failed.", hint]
              .filter(Boolean)
              .join(" "),
          );
        },
      },
    );
  }

  return (
    <>
      <div className="space-y-4">
        {defaults === undefined && (
          <p className="text-xs text-amber-600 dark:text-amber-500">
            Couldn&apos;t read the cluster&apos;s pool defaults; using 3 and 2.
          </p>
        )}
        <div className="space-y-1.5">
          <Label htmlFor="ceph-pool-name">Name</Label>
          <Input
            id="ceph-pool-name"
            value={name}
            onChange={(e) => {
              setName(e.target.value);
            }}
            placeholder="pool01"
          />
          {nameError !== undefined && (
            <p className="text-xs text-destructive">{nameError}</p>
          )}
        </div>
        <PoolOptionFields
          idPrefix="ceph-pool-create"
          form={shown}
          onChange={setForm}
          errors={errors}
          erasure={false}
          rules={ruleNames}
        />
        <div className="space-y-1.5">
          <div className="flex items-center gap-2">
            <Checkbox
              id="ceph-pool-add-storage"
              checked={addStorage}
              onCheckedChange={(checked) => {
                setAddStorage(checked === true);
              }}
            />
            <Label
              htmlFor="ceph-pool-add-storage"
              className="text-sm font-normal"
            >
              Add as Storage
            </Label>
          </div>
          <p className="text-xs text-muted-foreground">
            Adds an RBD storage of the same name for disk images and container
            volumes.
          </p>
        </div>
        <PGCalculator
          osdCount={osdCount}
          onPGNumChange={(pgNum) => {
            setForm((was) => ({ ...was, pgNum: String(pgNum) }));
          }}
        />
        {error !== null && <p className="text-sm text-destructive">{error}</p>}
      </div>
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button
          onClick={() => {
            // A min. size of 1 is allowed, after a second look.
            if (shown.minSize.trim() === "1") setConfirmOne(true);
            else create();
          }}
          disabled={!ready || createPool.isPending}
        >
          {createPool.isPending ? "Creating..." : "Create pool"}
        </Button>
      </DialogFooter>
      <ConfirmDeleteDialog
        target={confirmOne}
        onClose={() => {
          setConfirmOne(null);
        }}
        onConfirm={create}
        title={() => "Create the pool with a min. size of 1?"}
        description={() =>
          "Ceph then serves I/O from a single copy, and a failure of that copy can lose data."
        }
        confirmLabel="Create pool"
      />
    </>
  );
}
