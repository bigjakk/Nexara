import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { describeError } from "@/lib/api-error";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { CPUFlagsField } from "@/features/vms/components/hardware/CPUFlagsField";
import { useClusterNodes, useCPUModels } from "../api/cluster-queries";
import {
  useCreateCustomCPUModel,
  useUpdateCustomCPUModel,
} from "../api/cpu-model-queries";
import {
  type CustomCPUModel,
  bareModelName,
  checkModelValues,
  modelCreateBody,
  modelUpdateBody,
  modelValuesOf,
  newModelValues,
} from "../lib/cpu-model-form";

/** A new model, or an existing one as the listing returned it (its digest pins the save). */
export type CPUModelTarget =
  { mode: "create" } | { mode: "edit"; model: CustomCPUModel };

/**
 * Add or edit a custom CPU model, as Proxmox's CPU Type editor does: a name, the
 * base model, Hyper-V vendor, Hide Hypervisor, Physical Address Bits and every
 * CPU flag. An edit sends what changed. Mounted only while open.
 */
export function CustomCPUModelDialog({
  clusterId,
  target,
  onClose,
}: {
  clusterId: string;
  target: CPUModelTarget;
  onClose: () => void;
}) {
  const editing = target.mode === "edit";
  const create = useCreateCustomCPUModel(clusterId);
  const update = useUpdateCustomCPUModel(clusterId);
  const settle = useSaveOutcome();
  // The base models are the ones a node offers; Proxmox's editor hides the
  // custom and abstract ones too.
  const node = useClusterNodes(clusterId).data?.[0]?.name ?? "";
  const models = useCPUModels(clusterId, node).data ?? [];
  const bases = models.filter((m) => !m.custom && !m.abstract);

  const [values, setValues] = useState(() =>
    target.mode === "edit" ? modelValuesOf(target.model) : newModelValues(),
  );
  const [errors, setErrors] = useState<ReturnType<typeof checkModelValues>>({});
  const [failure, setFailure] = useState<string | null>(null);
  const pending = create.isPending || update.isPending;
  const set = (patch: Partial<typeof values>) => {
    setValues((v) => ({ ...v, ...patch }));
  };

  const save = () => {
    if (pending) return;
    const found = checkModelValues(values, !editing);
    setErrors(found);
    if (Object.keys(found).length > 0) return;
    setFailure(null);
    if (target.mode === "edit") {
      const body = modelUpdateBody(target.model, values);
      if (body === null) {
        onClose();
        return;
      }
      settle<unknown>(
        update.mutateAsync({ cputype: target.model.cputype, body }),
        {
          action: `Saving CPU model ${values.name}`,
          onSuccess: onClose,
          onError: (err) => {
            setFailure(describeError(err));
          },
        },
      );
      return;
    }
    settle<unknown>(create.mutateAsync(modelCreateBody(values)), {
      action: `Adding CPU model ${values.name.trim()}`,
      onSuccess: onClose,
      onError: (err) => {
        setFailure(describeError(err));
      },
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {target.mode === "edit"
              ? `Edit CPU model ${bareModelName(target.model.cputype)}`
              : "Add a custom CPU model"}
          </DialogTitle>
          <DialogDescription>
            A VM uses it as the CPU type custom-&lt;name&gt;; a change reaches a
            running VM at its next start.
          </DialogDescription>
        </DialogHeader>
        <form
          id="cpu-model-form"
          className="grid gap-4 sm:grid-cols-2"
          onSubmit={(e) => {
            e.preventDefault();
            save();
          }}
        >
          <div className="space-y-1.5">
            <Label htmlFor="cpu-model-name">Name</Label>
            {editing ? (
              <p id="cpu-model-name" className="py-1.5 text-sm">
                {values.name}
              </p>
            ) : (
              <Input
                id="cpu-model-name"
                value={values.name}
                maxLength={47}
                aria-invalid={errors.name !== undefined}
                onChange={(e) => {
                  set({ name: e.target.value });
                }}
              />
            )}
            {errors.name !== undefined && (
              <p className="text-xs text-destructive">{errors.name}</p>
            )}
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="cpu-model-base">Base model</Label>
            <Input
              id="cpu-model-base"
              list="cpu-model-bases"
              value={values.reportedModel}
              aria-invalid={errors.reportedModel !== undefined}
              onChange={(e) => {
                set({ reportedModel: e.target.value });
              }}
            />
            <datalist id="cpu-model-bases">
              {bases.map((m) => (
                <option key={m.name} value={m.name} />
              ))}
            </datalist>
            {errors.reportedModel !== undefined && (
              <p className="text-xs text-destructive">{errors.reportedModel}</p>
            )}
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="cpu-model-hv">Hyper-V vendor</Label>
            <Input
              id="cpu-model-hv"
              value={values.hvVendorId}
              maxLength={12}
              placeholder="None"
              aria-invalid={errors.hvVendorId !== undefined}
              onChange={(e) => {
                set({ hvVendorId: e.target.value });
              }}
            />
            {errors.hvVendorId !== undefined && (
              <p className="text-xs text-destructive">{errors.hvVendorId}</p>
            )}
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="cpu-model-bits">Physical address bits</Label>
            <Input
              id="cpu-model-bits"
              value={values.physBits}
              placeholder="Default (8-64 or host)"
              aria-invalid={errors.physBits !== undefined}
              onChange={(e) => {
                set({ physBits: e.target.value.trim() });
              }}
            />
            <p className="text-xs text-muted-foreground">
              Live migration fails to hosts whose CPU supports fewer bits.
            </p>
            {errors.physBits !== undefined && (
              <p className="text-xs text-destructive">{errors.physBits}</p>
            )}
          </div>
          <div className="flex items-center gap-2 sm:col-span-2">
            <Checkbox
              id="cpu-model-hidden"
              checked={values.hidden}
              onCheckedChange={(v) => {
                set({ hidden: v === true });
              }}
            />
            <Label htmlFor="cpu-model-hidden">Hide hypervisor</Label>
          </div>
          <div className="sm:col-span-2">
            <CPUFlagsField
              allFlags
              clusterId={clusterId}
              nodeName=""
              states={values.flags}
              onChange={(flags) => {
                set({ flags });
              }}
              knownNames={Object.keys(values.flags)}
            />
          </div>
        </form>
        {failure !== null && (
          <p role="alert" className="text-sm text-destructive">
            {failure}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form="cpu-model-form" disabled={pending}>
            {pending ? "Saving…" : editing ? "Save" : "Add"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
