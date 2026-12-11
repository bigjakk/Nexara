import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useCreateCephService } from "../api/ceph-queries";
import { CEPH_SERVICE_TYPE } from "../lib/ceph-service";
import type { CephServiceKind } from "../types/ceph";

/** Proxmox's GUI rule for a metadata server's id (ServiceList.js). */
const MDS_ID = /^[a-zA-Z]([-a-zA-Z0-9]*[a-zA-Z0-9])?$/;

/** The Create button of a monitor, manager or metadata server panel (manage:ceph). */
export function CephServiceCreateButton({
  clusterId,
  kind,
  existing,
}: {
  clusterId: string;
  kind: CephServiceKind;
  /** The ids already in the panel's list: a duplicate fails only inside Proxmox's task. */
  existing: string[];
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
        {t("services.create")}
      </Button>
      {open && (
        <CephServiceCreateDialog
          clusterId={clusterId}
          kind={kind}
          existing={existing}
          onClose={() => {
            setOpen(false);
          }}
        />
      )}
    </>
  );
}

/**
 * Proxmox's Create dialog for a monitor, manager or metadata server: the host
 * to make it on and, for a metadata server, its id (the host's name until
 * edited, so a node can run several). The caller mounts it only while open.
 */
function CephServiceCreateDialog({
  clusterId,
  kind,
  existing,
  onClose,
}: {
  clusterId: string;
  kind: CephServiceKind;
  existing: string[];
  onClose: () => void;
}) {
  const { t } = useTranslation("ceph");
  const id = useId();
  const nodes = useClusterNodes(clusterId);
  const mutation = useCreateCephService();
  const settle = useSaveOutcome();
  const [picked, setPicked] = useState("");
  const [mdsId, setMdsId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const names = (nodes.data ?? []).map((n) => n.name).sort();
  const host = picked !== "" ? picked : (names[0] ?? "");
  const isMds = kind === "mds";
  const typedId = mdsId ?? host;
  const idInvalid = isMds && !MDS_ID.test(typedId);
  // A monitor or manager is named after its host, a metadata server by its ID.
  const duplicate = existing.includes(isMds ? typedId : host);
  const noun = CEPH_SERVICE_TYPE[kind].toUpperCase();
  const title = t("services.createTitle", { noun });

  function send() {
    setError(null);
    settle(
      mutation.mutateAsync({
        clusterId,
        kind,
        node: host,
        name: isMds ? typedId : undefined,
      }),
      {
        action: title,
        onSuccess: onClose,
        onError: (err) => {
          setError(describeError(err));
        },
      },
    );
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
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>
            {t("services.createDesc", { noun })}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor={`${id}-host`}>{t("host")}</Label>
            <Select value={host} onValueChange={setPicked}>
              <SelectTrigger id={`${id}-host`}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {names.map((name) => (
                  <SelectItem key={name} value={name}>
                    {name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {isMds && (
            <div className="space-y-1.5">
              <Label htmlFor={`${id}-id`}>{t("services.mdsId")}</Label>
              <Input
                id={`${id}-id`}
                value={typedId}
                maxLength={200}
                aria-invalid={idInvalid}
                onChange={(e) => {
                  setMdsId(e.target.value);
                }}
              />
              <p
                className={
                  idInvalid
                    ? "text-sm text-destructive"
                    : "text-sm text-muted-foreground"
                }
              >
                {idInvalid
                  ? t("services.mdsIdInvalid")
                  : t("services.mdsIdHint")}
              </p>
            </div>
          )}
          {duplicate && (
            <p className="text-sm text-destructive">
              {t("services.exists", { noun })}
            </p>
          )}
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
              mutation.isPending || host === "" || idInvalid || duplicate
            }
          >
            {mutation.isPending ? t("services.working") : t("services.create")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
