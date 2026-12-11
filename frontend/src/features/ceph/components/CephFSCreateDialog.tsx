import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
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
import { WarningCallout } from "@/components/WarningCallout";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useCreateCephFS } from "../api/ceph-queries";
import type { CephMDS } from "../types/ceph";

/** Proxmox's name rule for a file system (FS.pm). */
const FS_NAME = /^[^:/\s]+$/;

/**
 * The Create CephFS button of the CephFS view (manage:ceph). Proxmox needs a
 * metadata server on standby to make one, so without it the dialog says so.
 */
export function CephFSCreateButton({
  clusterId,
  servers,
}: {
  clusterId: string;
  servers: CephMDS[];
}) {
  const { t } = useTranslation("ceph");
  const { canManage } = usePermissions();
  const [open, setOpen] = useState(false);
  if (!canManage("ceph")) return null;
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        onClick={() => {
          setOpen(true);
        }}
      >
        {t("fs.create")}
      </Button>
      {open && (
        <CephFSCreateDialog
          clusterId={clusterId}
          standby={servers.some((s) => s.state === "up:standby")}
          onClose={() => {
            setOpen(false);
          }}
        />
      )}
    </>
  );
}

/**
 * Proxmox's Create CephFS: the name (cephfs when blank), the placement groups
 * of the data pool, and whether to add it as a storage (ticked, as Proxmox's
 * dialog starts). The caller mounts it only while open.
 */
function CephFSCreateDialog({
  clusterId,
  standby,
  onClose,
}: {
  clusterId: string;
  standby: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation("ceph");
  const id = useId();
  const mutation = useCreateCephFS();
  const settle = useSaveOutcome();
  const [name, setName] = useState("cephfs");
  const [pgNum, setPgNum] = useState("128");
  const [addStorage, setAddStorage] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const pgs = Number(pgNum);
  const pgInvalid = !Number.isInteger(pgs) || pgs < 8 || pgs > 32768;
  const nameInvalid = !FS_NAME.test(name);

  function send() {
    setError(null);
    settle(mutation.mutateAsync({ clusterId, name, pgNum: pgs, addStorage }), {
      action: t("fs.createTitle"),
      onSuccess: onClose,
      onError: (err) => {
        setError(describeError(err));
      },
    });
  }

  return (
    <Dialog
      open
      onOpenChange={(next) => {
        if (!next && !mutation.isPending) onClose();
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("fs.createTitle")}</DialogTitle>
          <DialogDescription>{t("fs.createDesc")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          {!standby && <WarningCallout>{t("fs.needStandby")}</WarningCallout>}
          <div className="space-y-1.5">
            <Label htmlFor={`${id}-name`}>{t("fs.name")}</Label>
            <Input
              id={`${id}-name`}
              value={name}
              maxLength={128}
              aria-invalid={nameInvalid}
              onChange={(e) => {
                setName(e.target.value);
              }}
            />
            {nameInvalid && (
              <p className="text-sm text-destructive">{t("fs.nameInvalid")}</p>
            )}
          </div>
          <div className="space-y-1.5">
            <Label htmlFor={`${id}-pg`}>{t("fs.pgNum")}</Label>
            <Input
              id={`${id}-pg`}
              inputMode="numeric"
              value={pgNum}
              aria-invalid={pgInvalid}
              onChange={(e) => {
                setPgNum(e.target.value);
              }}
            />
            {pgInvalid && (
              <p className="text-sm text-destructive">{t("fs.pgInvalid")}</p>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Checkbox
              id={`${id}-storage`}
              checked={addStorage}
              onCheckedChange={(v) => {
                setAddStorage(v === true);
              }}
            />
            <Label htmlFor={`${id}-storage`} className="text-sm font-normal">
              {t("fs.addStorage")}
            </Label>
          </div>
          {error !== null && (
            <p className="text-sm text-destructive">{error}</p>
          )}
        </div>
        <DialogFooter>
          <Button
            variant="outline"
            onClick={onClose}
            disabled={mutation.isPending}
          >
            {t("services.cancel")}
          </Button>
          <Button
            onClick={send}
            disabled={
              mutation.isPending || !standby || nameInvalid || pgInvalid
            }
          >
            {mutation.isPending ? t("services.working") : t("fs.create")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
