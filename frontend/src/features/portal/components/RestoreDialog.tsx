import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Loader2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { formatDateTime } from "@/lib/format";
import type { PortalBackup, PortalMachineDetail } from "@/types/api";
import {
  backupErrorText,
  BACKUP_ERRORS,
  usePortalRestore,
  usePortalRestoreCheck,
} from "../api/portal-backups";
import { usePortalMachine, usePortalPower } from "../api/portal-queries";
import { offeredActions, type PowerAction } from "../lib/power";
import { POWER_WAIT_MS } from "../lib/power";
import { refusalKey } from "../lib/refusal";
import { TypedConfirmDialog } from "./TypedConfirmDialog";

type Phase =
  | { kind: "checking" }
  | {
      kind: "refused";
      code: (typeof BACKUP_ERRORS)[number] | "other";
      seen: string;
    }
  | { kind: "ok"; snapshots: number };

type StopAction = Extract<PowerAction, "shutdown" | "forceOff">;
type Wait = "off" | "waiting" | "timedOut";

interface RestoreDialogProps {
  machine: PortalMachineDetail;
  backup: PortalBackup;
  onClose: () => void;
}

/**
 * One dialog for a restore: it checks the backup first, then says what is
 * lost and asks for the machine's name. A running machine can be shut down
 * from it, and the check runs again by itself once the machine has stopped.
 * Mounted only while open.
 */
