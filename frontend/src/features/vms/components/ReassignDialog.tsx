import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { ApiClientError } from "@/lib/api-client";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Input } from "@/components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useClusterVMs } from "@/features/clusters/api/cluster-queries";
import {
  containerConfigKey,
  useContainerConfig,
  useReassignGuestVolume,
  useVMConfig,
} from "@/features/vms/api/vm-queries";
import {
  REASSIGN_CT_TYPES,
  REASSIGN_VM_BUSES,
  freeIndex,
  reassignTargets,
} from "@/features/vms/lib/reassign-keys";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useTaskLogStore } from "@/stores/task-log-store";

const selectClass =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

interface ReassignDialogProps {
  kind: "vm" | "ct";
  clusterId: string;
  /** The source guest's row id. */
  guestId: string;
  /** Its disk (scsi0) or volume (mp0) key. */
  diskKey: string;
  /**
   * The digest of the source config the row was drawn from: pinned, so a
   * refetch while the dialog is open cannot make the check pass for a key the
   * row no longer describes.
   */
  digest: string;
}

/**
 * Proxmox's Reassign Disk / Reassign Volume (GuestDiskReassign.js): the disk
 * or volume goes to another guest of the same kind on the same node, onto a
 * free key there. The source digest is the row's, the target's is read when
 * the target is picked, and both go with the request so a change in between
 * answers 409; Reload then reads both again and closes, to reopen from the
 * refreshed row.
 */
