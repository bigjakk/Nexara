import { useState } from "react";
import { useTranslation } from "react-i18next";
import { DatabaseBackup, RotateCcw, Trash2 } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { WarningCallout } from "@/components/WarningCallout";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { formatBytes, formatDateTime } from "@/lib/format";
import type {
  PortalBackup,
  PortalMachineDetail,
  PortalOwnBackups,
} from "@/types/api";
import {
  BACKUP_ERRORS,
  madeErrorText,
  usePortalBackupDelete,
  usePortalBackupNow,
  usePortalBackupSchedule,
  usePortalBackups,
} from "../api/portal-backups";
import {
  heldForProvider,
  readOnlyReason,
  restoreIsOpen,
} from "../lib/machine-state";
import { refusalKey } from "../lib/refusal";
import { BackupSchedule } from "./BackupSchedule";
import { RestoreDialog } from "./RestoreDialog";

/**
 * The newest backup failed: say so and, where backups can still be made here,
 * what happens next.
 */
function LastFailure({
  machineId,
  failure,
  available,
  canRetry,
}: {
  machineId: string;
  failure: NonNullable<PortalOwnBackups["last_failure"]>;
  available: boolean;
  canRetry: boolean;
}) {
  const { t } = useTranslation("portal");
  const schedule = usePortalBackupSchedule(machineId).data;
  const date = formatDateTime(failure.at);
  const next =
    available &&
    failure.scheduled &&
    schedule !== undefined &&
    schedule.schedule !== "off"
      ? schedule.next_at
      : null;
  return (
    <div className="pb-3">
      <WarningCallout>
        {failure.scheduled
          ? t("backups.failedScheduled", { date })
          : t("backups.failedByHand", { date })}
        {available &&
          canRetry &&
          !failure.scheduled &&
          ` ${t("backups.failedRetry")}`}
        {next !== null &&
          ` ${t("backups.failedNext", { date: formatDateTime(next) })}`}
      </WarningCallout>
    </div>
  );
}