export function RestoreDialog({
  machine,
  backup,
  onClose,
}: RestoreDialogProps) {
  const { t } = useTranslation("portal");
  const settle = useSaveOutcome();
  const { mutateAsync: sendCheck } = usePortalRestoreCheck(machine.id);
  const restore = usePortalRestore(machine.id);
  const power = usePortalPower(machine.id);
  const [phase, setPhase] = useState<Phase>({ kind: "checking" });
  const [round, setRound] = useState(0);
  const [asking, setAsking] = useState<StopAction | null>(null);
  const [wait, setWait] = useState<Wait>("off");
  const [restoreError, setRestoreError] = useState<string | null>(null);
  // The machine is read every 2 s while it is waited for.
  const live = usePortalMachine(machine.id, wait === "waiting").data;
  const current = live?.state ?? machine.state;
  const stateRef = useRef(current);
  useEffect(() => {
    stateRef.current = current;
  });
  const time = formatDateTime(backup.time);
  // What the person types: the name as the page shows it, trimmed, or the
  // fixed word when the machine has none (the server never takes it empty).
  const trimmed = machine.name.trim();
  const name = trimmed === "" ? "restore" : trimmed;

  const checkAgain = () => {
    setPhase({ kind: "checking" });
    setWait("off");
    setAsking(null);
    setRound((n) => n + 1);
  };

  useEffect(() => {
    // Only the newest check counts, and none once the dialog is gone or
    // another began: the cleanup retires this one. A check nobody waits for
    // reports nothing.
    let mine = true;
    sendCheck(backup.id).then(
      (r) => {
        if (mine) {
          setPhase({ kind: "ok", snapshots: r.snapshots });
        }
      },
      (e: unknown) => {
        if (mine) {
          setPhase({
            kind: "refused",
            code: refusalKey(e, BACKUP_ERRORS),
            seen: stateRef.current,
          });
        }
      },
    );
    return () => {
      mine = false;
    };
    // `round` is the trigger: it is bumped to check again.
  }, [backup.id, round, sendCheck]);

  useEffect(() => {
    if (wait !== "waiting") return;
    const timer = setTimeout(() => {
      setWait("timedOut");
    }, POWER_WAIT_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [wait]);

  // Stopped by any route (this dialog, the guest, a slow shutdown): check again.
  // On a change to stopped since the last read or the refusal, so a stale
  // answer cannot loop.
  const refusedRunning =
    phase.kind === "refused" && phase.code === "machine_running";
  const seen = phase.kind === "refused" ? phase.seen : "";
  const previous = useRef(current);
  useEffect(() => {
    if (
      refusedRunning &&
      current === "stopped" &&
      (seen !== "stopped" || previous.current !== "stopped")
    ) {
      setPhase({ kind: "checking" });
      setWait("off");
      setAsking(null);
      setRound((n) => n + 1);
    }
  }, [refusedRunning, current, seen]);
  useEffect(() => {
    previous.current = current;
  });

  const stops = offeredActions(machine, false).filter(
    (d): d is typeof d & { action: StopAction } =>
      d.action === "shutdown" || d.action === "forceOff",
  );
  const stopLabel = (a: StopAction) =>
    a === "shutdown" ? t("backups.shutDown") : t("backups.forceOff");

  let description: string;
  let body: React.ReactNode = null;
  if (phase.kind === "checking") {
    description = t("backups.checkingBackup");
  } else if (phase.kind === "ok") {
    description =
      phase.snapshots > 0
        ? t("backups.lostSnapshots", { time, count: phase.snapshots })
        : t("backups.lost", { time });
    if (restoreError !== null) {
      body = (
        <p role="alert" className="text-sm text-destructive">
          {restoreError}
        </p>
      );
    }
  } else {
    description = t(`backups.errors.${phase.code}`);
    if (phase.code === "machine_running") {
      body = (
        <div className="space-y-2">
          {wait === "off" && stops.length === 0 && (
            <Button variant="outline" size="sm" onClick={checkAgain}>
              {t("backups.checkAgain")}
            </Button>
          )}
          {wait === "off" && stops.length > 0 && asking === null && (
            <div className="flex flex-wrap gap-2">
              {stops.map((d) => (
                <Button
                  key={d.action}
                  variant="outline"
                  size="sm"
                  disabled={power.isPending}
                  onClick={() => {
                    setAsking(d.action);
                  }}
                >
                  {stopLabel(d.action)}
                </Button>
              ))}
            </div>
          )}
          {wait === "off" && stops.length > 0 && asking !== null && (
            <div className="space-y-2">
              <p className="text-sm">
                {asking === "shutdown"
                  ? t("backups.askShutDown")
                  : t("backups.askForceOff")}
              </p>
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="destructive"
                  size="sm"
                  disabled={power.isPending}
                  onClick={() => {
                    power.mutate(asking, {
                      onSuccess: () => {
                        setAsking(null);
                        setWait("waiting");
                        // What it was asked to leave: a read of stopped now counts.
                        setPhase((p) =>
                          p.kind === "refused" ? { ...p, seen: "running" } : p,
                        );
                      },
                    });
                  }}
                >
                  {stopLabel(asking)}
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setAsking(null);
                  }}
                >
                  {t("backups.cancel")}
                </Button>
              </div>
            </div>
          )}
          {wait === "waiting" && (
            <p
              role="status"
              className="flex items-center gap-1.5 text-sm text-muted-foreground"
            >
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              {t("backups.waiting")}
            </p>
          )}
          {wait === "timedOut" && (
            <div className="space-y-2">
              <p role="status" className="text-sm text-muted-foreground">
                {t("backups.stillWaiting")}
              </p>
              <Button variant="outline" size="sm" onClick={checkAgain}>
                {t("backups.checkAgain")}
              </Button>
            </div>
          )}
        </div>
      );
    }
  }

  return (
    <TypedConfirmDialog
      name={name}
      title={t("backups.dialogTitle", { time })}
      description={description}
      confirmLabel={t("backups.restore")}
      cancelLabel={
        phase.kind === "ok" || phase.kind === "checking"
          ? t("backups.cancel")
          : t("backups.close")
      }
      confirmable={phase.kind === "ok"}
      busy={restore.isPending}
      keepOpen
      onClose={onClose}
      onConfirm={(typed) => {
        setRestoreError(null);
        settle(
          restore.mutateAsync({
            backupId: backup.id,
            confirmName: typed.trim(),
          }),
          {
            action: t("backups.dialogTitle", { time }),
            onSuccess: onClose,
            onError: (e) => {
              const code = refusalKey(e, BACKUP_ERRORS);
              if (code === "machine_running") {
                // Started since the check: back to the refusal, with a way on.
                setPhase({ kind: "refused", code, seen: stateRef.current });
                setWait("off");
                setAsking(null);
              } else {
                setRestoreError(backupErrorText(e));
              }
            },
            lateFailure: backupErrorText,
          },
        );
      }}
    >
      {body}
    </TypedConfirmDialog>
  );
}