export function ReassignDialog({
  kind,
  clusterId,
  guestId,
  diskKey,
  digest,
}: ReassignDialogProps) {
  const { t } = useTranslation("vms");
  const [open, setOpen] = useState(false);
  const [targetId, setTargetId] = useState("");
  // null = the source's own bus, else the one picked.
  const [busPick, setBusPick] = useState<string | null>(null);
  const [indexPick, setIndexPick] = useState<string | null>(null);
  const queryClient = useQueryClient();
  const mutation = useReassignGuestVolume();
  const settle = useSaveOutcome(open);
  const setFocusedTask = useTaskLogStore((s) => s.setFocusedTask);

  const isVM = kind === "vm";
  const guests = useClusterVMs(open ? clusterId : "");
  const self = guests.data?.find((g) => g.id === guestId);
  const targets = self
    ? reassignTargets(
        guests.data,
        { id: guestId, nodeId: self.node_id },
        isVM ? "qemu" : "lxc",
      )
    : [];
  const target = targets.find((g) => g.id === targetId);

  // The target's config is read when it is picked (see pickTarget).
  const targetVM = useVMConfig(clusterId, open && isVM ? targetId : "");
  const targetCT = useContainerConfig(clusterId, open && !isVM ? targetId : "");
  const targetConfig = isVM ? targetVM.data : targetCT.data;
  const configKey = (id: string) =>
    isVM
      ? ["clusters", clusterId, "vms", id, "config"]
      : containerConfigKey(clusterId, id);

  const families = isVM ? REASSIGN_VM_BUSES : REASSIGN_CT_TYPES;
  const ownFamily = diskKey.replace(/\d+$/, "");
  const defaultBus = families.some((f) => f.bus === ownFamily)
    ? ownFamily
    : families[0].bus;
  const bus = busPick ?? defaultBus;
  const family = families.find((f) => f.bus === bus) ?? families[0];
  const lowestFree = freeIndex(targetConfig, family.bus, family.max);
  const index = indexPick ?? (lowestFree === null ? "" : String(lowestFree));
  const indexNumber = Number(index);
  const indexValid =
    index !== "" &&
    Number.isInteger(indexNumber) &&
    indexNumber >= 0 &&
    indexNumber <= family.max;
  const targetKey = indexValid ? `${family.bus}${index}` : "";
  const taken =
    targetKey !== "" && targetConfig !== undefined && targetKey in targetConfig;
  const targetDigest =
    typeof targetConfig?.["digest"] === "string" ? targetConfig["digest"] : "";
  const ready =
    target !== undefined &&
    targetConfig !== undefined &&
    targetKey !== "" &&
    !taken &&
    !mutation.isPending;

  // A config cached from an earlier look is not what the move is decided on.
  function pickTarget(id: string) {
    void queryClient.resetQueries({ queryKey: configKey(id) });
    setTargetId(id);
    setIndexPick(null);
  }

  // Both configs are read again and the dialog closes: the row it was opened
  // from is the one that has to change, so it is reopened from there.
  function reload() {
    for (const id of [guestId, targetId]) {
      void queryClient.invalidateQueries({ queryKey: configKey(id) });
    }
    setOpen(false);
    mutation.reset();
    reset();
  }

  function reset() {
    setTargetId("");
    setBusPick(null);
    setIndexPick(null);
  }

  function handleReassign() {
    if (!ready) return;
    const description = t("reassign.task", {
      key: diskKey,
      name: target.name,
      vmid: target.vmid,
    });
    const focus = (data: { upid: string }) => {
      if (data.upid) {
        setFocusedTask({ clusterId, upid: data.upid, description });
      }
    };
    settle(
      mutation.mutateAsync({
        kind,
        clusterId,
        guestId,
        targetGuestId: target.id,
        key: diskKey,
        targetVmid: target.vmid,
        targetKey,
        digest,
        targetDigest,
      }),
      {
        action: description,
        onSuccess: (data) => {
          focus(data);
          setOpen(false);
          reset();
        },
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
      <Button
        size="sm"
        variant="outline"
        aria-label={t("reassign.open", { key: diskKey })}
        onClick={() => {
          setOpen(true);
        }}
      >
        {t("reassign.button")}
      </Button>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {t(isVM ? "reassign.titleDisk" : "reassign.titleVolume", {
              key: diskKey,
            })}
          </DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          <p className="text-sm text-muted-foreground">{t("reassign.note")}</p>
          <div className="space-y-2">
            <Label htmlFor="reassign-target">{t("reassign.target")}</Label>
            <select
              id="reassign-target"
              className={selectClass}
              value={targetId}
              onChange={(e) => {
                pickTarget(e.target.value);
              }}
            >
              <option value="">{t("reassign.selectTarget")}</option>
              {targets.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name} ({g.vmid})
                </option>
              ))}
            </select>
            {guests.data && targets.length === 0 && (
              <p className="text-sm text-muted-foreground">
                {t("reassign.noTargets")}
              </p>
            )}
          </div>
          {target && (
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-2">
                <Label htmlFor="reassign-bus">
                  {t(isVM ? "reassign.bus" : "reassign.addAs")}
                </Label>
                <select
                  id="reassign-bus"
                  className={selectClass}
                  value={bus}
                  // An unused volume goes to an unused slot only.
                  disabled={!isVM && ownFamily === "unused"}
                  onChange={(e) => {
                    setBusPick(e.target.value);
                    setIndexPick(null);
                  }}
                >
                  {families.map((f) => (
                    <option key={f.bus} value={f.bus}>
                      {f.bus}
                    </option>
                  ))}
                </select>
              </div>
              <div className="space-y-2">
                <Label htmlFor="reassign-index">{t("reassign.index")}</Label>
                <Input
                  id="reassign-index"
                  type="number"
                  min={0}
                  max={family.max}
                  value={index}
                  onChange={(e) => {
                    setIndexPick(e.target.value);
                  }}
                />
              </div>
            </div>
          )}
          {taken && (
            <p className="text-sm text-amber-700 dark:text-amber-400">
              {t("reassign.taken", { key: targetKey })}
            </p>
          )}
          <Button onClick={handleReassign} disabled={!ready} className="w-full">
            {mutation.isPending
              ? t("reassign.working")
              : t(isVM ? "reassign.submitDisk" : "reassign.submitVolume")}
          </Button>
          {mutation.isError && (
            <p className="text-sm text-destructive">{mutation.error.message}</p>
          )}
          {mutation.error instanceof ApiClientError &&
            mutation.error.status === 409 && (
              <Button variant="outline" onClick={reload} className="w-full">
                {t("reassign.reload")}
              </Button>
            )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
