import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { WarningCallout } from "@/components/WarningCallout";
import { describeError } from "@/lib/api-error";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useCephFlags, useSetCephFlags } from "../api/ceph-queries";
import { flagWarnings } from "../lib/ceph-flags";

interface CephGlobalFlagsDialogProps {
  clusterId: string;
  onClose: () => void;
}

/**
 * Proxmox's Manage Global OSD Flags (ceph/OSD.js): the flags as the node
 * answers, read afresh on open. Unlike Proxmox's, Apply sends only the flags
 * that were toggled, so a noout a rolling update set after the dialog opened
 * is not cleared by it. The caller mounts it only while it is open.
 */
export function CephGlobalFlagsDialog({
  clusterId,
  onClose,
}: CephGlobalFlagsDialogProps) {
  const { t } = useTranslation("ceph");
  const { canManage } = usePermissions();
  const flagsQuery = useCephFlags(clusterId, true);
  const setFlags = useSetCephFlags();
  const settle = useSaveOutcome();
  // The state asked for, by flag; a flag put back as it was drops out.
  const [edits, setEdits] = useState<Record<string, boolean>>({});
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const flags = flagsQuery.data?.flags ?? [];
  const rolling = flagsQuery.data?.rolling_update_running === true;
  const mayManage = canManage("ceph");
  const changes = Object.fromEntries(
    flags
      .filter((f) => f.name in edits && edits[f.name] !== f.value)
      .map((f) => [f.name, edits[f.name] === true]),
  );
  const warnings = flagWarnings(changes, rolling, t);

  function send() {
    setError(null);
    settle(setFlags.mutateAsync({ clusterId, flags: changes }), {
      action: t("flags.failed"),
      onSuccess: onClose,
      onError: (err) => {
        setConfirming(false);
        setError(describeError(err));
      },
    });
  }

  function apply() {
    if (warnings.length > 0 && !confirming) {
      setConfirming(true);
      return;
    }
    send();
  }

  return (
    <Dialog
      open
      onOpenChange={(open: boolean) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("flags.title")}</DialogTitle>
          <DialogDescription>{t("flags.desc")}</DialogDescription>
        </DialogHeader>
        {flagsQuery.isPending ? (
          <Skeleton className="h-40 w-full" aria-label={t("flags.loading")} />
        ) : flagsQuery.isError ? (
          <p className="text-sm text-destructive">
            {describeError(flagsQuery.error) || t("flags.readFailed")}
          </p>
        ) : (
          <div className="max-h-[50vh] overflow-y-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-0">{t("flags.enable")}</TableHead>
                  <TableHead>{t("flags.name")}</TableHead>
                  <TableHead>{t("flags.description")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {flags.map((f) => (
                  <TableRow key={f.name}>
                    <TableCell>
                      <Checkbox
                        aria-label={f.name}
                        disabled={!mayManage || confirming}
                        checked={edits[f.name] ?? f.value}
                        onCheckedChange={(checked) => {
                          setEdits({ ...edits, [f.name]: checked === true });
                        }}
                      />
                    </TableCell>
                    <TableCell className="font-mono text-[13px]">
                      {f.name}
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {f.description}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
        {confirming && (
          <WarningCallout title={t("flags.confirmTitle")}>
            <ul className="list-disc space-y-1 pl-4">
              {warnings.map((w) => (
                <li key={w}>{w}</li>
              ))}
            </ul>
          </WarningCallout>
        )}
        {error !== null && <p className="text-sm text-destructive">{error}</p>}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          {mayManage && (
            <Button
              variant={
                confirming && warnings.length > 0 ? "destructive" : "default"
              }
              disabled={Object.keys(changes).length === 0 || setFlags.isPending}
              onClick={apply}
            >
              {setFlags.isPending
                ? t("flags.applying")
                : confirming
                  ? t("flags.confirmApply")
                  : t("flags.apply")}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