/** The machine's own backups, newest first, and a restore from any that can be. */
export function BackupsTab({ machine }: { machine: PortalMachineDetail }) {
  const { t } = useTranslation("portal");
  const query = usePortalBackups(machine.id);
  const [restoring, setRestoring] = useState<PortalBackup | null>(null);
  const [removing, setRemoving] = useState<PortalBackup | null>(null);
  // "stopped" once the server answered that this backup needs the machine off.
  const [backingUp, setBackingUp] = useState<"asked" | "stopped" | null>(null);
  const settleBackup = useSaveOutcome(backingUp);
  const makeNow = usePortalBackupNow(machine.id);
  const remove = usePortalBackupDelete(machine.id);

  if (query.isPending) return <Skeleton className="h-32 w-full" />;
  if (query.data === undefined) {
    return (
      <p role="alert" className="text-sm text-muted-foreground">
        {t("backups.loadFailed")}
      </p>
    );
  }
  const data = query.data;
  if (data.unavailable === "ask_provider") {
    return (
      <p className="text-sm text-muted-foreground">
        {t("backups.askProvider")}
      </p>
    );
  }

  const canRestore = machine.permissions.includes("backup.restore");
  const canCreate = machine.permissions.includes("backup.create");
  const canDelete = machine.permissions.includes("backup.delete");
  const own = data.own_backups;
  const ownOn = own?.available === true;
  const open = restoreIsOpen(data.restore) || restoreIsOpen(machine.restore);
  // From the machine read, which is kept fresh: the listing is not re-read.
  const held = heldForProvider(machine.restore);
  const blocked =
    readOnlyReason(machine) !== null ||
    open ||
    held ||
    data.restores_left_today <= 0;
  // Back up now and Delete wait for the same things as a restore, but not for the restore limit.
  // The server's raw hold covers a retryable failed restore too, which the machine read's flag does not.
  const rawHeld = held || own?.held === true;
  const changesBlocked = readOnlyReason(machine) !== null || open || rawHeld;
  // The raw hold's own words (the machine read's hold has its line below), first: it holds Delete too.
  const told = machine.restore?.provider_told === true;
  const holdReason =
    rawHeld && !held
      ? t(told ? "backups.madeHeld" : "backups.madeHeldUntold")
      : null;
  const makeReason =
    holdReason ??
    (own?.running != null
      ? t("backups.makingSince", {
          time: formatDateTime(own.running.started_at),
        })
      : own !== undefined && own.left_today <= 0
        ? t("backups.noneMadeLeft")
        : null);
  // Why Back up now waits, to those who may make backups; why Delete does, to those who may only delete.
  const reason =
    canCreate && ownOn ? makeReason : canDelete ? holdReason : null;

  const backUp = (step: "asked" | "stopped") => {
    settleBackup(makeNow.mutateAsync(step === "stopped"), {
      action: t("backups.makeNow"),
      onSuccess: () => {
        setBackingUp(null);
      },
      onError: (err) => {
        if (refusalKey(err, BACKUP_ERRORS) === "stopped_backup") {
          setBackingUp("stopped");
          return;
        }
        setBackingUp(null);
        toast.error(madeErrorText(err));
      },
      lateFailure: madeErrorText,
    });
  };

  return (
    <div className="space-y-4">
      <Panel
        title={t("backups.title")}
        aside={
          canRestore &&
          (data.restores_left_today > 0
            ? t("backups.restoresLeft", { count: data.restores_left_today })
            : t("backups.noneLeft"))
        }
        actions={
          canCreate &&
          ownOn && (
            <Button
              size="sm"
              disabled={
                changesBlocked || makeReason !== null || makeNow.isPending
              }
              onClick={() => {
                setBackingUp("asked");
              }}
            >
              <DatabaseBackup className="h-4 w-4" />
              {t("backups.makeNow")}
            </Button>
          )
        }
      >
        {(ownOn || reason !== null) && (
          <p role="status" className="pb-2 text-sm text-muted-foreground">
            {[
              ownOn
                ? t("backups.madeHere", { used: own.count, limit: own.limit })
                : null,
              reason,
            ]
              .filter((x) => x !== null)
              .join(" · ")}
          </p>
        )}
        {held && (
          <p role="status" className="pb-2 text-sm text-muted-foreground">
            {t(told ? "backups.held" : "backups.heldUntold")}
          </p>
        )}
        {own?.last_failure != null && (
          <LastFailure
            machineId={machine.id}
            failure={own.last_failure}
            // Not while staff hold the machine either: neither retry can run.
            available={ownOn && !rawHeld}
            canRetry={canCreate}
          />
        )}
        {data.checking_count > 0 && (
          <p role="status" className="pb-2 text-sm text-muted-foreground">
            {t("backups.checking", { count: data.checking_count })}
          </p>
        )}
        {data.backups.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("backups.empty")}</p>
        ) : (
          <ul className="divide-y">
            {data.backups.map((b) => (
              <li
                key={b.id}
                className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3"
              >
                <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
                  <span className="text-sm">{formatDateTime(b.time)}</span>
                  <span className="text-xs text-muted-foreground">
                    {formatBytes(b.size)}
                  </span>
                  <span className="text-xs text-muted-foreground">
                    {t(`backups.origin.${b.origin ?? "provider"}`)}
                  </span>
                  {b.status === "deleting" && (
                    <Badge variant="outline">{t("backups.deleting")}</Badge>
                  )}
                  {b.status === "unavailable" && (
                    <Badge variant="outline">{t("backups.unavailable")}</Badge>
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  {canRestore && b.status === "available" && (
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={blocked}
                      onClick={() => {
                        setRestoring(b);
                      }}
                    >
                      <RotateCcw className="h-4 w-4" />
                      {t("backups.restore")}
                    </Button>
                  )}
                  {canDelete &&
                    b.status !== "deleting" &&
                    (b.origin ?? "provider") !== "provider" && (
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={changesBlocked || remove.isPending}
                        onClick={() => {
                          setRemoving(b);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                        {t("backups.delete")}
                      </Button>
                    )}
                </div>
              </li>
            ))}
          </ul>
        )}
        <ConfirmDeleteDialog
          target={backingUp}
          onClose={() => {
            setBackingUp(null);
          }}
          onConfirm={backUp}
          keepOpen
          confirmDisabled={makeNow.isPending}
          title={() => t("backups.makeTitle")}
          description={(step) => (
            <>
              {step === "stopped" ? (
                <span role="alert">{t("backups.makeStopped")}</span>
              ) : (
                t(
                  machine.state === "stopped"
                    ? "backups.makeAsIs"
                    : "backups.makeDescription",
                )
              )}
              {own !== undefined &&
                own.limit > 0 &&
                own.count >= own.limit &&
                ` ${t("backups.makeReplaces")}`}
            </>
          )}
          confirmLabel={t("backups.makeConfirm")}
          cancelLabel={t("backups.cancel")}
          destructive={false}
        />
        <ConfirmDeleteDialog
          target={removing}
          onClose={() => {
            setRemoving(null);
          }}
          onConfirm={(b) => {
            remove.mutate(b.id);
          }}
          title={() => t("backups.deleteTitle")}
          description={(b) =>
            t("backups.deleteDescription", { time: formatDateTime(b.time) })
          }
          confirmLabel={t("backups.deleteConfirm")}
          cancelLabel={t("backups.cancel")}
        />
        {restoring !== null && (
          <RestoreDialog
            key={restoring.id}
            machine={machine}
            backup={restoring}
            onClose={() => {
              setRestoring(null);
            }}
          />
        )}
      </Panel>
      {own !== undefined && (
        <BackupSchedule
          machine={machine}
          canEdit={canCreate}
          readOnly={readOnlyReason(machine) !== null}
          available={ownOn}
        />
      )}
    </div>
  );
}
