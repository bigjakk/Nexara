import { useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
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
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { WarningCallout } from "@/components/WarningCallout";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { describeError } from "@/lib/api-error";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { everyNodeAtLeast, PVE_NODE_FEATURES } from "@/lib/pve-version";
import {
  useCephBulkRestart,
  useCephFlags,
  useCephOSDs,
  useCephStatus,
  type CephBulkType,
} from "../api/ceph-queries";
import { cephSeverity } from "../lib/ceph-health";
import { cephVersion, compareCephVersions } from "../lib/ceph-version";

const ALL = "__all__";

/**
 * The "Restart all" button of a Ceph daemon panel: offered with manage:ceph
 * once every node is known to run Proxmox VE 9.2.5 or later, which has the
 * rolling restart.
 */
export function CephBulkRestartButton({
  clusterId,
  type,
}: {
  clusterId: string;
  type: CephBulkType;
}) {
  const { t } = useTranslation("ceph");
  const { canManage } = usePermissions();
  const nodes = useClusterNodes(clusterId);
  const [open, setOpen] = useState(false);
  if (
    !canManage("ceph") ||
    nodes.data === undefined ||
    !everyNodeAtLeast(
      nodes.data.map((n) => n.pve_version),
      PVE_NODE_FEATURES.CEPH_RESTART_BULK,
    )
  )
    return null;
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        onClick={() => {
          setOpen(true);
        }}
      >
        {t("bulk.button")}
      </Button>
      {open && (
        <CephBulkRestartDialog
          clusterId={clusterId}
          type={type}
          onClose={() => {
            setOpen(false);
          }}
        />
      )}
    </>
  );
}

interface CephBulkRestartDialogProps {
  clusterId: string;
  type: CephBulkType;
  onClose: () => void;
}

/**
 * Proxmox's Bulk Restart OSDs and Cluster-wide Bulk Restart. Its health
 * checks are read as Ceph reports them: a warning that blocks this type needs
 * Force, an error cannot be forced past (Proxmox refuses it), and a dry run
 * goes through either, as Proxmox's does. The caller mounts it only while open.
 */
export function CephBulkRestartDialog({
  clusterId,
  type,
  onClose,
}: CephBulkRestartDialogProps) {
  const { t } = useTranslation("ceph");
  const mutation = useCephBulkRestart();
  const settle = useSaveOutcome();
  const status = useCephStatus(clusterId);
  const flags = useCephFlags(clusterId, true);
  const osds = useCephOSDs(clusterId);
  // "" until a node is picked: the first node that hosts OSDs, as Proxmox's dialog starts.
  const [picked, setPicked] = useState("");
  const [onlyOutdated, setOnlyOutdated] = useState(false);
  const [dryRun, setDryRun] = useState(false);
  const [force, setForce] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const isOsd = type === "osd";

  // The checks Ceph says refuse this daemon type, and whether any is an error.
  // A muted check is not left out here: Proxmox's own blocks-restart already
  // does that, and still marks a muted OSDMAP_FLAGS that holds a disruptive flag.
  const checks = status.data?.health.checks;
  const blockers = (checks ?? []).filter(
    (c) => c.blocks_restart?.[type] === true,
  );
  // Judged only when the status is read and carries blocks-restart (9.2.12+).
  const healthKnown =
    checks !== undefined && checks.every((c) => c.blocks_restart !== undefined);
  const hasError = blockers.some((c) => cephSeverity(c.severity) === "err");
  const refused = blockers.length > 0 && !dryRun && (hasError || !force);

  const perHost = new Map<string, number>();
  for (const o of osds.data ?? [])
    perHost.set(o.host, (perHost.get(o.host) ?? 0) + 1);
  const hosts = [...perHost.keys()].sort();
  const scope = picked !== "" ? picked : (hosts[0] ?? ALL);
  const targeted = (osds.data ?? []).filter(
    (o) => scope === ALL || o.host === scope,
  );
  const affected = onlyOutdated
    ? targeted.filter((o) => {
        const running = cephVersion(o);
        return (
          running !== undefined &&
          o.host_version !== undefined &&
          compareCephVersions(running, o.host_version) !== 0
        );
      }).length
    : targeted.length;

  const title = isOsd ? t("bulk.titleOsd") : t("bulk.title", { type });
  function send() {
    setError(null);
    settle(
      mutation.mutateAsync({
        clusterId,
        type,
        node: isOsd && scope !== ALL ? scope : undefined,
        dryRun,
        force: force && healthKnown && !hasError,
        onlyOutdated: isOsd && onlyOutdated,
      }),
      {
        action: t("bulk.failed"),
        onError: (err) => {
          setError(describeError(err));
        },
        onSuccess: () => {
          toast.success(dryRun ? t("bulk.startedDry") : t("bulk.started"));
          onClose();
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
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>
            {isOsd ? t("bulk.descOsd") : t("bulk.desc")}
          </DialogDescription>
        </DialogHeader>

        {isOsd && (
          <div className="space-y-3 text-sm">
            <div className="space-y-1.5">
              <Label htmlFor="bulk-scope">{t("bulk.scope")}</Label>
              <Select value={scope} onValueChange={setPicked}>
                <SelectTrigger id="bulk-scope">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={ALL}>{t("bulk.allNodes")}</SelectItem>
                  {hosts.map((name) => (
                    <SelectItem key={name} value={name}>
                      {t("bulk.nodeOsds", {
                        node: name,
                        count: perHost.get(name) ?? 0,
                      })}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <label className="flex items-start gap-2">
              <Checkbox
                checked={onlyOutdated}
                onCheckedChange={(next) => {
                  setOnlyOutdated(next === true);
                }}
                className="mt-0.5"
              />
              <span>{t("bulk.onlyOutdated")}</span>
            </label>
            {osds.data !== undefined && (
              <p className="text-muted-foreground">
                {t("bulk.affected", { count: affected })}
              </p>
            )}
          </div>
        )}

        {flags.data?.rolling_update_running === true && (
          <WarningCallout>{t("bulk.rolling")}</WarningCallout>
        )}
        {!healthKnown && (
          <WarningCallout>{t("bulk.healthUnknown")}</WarningCallout>
        )}
        {blockers.length > 0 && (
          <WarningCallout>
            {t("bulk.blocked", {
              checks: blockers.map((c) => c.type).join(", "),
            })}{" "}
            {hasError ? t("bulk.blockedError") : t("bulk.blockedForce")}
          </WarningCallout>
        )}

        <div className="space-y-2 text-sm">
          <label className="flex items-start gap-2">
            <Checkbox
              checked={dryRun}
              onCheckedChange={(next) => {
                setDryRun(next === true);
              }}
              className="mt-0.5"
            />
            <span>{t("bulk.dryRun")}</span>
          </label>
          {healthKnown && !hasError && (
            <label className="flex items-start gap-2">
              <Checkbox
                checked={force}
                onCheckedChange={(next) => {
                  setForce(next === true);
                }}
                className="mt-0.5"
              />
              <span>{t("bulk.force")}</span>
            </label>
          )}
        </div>

        {error !== null && <p className="text-sm text-destructive">{error}</p>}
        <DialogFooter>
          <Button
            variant="outline"
            onClick={onClose}
            disabled={mutation.isPending}
          >
            {t("services.cancel")}
          </Button>
          <Button
            variant={dryRun ? "default" : "destructive"}
            onClick={send}
            disabled={mutation.isPending || refused}
          >
            {mutation.isPending
              ? t("bulk.working")
              : dryRun
                ? t("bulk.runDry")
                : t("bulk.restart")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
