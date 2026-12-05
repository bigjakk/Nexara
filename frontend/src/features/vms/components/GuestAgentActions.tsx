import { useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { MoreHorizontal } from "lucide-react";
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
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { CheckField, Field } from "@/components/page/Field";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  useGuestAgentAction,
  useGuestAgentRead,
  useSetGuestUserPassword,
  type GuestAgentActionCommand,
} from "../api/guest-agent-queries";

/** What each action says when it asks first; the others run at once. */
const CONFIRMED: ReadonlySet<GuestAgentActionCommand> = new Set([
  "fsfreeze-freeze",
  "shutdown",
  "suspend-disk",
  "suspend-hybrid",
  "suspend-ram",
]);

const FILESYSTEM_ACTIONS: GuestAgentActionCommand[] = [
  "fsfreeze-freeze",
  "fsfreeze-thaw",
  "fstrim",
];
const POWER_ACTIONS: GuestAgentActionCommand[] = [
  "shutdown",
  "suspend-ram",
  "suspend-disk",
  "suspend-hybrid",
];

/**
 * The Guest agent card's menu: freeze, thaw and trim the filesystems, power
 * the guest down or to sleep through its agent, and set a user's password.
 * Each item shows only to a caller who holds what its route needs.
 */
export function GuestAgentActions({
  clusterId,
  vmId,
}: {
  clusterId: string;
  vmId: string;
}) {
  const { t } = useTranslation("vms");
  const { hasPermission } = usePermissions();
  const action = useGuestAgentAction(clusterId, vmId);
  const [asked, setAsked] = useState<GuestAgentActionCommand | null>(null);
  const [passwordOpen, setPasswordOpen] = useState(false);

  // The menu is the way out of a freeze, so it must not depend on the card's
  // own reads, which a frozen agent refuses: it shows while the agent answers
  // ping, or says its filesystems are frozen.
  const ping = useGuestAgentRead(clusterId, vmId, "ping", true).data?.running;
  const frozen =
    useGuestAgentRead(clusterId, vmId, "fsfreeze-status", true).data?.result ===
    "frozen";

  const canManage = hasPermission("manage", "vm");
  const canPower = hasPermission("execute", "vm");
  const canPassword = canManage && hasPermission("console", "vm");
  if ((!canManage && !canPower) || (ping !== true && !frozen)) return null;

  function run(command: GuestAgentActionCommand) {
    action.mutate(command, {
      onSuccess: () => toast.success(t(`guestAgent.done.${command}`)),
    });
  }
  function choose(command: GuestAgentActionCommand) {
    if (CONFIRMED.has(command)) setAsked(command);
    else run(command);
  }
  const item = (command: GuestAgentActionCommand) => (
    <DropdownMenuItem
      key={command}
      onSelect={() => {
        choose(command);
      }}
    >
      {t(`guestAgent.actions.${command}`)}
    </DropdownMenuItem>
  );

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="icon"
            className="h-7 w-7"
            aria-label={t("guestAgent.menu")}
          >
            <MoreHorizontal className="h-4 w-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {canManage && FILESYSTEM_ACTIONS.map(item)}
          {canManage && canPower && <DropdownMenuSeparator />}
          {canPower && POWER_ACTIONS.map(item)}
          {canPassword && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                onSelect={() => {
                  setPasswordOpen(true);
                }}
              >
                {t("guestAgent.setPassword")}
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>

      <AlertDialog
        open={asked !== null}
        onOpenChange={(open) => {
          if (!open) setAsked(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {asked ? t(`guestAgent.actions.${asked}`) : ""}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {asked ? t(`guestAgent.confirm.${asked}`) : ""}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("guestAgent.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (asked) run(asked);
              }}
            >
              {asked ? t(`guestAgent.actions.${asked}`) : ""}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <SetPasswordDialog
        clusterId={clusterId}
        vmId={vmId}
        open={passwordOpen}
        onOpenChange={setPasswordOpen}
      />
    </>
  );
}

function SetPasswordDialog({
  clusterId,
  vmId,
  open,
  onOpenChange,
}: {
  clusterId: string;
  vmId: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useTranslation("vms");
  const mutation = useSetGuestUserPassword(clusterId, vmId);
  const settle = useSaveOutcome(open ? vmId : null);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [crypted, setCrypted] = useState(false);

  function close() {
    setUsername("");
    setPassword("");
    setCrypted(false);
    mutation.reset();
    onOpenChange(false);
  }

  function submit(e: React.SyntheticEvent) {
    e.preventDefault();
    settle(mutation.mutateAsync({ username, password, crypted }), {
      action: t("guestAgent.setPasswordAction", { username }),
      onSuccess: () => {
        toast.success(t("guestAgent.passwordSet", { username }));
        close();
      },
      onError: () => undefined, // shown below from the mutation's state
    });
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) close();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("guestAgent.setPassword")}</DialogTitle>
          <DialogDescription>
            {t("guestAgent.setPasswordHint")}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="space-y-4">
          <Field label={t("guestAgent.username")} htmlFor="agent-user">
            <Input
              id="agent-user"
              autoComplete="off"
              value={username}
              onChange={(e) => {
                setUsername(e.target.value);
              }}
            />
          </Field>
          <Field label={t("guestAgent.password")} htmlFor="agent-password">
            <Input
              id="agent-password"
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(e) => {
                setPassword(e.target.value);
              }}
            />
          </Field>
          <CheckField
            id="agent-crypted"
            label={t("guestAgent.crypted")}
            checked={crypted}
            onCheckedChange={setCrypted}
          />
          {mutation.isError && (
            <p className="text-sm text-destructive">{mutation.error.message}</p>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={close}>
              {t("guestAgent.cancel")}
            </Button>
            <Button
              type="submit"
              disabled={
                mutation.isPending ||
                username === "" ||
                password.length < 5 ||
                password.length > 1024
              }
            >
              {t("guestAgent.setPassword")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
