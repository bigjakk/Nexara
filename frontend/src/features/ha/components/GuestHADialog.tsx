import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { EditHAResourceForm, HAResourceForm } from "./HAResourceForm";
import { useHAResources } from "@/features/ha/api/ha-queries";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import type { VMResponse } from "@/types/api";
import { useTranslation } from "react-i18next";

interface GuestHADialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  clusterId: string;
  /** The cluster's Proxmox VE version, for the fields HAResourceForm offers. */
  pveVersion: string;
  guest: VMResponse;
}

/**
 * The guest page's Manage HA, as Proxmox's (qemu/Config.js, lxc/Config.js):
 * adds the guest to HA, or edits its HA resource, read fresh, when it has
 * one. Removal stays on the HA tab.
 */
export function GuestHADialog({
  open,
  onOpenChange,
  clusterId,
  pveVersion,
  guest,
}: GuestHADialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-md">
        <GuestHABody
          clusterId={clusterId}
          pveVersion={pveVersion}
          guest={guest}
          onDone={() => {
            onOpenChange(false);
          }}
        />
      </DialogContent>
    </Dialog>
  );
}

// The collector's ha_state lags an add or a removal until its next sync, so
// Add or Edit follows the HA resources, read again as the dialog opens.
function GuestHABody({
  clusterId,
  pveVersion,
  guest,
  onDone,
}: Omit<GuestHADialogProps, "open" | "onOpenChange"> & {
  onDone: () => void;
}) {
  const { t } = useTranslation("ha");
  const sid = `${guest.type === "lxc" ? "ct" : "vm"}:${String(guest.vmid)}`;
  const query = useHAResources(clusterId, { fresh: true });
  const { opened } = usePinnedRead(query);
  if (opened === null) {
    return (
      <>
        <DialogHeader>
          <DialogTitle>{t("haGuestDialog.title")}</DialogTitle>
        </DialogHeader>
        {query.isError && !query.isFetching ? (
          <p className="text-sm text-destructive">
            {t("haGuestDialog.readFailed")}
          </p>
        ) : (
          <Skeleton className="h-48" />
        )}
      </>
    );
  }
  const managed = opened.some((r) => r.sid === sid);
  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {managed
            ? t("haGuestDialog.editTitle", { sid })
            : t("haGuestDialog.addTitle", { sid })}
        </DialogTitle>
      </DialogHeader>
      {managed ? (
        <EditHAResourceForm
          clusterId={clusterId}
          pveVersion={pveVersion}
          sid={sid}
          onSuccess={onDone}
        />
      ) : (
        <HAResourceForm
          mode="create"
          clusterId={clusterId}
          pveVersion={pveVersion}
          availableVMs={[guest]}
          guest={guest}
          onSuccess={onDone}
        />
      )}
    </>
  );
}
