import { useState } from "react";
import { Panel } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { AlertTriangle, Loader2, ShieldCheck, ShieldOff } from "lucide-react";
import { useAuth } from "@/hooks/useAuth";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { isPVEAtLeast, PVE_FEATURES } from "@/lib/pve-version";
import { useArmHA, useDisarmHA, type HAStatusEntry } from "../api/ha-queries";
import { useTranslation } from "react-i18next";

type ResourceMode = "freeze" | "ignore";

interface HAMaintenanceCardProps {
  clusterId: string;
  pveVersion: string;
  /** status/current's fencing entry: whether HA is armed (pve-ha-manager 5.1.3). */
  fencing?: HAStatusEntry | undefined;
}

/** The fencing entry's states, as Proxmox's Status view words them. */
const ARMED_STATES = ["armed", "standby", "disarming", "disarmed"] as const;

/**
 * Cluster-wide HA maintenance controls (Arm / Disarm HA) — a Proxmox VE 9.2+
 * feature. Renders nothing on older clusters or without manage:ha.
 */
export function HAMaintenanceCard({
  clusterId,
  pveVersion,
  fencing,
}: HAMaintenanceCardProps) {
  const { t } = useTranslation("ha");
  const { canManage } = useAuth();
  const armHA = useArmHA(clusterId);
  const disarmHA = useDisarmHA(clusterId);
  const [disarmOpen, setDisarmOpen] = useState(false);
  const [resourceMode, setResourceMode] = useState<ResourceMode>("freeze");
  const [error, setError] = useState<string | null>(null);
  // The card shows a failure itself (the hooks opt out of the app's toast),
  // and one that lands after it was left is toasted instead. Disarm is told
  // apart by its dialog, which its success closes.
  const settleArm = useSaveOutcome();
  const settleDisarm = useSaveOutcome(disarmOpen);
  // As Proxmox's Status view: Arm only while disarmed, Disarm otherwise, and
  // after either a wait until the HA manager shows the state asked for.
  const disarmed = fencing?.["armed-state"] === "disarmed";
  const [waitingFor, setWaitingFor] = useState<boolean | null>(null);
  if (waitingFor !== null && disarmed === waitingFor) setWaitingFor(null);

  if (!isPVEAtLeast(pveVersion, PVE_FEATURES.HA_ARM_DISARM)) return null;
  if (!canManage("ha")) return null;
  const armedState = ARMED_STATES.find((a) => a === fencing?.["armed-state"]);
  const stateText = armedState
    ? t(`haMaintenanceCard.${armedState}`, {
        mode: fencing?.resource_mode ?? "",
      })
    : null;

  const handleError = (e: unknown) => {
    setError(e instanceof Error ? e.message : "Action failed");
  };

  const handleDisarm = () => {
    setError(null);
    settleDisarm(disarmHA.mutateAsync(resourceMode), {
      action: t("haMaintenanceCardActions.disarmingHA"),
      onSuccess: () => {
        setDisarmOpen(false);
        setWaitingFor(true);
      },
      onError: handleError,
    });
  };

  return (
    <Panel
      title="Maintenance"
      actions={
        <>
          <Dialog
            open={disarmOpen}
            onOpenChange={(v) => {
              setDisarmOpen(v);
              if (!v) setError(null);
            }}
          >
            <DialogTrigger asChild>
              <Button
                variant="outline"
                size="sm"
                className="gap-1.5"
                disabled={disarmed}
              >
                <ShieldOff className="h-4 w-4" />
                Disarm HA&hellip;
              </Button>
            </DialogTrigger>
            <DialogContent className="max-w-md">
              <DialogHeader>
                <DialogTitle>Disarm HA cluster-wide</DialogTitle>
              </DialogHeader>
              <div className="space-y-3">
                <p className="text-sm text-muted-foreground">
                  Releases all HA watchdogs across the cluster so planned
                  actions won&apos;t trigger fencing or recovery. Re-arm HA when
                  maintenance is complete.
                </p>
                <div className="space-y-2">
                  <Label>Resource mode</Label>
                  <Select
                    value={resourceMode}
                    onValueChange={(v) => {
                      setResourceMode(v as ResourceMode);
                    }}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="freeze">
                        Freeze: lock services in place
                      </SelectItem>
                      <SelectItem value="ignore">
                        Ignore: suspend HA tracking (manage manually)
                      </SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                {error && <p className="text-sm text-destructive">{error}</p>}
              </div>
              <DialogFooter>
                <Button
                  variant="outline"
                  onClick={() => {
                    setDisarmOpen(false);
                    setError(null);
                  }}
                >
                  Cancel
                </Button>
                <Button onClick={handleDisarm} disabled={disarmHA.isPending}>
                  {disarmHA.isPending ? "Disarming…" : "Disarm HA"}
                </Button>
              </DialogFooter>
            </DialogContent>
          </Dialog>

          <AlertDialog>
            <AlertDialogTrigger asChild>
              <Button
                variant="outline"
                size="sm"
                className="gap-1.5"
                disabled={!disarmed}
              >
                <ShieldCheck className="h-4 w-4" />
                Re-arm HA
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Re-arm HA?</AlertDialogTitle>
                <AlertDialogDescription>
                  Restores automatic HA fencing and recovery cluster-wide.
                  Resources return to their previous state and node placement.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction
                  onClick={() => {
                    setError(null);
                    settleArm(armHA.mutateAsync(undefined), {
                      action: t("haMaintenanceCardActions.reArmingHA"),
                      onSuccess: () => {
                        setWaitingFor(false);
                      },
                      onError: handleError,
                    });
                  }}
                  disabled={armHA.isPending}
                >
                  Re-arm HA
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </>
      }
    >
      {(stateText !== null || waitingFor !== null) && (
        <p className="mb-2 flex items-center gap-2 text-sm">
          <span className="text-muted-foreground">
            {t("haMaintenanceCard.state")}
          </span>
          {stateText}
          {/* As Proxmox's spinner on the fencing row while a request is
              pending. */}
          {waitingFor !== null && (
            <span className="inline-flex items-center gap-1 text-muted-foreground">
              <Loader2 className="h-4 w-4 animate-spin" />
              {t("haMaintenanceCard.waiting")}
            </span>
          )}
        </p>
      )}
      <p className="max-w-[75ch] text-sm text-muted-foreground">
        Disarm the HA stack cluster-wide before planned maintenance so
        controlled reboots aren&apos;t treated as failures (no fencing). Re-arm
        when done.
      </p>
      {error && (
        <p className="mt-2 flex items-start gap-2 text-sm text-destructive">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <span>{error}</span>
        </p>
      )}
    </Panel>
  );
}
