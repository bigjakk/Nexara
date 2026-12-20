import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Power, RotateCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { missingNeeds, usePBSProbe } from "../api/pbs-server-queries";
import {
  usePBSPower,
  usePBSPVEStorages,
  useRunningTasks,
  type PBSPowerCommand,
} from "./status-queries";

/** PBS lists at most this many running tasks (the Running Tasks card's own limit). */
const RUNNING_LIMIT = 100;

/**
 * The header's Reboot and Shutdown, in one menu. Each asks first, in the
 * consequence's words, with how many tasks are running on the server now.
 */
export function PBSPowerActions({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const [command, setCommand] = useState<PBSPowerCommand | null>(null);
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="outline" size="sm" className="gap-1.5">
            <Power className="h-3.5 w-3.5" />
            {t("status.power.menu")}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem
            className="gap-2"
            onClick={() => {
              setCommand("reboot");
            }}
          >
            <RotateCw className="h-4 w-4" />
            {t("status.power.reboot")}
          </DropdownMenuItem>
          <DropdownMenuItem
            className="gap-2 text-destructive focus:text-destructive"
            onClick={() => {
              setCommand("shutdown");
            }}
          >
            <Power className="h-4 w-4" />
            {t("status.power.shutdown")}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {command !== null && (
        <PowerConfirm
          pbsId={pbsId}
          command={command}
          onClose={() => {
            setCommand(null);
          }}
        />
      )}
    </>
  );
}

function PowerConfirm({
  pbsId,
  command,
  onClose,
}: {
  pbsId: string;
  command: PBSPowerCommand;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-server");
  const running = useRunningTasks(pbsId);
  const storages = usePBSPVEStorages(pbsId).data ?? [];
  const probe = usePBSProbe(pbsId);
  const power = usePBSPower(pbsId);
  const settle = useSaveOutcome(pbsId);
  const [error, setError] = useState<string | null>(null);
  const refused = missingNeeds(probe.data).some((need) => need.id === "power");
  const count = running.data?.length;

  return (
    <AlertDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {t(`status.power.${command}Title`)}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {t(`status.power.${command}Body`)}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <div className="space-y-2 text-sm">
          {count !== undefined && count > 0 && (
            <p className="font-medium">
              {count >= RUNNING_LIMIT
                ? t("status.power.runningMany", { count: RUNNING_LIMIT })
                : t("status.power.running", { count })}
            </p>
          )}
          {storages.length > 0 && (
            <p>
              {t("status.power.storages", {
                list: storages
                  .map((s) => `${s.storage} (${s.cluster})`)
                  .join(", "),
              })}
            </p>
          )}
          {refused && (
            <p className="text-amber-700 dark:text-amber-400">
              {t("status.power.missing")}
            </p>
          )}
          {error !== null && <p className="text-destructive">{error}</p>}
        </div>
        <AlertDialogFooter>
          <AlertDialogCancel>{t("status.power.cancel")}</AlertDialogCancel>
          <AlertDialogAction
            disabled={power.isPending}
            className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            onClick={(e) => {
              // Stay open for a failure; the dialog closes itself on success.
              e.preventDefault();
              setError(null);
              settle(power.mutateAsync(command), {
                action: t(`status.power.${command}Action`),
                onSuccess: onClose,
                onError: (err) => {
                  setError(describeError(err));
                },
              });
            }}
          >
            {t(`status.power.${command}`)}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
