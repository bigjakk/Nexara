import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { useSingleFlight } from "@/features/access/components/accessSaves";
import { holdFocusInDialog } from "@/features/access/components/holdFocusInDialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import {
  confirmDetailString,
  confirmRequiredFromError,
  type ConfirmRequired,
} from "@/lib/confirm-gate";
import type { UserListItem } from "@/types/api";
import { useDeleteUser } from "../api/rbac-queries";

/** One machine of the owns_machines refusal (internal/api/handlers/users_delete.go). */
interface OwnedMachine {
  id: string;
  name: string;
  cluster_name: string;
  vmid: number;
}

function isOwnedMachine(m: unknown): m is OwnedMachine {
  const o = m as Partial<OwnedMachine> | null;
  return (
    typeof o?.id === "string" &&
    typeof o.name === "string" &&
    typeof o.cluster_name === "string" &&
    typeof o.vmid === "number"
  );
}

/**
 * The refusal's machines, and whether every row it sent is one: its confirm
 * value covers them all, so it is used only when all of them are shown.
 */
function ownedMachines(gate: ConfirmRequired): {
  machines: OwnedMachine[];
  complete: boolean;
} {
  const raw = gate.details["machines"];
  const rows: unknown[] = Array.isArray(raw) ? raw : [];
  const machines = rows.filter(isOwnedMachine);
  return { machines, complete: machines.length === rows.length };
}

interface DeleteUserDialogProps {
  user: UserListItem;
  onClose: () => void;
}

/**
 * Deletes an account after a confirm. The server refuses one that owns portal
 * machines with the machines (owns_machines); the dialog then lists them and
 * offers to detach them with the account, resending with the refusal's confirm
 * value, which pins the delete to the machines it shows. Mounted only while
 * open, and held open while the request is out.
 */
export function DeleteUserDialog({ user, onClose }: DeleteUserDialogProps) {
  const { t } = useTranslation("admin");
  const deleteUser = useDeleteUser();
  const deleteOnce = useSingleFlight(deleteUser.mutateAsync);
  const settle = useSaveOutcome();
  const [gate, setGate] = useState<ConfirmRequired | null>(null);
  const [changed, setChanged] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const send = (detachMachines?: string) => {
    const sent = deleteOnce({ id: user.id, detachMachines });
    if (sent === null) return;
    setError(null);
    settle(sent, {
      action: t("deletingUser", { email: user.email }),
      onSuccess: onClose,
      onError: (err) => {
        const refusal = confirmRequiredFromError(
          err,
          ["owns_machines"],
          user.id,
        );
        if (refusal === null) {
          setError(describeError(err));
          return;
        }
        // A refusal of the detach itself: the machines changed since the list.
        setChanged(detachMachines !== undefined);
        setGate(refusal);
      },
    });
  };

  const service = user.auth_source === "service";
  const title = service ? "serviceUsers.delete" : "deleteUser";
  const { machines, complete } =
    gate === null ? { machines: [], complete: false } : ownedMachines(gate);
  const confirm =
    gate !== null && complete ? confirmDetailString(gate, "confirm") : null;
  // Owns machines, none of which the caller may see.
  const onlyHidden = gate !== null && machines.length === 0;

  return (
    <AlertDialog
      open
      onOpenChange={(open) => {
        if (!open && !deleteUser.isPending) onClose();
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t(title)}</AlertDialogTitle>
          <AlertDialogDescription>
            {gate === null
              ? service
                ? t("serviceUsers.deleteConfirm", { name: user.email })
                : t("deleteUserConfirm", { email: user.email })
              : onlyHidden
                ? t("deleteUserOnlyHiddenMachines", { email: user.email })
                : t("deleteUserOwnsMachines", { email: user.email })}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {gate !== null && !onlyHidden && (
          <div className="space-y-2 text-sm">
            <ul className="divide-y border-y">
              {machines.map((m) => (
                <li
                  key={m.id}
                  className="flex flex-wrap items-baseline gap-x-2 py-1.5"
                >
                  <span className="font-medium">
                    {m.name || t("deleteUserMachineVmid", { vmid: m.vmid })}
                  </span>
                  <span className="text-muted-foreground">
                    {t("deleteUserMachineWhere", {
                      cluster: m.cluster_name,
                      vmid: m.vmid,
                    })}
                  </span>
                </li>
              ))}
            </ul>
            {gate.details["hidden"] === true && (
              <p className="text-destructive">
                {t("deleteUserHiddenMachines")}
              </p>
            )}
            <p className="text-muted-foreground">
              {t("deleteUserKeepMachine")}
            </p>
          </div>
        )}
        {changed && <p className="text-sm">{t("deleteUserMachinesChanged")}</p>}
        {error !== null && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={deleteUser.isPending}>
            {t("common:cancel")}
          </AlertDialogCancel>
          <Button
            variant="destructive"
            disabled={
              deleteUser.isPending || (gate !== null && confirm === null)
            }
            onClick={(e) => {
              // A double-click is one decision: its second click would land on
              // Detach and delete before anyone could read the list.
              if (e.detail > 1) return;
              holdFocusInDialog(e);
              send(confirm ?? undefined);
            }}
          >
            {deleteUser.isPending
              ? t("common:deleting")
              : gate === null
                ? t(title)
                : t("detachAndDelete")}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
