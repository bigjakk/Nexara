import { useState, useEffect } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Field, NativeSelect } from "@/components/page/Field";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  useCloneVM,
  useClusterVMIDs,
  useSuggestedVMID,
} from "../api/vm-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { TaskProgressBanner } from "./TaskProgressBanner";
import { CloneOptionFields } from "./CloneSnapshotField";
import { useCloneSource } from "../lib/useCloneSource";
import type { ResourceKind } from "../types/vm";
import { useTranslation } from "react-i18next";

interface DeployTemplateDialogProps {
  clusterId: string;
  vmId: string;
  kind: ResourceKind;
  templateName: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

export function DeployTemplateDialog({
  clusterId,
  vmId,
  kind,
  templateName,
  open,
  onOpenChange,
}: DeployTemplateDialogProps) {
  const { t } = useTranslation("vms");
  const cloneMutation = useCloneVM();
  const settle = useSaveOutcome(open ? vmId : null);
  const { data: existingIds } = useClusterVMIDs(clusterId);
  const { data: nodes } = useClusterNodes(clusterId);
  // Deploy is offered for a template only.
  const source = useCloneSource(clusterId, vmId, kind, open, undefined, true);

  const [newId, setNewId] = useState("");
  const [newName, setNewName] = useState("");
  const [targetNode, setTargetNode] = useState("");
  const [upid, setUpid] = useState<string | null>(null);

  const suggestedVMID = useSuggestedVMID(clusterId, open, existingIds);

  const parsedNewId = parseInt(newId, 10);
  const isDuplicate = existingIds ? existingIds.has(parsedNewId) : false;
  // As in CloneDialog: a node picked before the mode changed may no longer be
  // one Proxmox clones to.
  const targetRefused = targetNode !== "" && !source.nodeAllowed(targetNode);

  // Auto-fill VMID and name when dialog opens or when existingIds loads
  useEffect(() => {
    if (open && newId === "" && suggestedVMID !== undefined) {
      setNewId(String(suggestedVMID));
    }
    if (open && newName === "") {
      setNewName(`${templateName}-clone`);
    }
  }, [open, suggestedVMID, newId, newName, templateName]);

  function handleOpen(isOpen: boolean) {
    if (!isOpen) {
      // Reset on close
      setNewId("");
      setNewName("");
      source.reset();
      setTargetNode("");
      setUpid(null);
    }
    onOpenChange(isOpen);
  }

  function handleDeploy(e: React.SyntheticEvent) {
    e.preventDefault();
    const parsedId = parseInt(newId, 10);
    if (isNaN(parsedId) || parsedId < 100) return;

    settle(
      cloneMutation.mutateAsync({
        clusterId,
        resourceId: vmId,
        kind,
        body: {
          new_id: parsedId,
          name: newName,
          target: targetNode,
          ...source.options,
        },
      }),
      {
        action: t("deployTemplateDialogActions.action", {
          templateName,
        }),
        onSuccess: (data) => {
          setUpid(data.upid);
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  }

  return (
    <Dialog open={open} onOpenChange={handleOpen}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Deploy from template</DialogTitle>
          <DialogDescription>
            A new {kind === "ct" ? "container" : "VM"} cloned from the template{" "}
            <strong>{templateName}</strong>.
          </DialogDescription>
        </DialogHeader>

        {upid && (
          <TaskProgressBanner
            clusterId={clusterId}
            upid={upid}
            onComplete={(success) => {
              // A failed task stays on the banner, which gives Proxmox's reason.
              if (!success) return;
              handleOpen(false);
            }}
            description="Deploying template"
          />
        )}

        {!upid && (
          <form onSubmit={handleDeploy} className="space-y-4">
            <Field
              label="New VMID"
              htmlFor="deploy-vmid"
              warning={isDuplicate && "VMID already in use"}
            >
              <Input
                id="deploy-vmid"
                type="number"
                min={100}
                value={newId}
                onChange={(e) => {
                  setNewId(e.target.value);
                }}
                required
                className="max-w-[10rem]"
              />
            </Field>
            <Field label="Name" htmlFor="deploy-name">
              <Input
                id="deploy-name"
                value={newName}
                onChange={(e) => {
                  setNewName(e.target.value);
                }}
                required
              />
            </Field>

            {nodes && nodes.length > 0 && (
              <Field
                label="Target node"
                htmlFor="deploy-node"
                error={targetRefused && t("cloneForm.nodeNotAllowed")}
              >
                <NativeSelect
                  id="deploy-node"
                  value={targetNode}
                  onChange={(e) => {
                    setTargetNode(e.target.value);
                  }}
                >
                  <option value="">Same node</option>
                  {nodes.map((n) => (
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
            )}

            <CloneOptionFields idPrefix="deploy" source={source} />

            {cloneMutation.isError && (
              <p className="text-sm text-destructive">
                {cloneMutation.error.message}
              </p>
            )}

            <DialogFooter className="gap-2 sm:gap-0">
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  handleOpen(false);
                }}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                disabled={
                  cloneMutation.isPending || isDuplicate || targetRefused
                }
              >
                {cloneMutation.isPending ? "Deploying..." : "Deploy"}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
