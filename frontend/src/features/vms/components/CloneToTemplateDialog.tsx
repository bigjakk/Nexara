import { useEffect, useState } from "react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Field, NativeSelect } from "@/components/page/Field";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import {
  useCloneToTemplate,
  useClusterVMIDs,
  useSuggestedVMID,
} from "../api/vm-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { CloneOptionFields } from "./CloneSnapshotField";
import { useCloneSource } from "../lib/useCloneSource";
import { TaskProgressBanner } from "./TaskProgressBanner";
import type { ResourceKind } from "../types/vm";
import { useTranslation } from "react-i18next";

interface CloneToTemplateDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  sourceName: string;
  /** The guest's power state. A running container clones only from a snapshot. */
  status?: string;
}

export function CloneToTemplateDialog({
  open,
  onOpenChange,
  clusterId,
  resourceId,
  kind,
  sourceName,
  status,
}: CloneToTemplateDialogProps) {
  const { t } = useTranslation("vms");
  const { data: nodes } = useClusterNodes(clusterId);
  const source = useCloneSource(clusterId, resourceId, kind, open, status);
  const { data: usedVMIDs } = useClusterVMIDs(clusterId);
  const cloneToTemplateMutation = useCloneToTemplate();
  const settle = useSaveOutcome(open ? resourceId : null);

  const suggestedVMID = useSuggestedVMID(clusterId, open, usedVMIDs);

  const [upid, setUpid] = useState<string | null>(null);
  const [newId, setNewId] = useState("");
  const [name, setName] = useState("");
  const [target, setTarget] = useState("");

  useEffect(() => {
    if (open && newId === "" && suggestedVMID !== undefined) {
      setNewId(String(suggestedVMID));
    }
    if (open && name === "") {
      setName(`${sourceName}-template`);
    }
  }, [open, suggestedVMID, newId, name, sourceName]);

  const numericId = Number(newId);
  const isDuplicate = usedVMIDs ? usedVMIDs.has(numericId) : false;
  // As in CloneDialog: a node picked before the mode or snapshot changed may no
  // longer be one Proxmox clones to.
  const targetRefused = target !== "" && !source.nodeAllowed(target);
  const isValid = newId.length > 0 && numericId > 0 && !targetRefused;

  function handleSubmit(e: React.SyntheticEvent) {
    e.preventDefault();
    settle(
      cloneToTemplateMutation.mutateAsync({
        clusterId,
        resourceId,
        kind,
        body: {
          new_id: Number(newId),
          name,
          target,
          ...source.options,
        },
      }),
      {
        action: t("cloneToTemplateDialogActions.action", {
          sourceName,
        }),
        onSuccess: (data) => {
          setUpid(data.upid);
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  }

  function handleClose() {
    setUpid(null);
    setNewId("");
    setName("");
    setTarget("");
    source.reset();
    cloneToTemplateMutation.reset();
    onOpenChange(false);
  }

  const typeLabel = kind === "ct" ? "container" : "VM";

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Clone to template</DialogTitle>
          <DialogDescription>
            Clones <strong>{sourceName}</strong> and turns the copy into a
            read-only template. The {typeLabel} itself is not changed.
          </DialogDescription>
        </DialogHeader>

        {upid ? (
          <div className="space-y-3">
            <TaskProgressBanner
              clusterId={clusterId}
              upid={upid}
              onComplete={(success) => {
                // A failed task stays on the banner, which gives Proxmox's reason.
                if (success) handleClose();
              }}
              description={`Clone ${sourceName} to template`}
            />
            <p className="text-[12.5px] text-muted-foreground">
              When the clone is done it is converted to a template
              automatically.
            </p>
          </div>
        ) : (
          <form onSubmit={handleSubmit} className="space-y-4">
            <Field
              label="New VMID"
              htmlFor="ctt-new-id"
              warning={
                isDuplicate && `VMID ${String(numericId)} may already be in use`
              }
            >
              <Input
                id="ctt-new-id"
                type="number"
                min={1}
                value={newId}
                onChange={(e) => {
                  setNewId(e.target.value);
                }}
                placeholder="e.g. 200"
                required
                className="max-w-[10rem]"
              />
            </Field>
            <Field label="Template name" htmlFor="ctt-name">
              <Input
                id="ctt-name"
                value={name}
                onChange={(e) => {
                  setName(e.target.value);
                }}
                placeholder="Optional"
              />
            </Field>
            <Field
              label="Target node"
              htmlFor="ctt-target"
              error={targetRefused && t("cloneForm.nodeNotAllowed")}
            >
              <NativeSelect
                id="ctt-target"
                value={target}
                onChange={(e) => {
                  setTarget(e.target.value);
                }}
              >
                <option value="">Same node</option>
                {nodes?.map((n) => (
                  <option
                    key={n.id}
                    value={n.name}
                    disabled={!source.nodeAllowed(n.name)}
                  >
                    {n.name}
                  </option>
                ))}
              </NativeSelect>
            </Field>
            <CloneOptionFields idPrefix="ctt" source={source} />

            {cloneToTemplateMutation.isError && (
              <p className="text-sm text-destructive">
                {cloneToTemplateMutation.error.message}
              </p>
            )}

            <DialogFooter className="gap-2 sm:gap-0">
              <Button type="button" variant="outline" onClick={handleClose}>
                Cancel
              </Button>
              <Button
                type="submit"
                disabled={!isValid || cloneToTemplateMutation.isPending}
              >
                {cloneToTemplateMutation.isPending
                  ? "Cloning..."
                  : "Clone to template"}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
