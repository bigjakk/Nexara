import { useState } from "react";
import { useMatch, useNavigate } from "react-router-dom";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { CheckField } from "@/components/page/Field";
import { CopyableName } from "@/components/CopyableName";
import { ConfirmNameField } from "@/components/TypeToConfirmDialog";
import { useDestroyVM } from "../api/vm-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { TaskProgressBanner } from "./TaskProgressBanner";
import type { ResourceKind } from "../types/vm";
import { useTranslation } from "react-i18next";

interface DestroyDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  resourceName: string;
}

export function DestroyDialog({
  open,
  onOpenChange,
  clusterId,
  resourceId,
  kind,
  resourceName,
}: DestroyDialogProps) {
  const { t } = useTranslation("vms");
  const navigate = useNavigate();
  // A guest menu opens this from anywhere: only the destroyed guest's own page
  // is left behind with nothing to show.
  const guestPage = useMatch("/inventory/:kind/:clusterId/:vmId");
  const onGuestPage =
    guestPage?.params.clusterId === clusterId &&
    guestPage.params.vmId === resourceId;
  const destroyMutation = useDestroyVM(true);
  const settle = useSaveOutcome(open ? resourceId : null);
  const [upid, setUpid] = useState<string | null>(null);
  const [confirmText, setConfirmText] = useState("");
  const [purge, setPurge] = useState(false);
  const [destroyUnreferenced, setDestroyUnreferenced] = useState(false);

  const isConfirmed = confirmText === resourceName;

  function handleSubmit(e: React.SyntheticEvent) {
    e.preventDefault();
    settle(
      destroyMutation.mutateAsync({
        clusterId,
        resourceId,
        kind,
        purge,
        destroyUnreferencedDisks: destroyUnreferenced,
      }),
      {
        action: t("destroyDialogActions.action", {
          resourceName,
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
    setConfirmText("");
    setPurge(false);
    setDestroyUnreferenced(false);
    destroyMutation.reset();
    onOpenChange(false);
  }

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            Destroy {kind === "ct" ? "container" : "VM"}
          </DialogTitle>
          <DialogDescription>
            This permanently destroys <CopyableName name={resourceName} /> and
            all its data: its disks, its snapshots and its configuration. It
            cannot be undone.
          </DialogDescription>
        </DialogHeader>

        {upid ? (
          <TaskProgressBanner
            clusterId={clusterId}
            upid={upid}
            onComplete={(success) => {
              // A failed destroy leaves the guest, and the banner says why:
              // stay, rather than leave for the inventory as if it had gone.
              if (!success) return;
              handleClose();
              if (onGuestPage) void navigate("/inventory");
            }}
            description={`Destroy ${resourceName}`}
          />
        ) : (
          <form onSubmit={handleSubmit} className="space-y-4">
            <ConfirmNameField
              id="destroy-confirm"
              name={resourceName}
              assist
              value={confirmText}
              onChange={setConfirmText}
            />

            <CheckField
              id="destroy-purge"
              label="Purge from job configurations"
              hint="Remove from replication, HA and backup jobs."
              checked={purge}
              onCheckedChange={setPurge}
            />
            <CheckField
              id="destroy-unreferenced"
              label="Destroy unreferenced disks owned by guest"
              hint="Scan all enabled storages for unreferenced disks and delete them. Referenced disks are always destroyed."
              checked={destroyUnreferenced}
              onCheckedChange={setDestroyUnreferenced}
            />

            {destroyMutation.isError && (
              <p className="text-sm text-destructive">
                {destroyMutation.error.message}
              </p>
            )}

            <DialogFooter className="gap-2 sm:gap-0">
              <Button type="button" variant="outline" onClick={handleClose}>
                Cancel
              </Button>
              {/* The one filled red control in the dialog. */}
              <Button
                type="submit"
                variant="destructive"
                disabled={!isConfirmed || destroyMutation.isPending}
              >
                {destroyMutation.isPending ? "Destroying..." : "Destroy"}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
