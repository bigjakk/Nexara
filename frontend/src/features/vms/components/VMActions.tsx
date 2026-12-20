import { useState } from "react";
import { createPortal } from "react-dom";
import {
  Camera,
  ChevronDown,
  Copy,
  ArrowRightLeft,
  MoreHorizontal,
  Trash2,
  FileBox,
  HeartPulse,
  Rocket,
} from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useVMAction } from "../api/vm-queries";
import { useStopOverrule } from "../lib/useStopOverrule";
import { CheckField } from "@/components/page/Field";
import { TaskProgressBanner } from "./TaskProgressBanner";
import {
  actionVerb,
  lifecycleActions,
  managementActions,
  useGuestActionAllowed,
  type ActionConfig,
  type ManagementAction,
} from "../lib/vm-action-defs";
import type { VMAction, VMActionOptions, ResourceKind } from "../types/vm";
import { cn } from "@/lib/utils";
import { guestState } from "@/lib/guest-state";

/** Map a completed lifecycle action to the expected VM status. */
function expectedStatus(action: VMAction): string | null {
  switch (action) {
    case "start":
    case "reboot":
    case "resume":
      return "running";
    case "stop":
    case "shutdown":
    case "hibernate":
      return "stopped";
    case "suspend":
      return "suspended";
    default:
      return null;
  }
}

interface VMActionsProps {
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  status: string;
  /** A running VM's halted QEMU state (VMResponse.run_state). */
  runState?: string | undefined;
  /** The guest's Proxmox lock (VMResponse.lock_state). */
  lockState?: string | undefined;
  name: string;
  template?: boolean;
  onSnapshot?: () => void;
  onClone: () => void;
  onCloneToTemplate?: () => void;
  onDeploy?: () => void;
  onMigrate: () => void;
  onDestroy: () => void;
  onConvertToTemplate?: () => void;
  /** Proxmox's Manage HA, in More; left out without manage:ha. */
  onManageHA?: (() => void) | undefined;
  /** Shown first in the row: the page's primary action (its console button). */
  children?: React.ReactNode;
  /**
   * Where the running task's banner goes. Without it the banner sits under
   * the buttons; a page that puts the buttons in its header gives it a
   * full-width place of its own.
   */
  bannerContainer?: HTMLElement | null | undefined;
}

export function VMActions({
  clusterId,
  resourceId,
  kind,
  status,
  runState,
  lockState,
  name,
  template,
  onSnapshot,
  onClone,
  onCloneToTemplate,
  onDeploy,
  onMigrate,
  onDestroy,
  onConvertToTemplate,
  onManageHA,
  children,
  bannerContainer,
}: VMActionsProps) {
  const queryClient = useQueryClient();
  const actionMutation = useVMAction();
  const allowed = useGuestActionAllowed();
  const [confirmAction, setConfirmAction] = useState<ActionConfig | null>(null);
  const [activeUpid, setActiveUpid] = useState<string | null>(null);
  const [lastAction, setLastAction] = useState<VMAction | null>(null);
  // A failed task's UPID: its banner stays, saying why, until the next action.
  const [failedUpid, setFailedUpid] = useState<string | null>(null);

  const normalizedStatus = status.toLowerCase();
  const isPending = actionMutation.isPending || activeUpid !== null;
  // A shutdown that hangs holds the guest: Stop stays offered while this page's
  // own shutdown runs, to overrule it.
  const ownShutdown = activeUpid !== null && lastAction === "shutdown";
  const blocked = (config: ActionConfig) =>
    isPending && !(ownShutdown && config.action === "stop");
  const overrule = useStopOverrule(
    clusterId,
    resourceId,
    kind,
    confirmAction?.action === "stop",
    ownShutdown,
  );

  function dispatchAction(action: VMAction, options?: VMActionOptions) {
    setLastAction(action);
    setFailedUpid(null);
    actionMutation.mutate(
      { clusterId, resourceId, kind, action, options },
      {
        onSuccess: (data) => {
          setActiveUpid(data.upid);
          setConfirmAction(null);
        },
      },
    );
  }

  function handleTaskComplete(success: boolean) {
    // Optimistically update the cached VM data with the expected status
    // so the page reflects the new state immediately (the collector will
    // sync the DB on its next cycle). Not for a failed task: the guest is as
    // it was, and the banner unmounting at once hid Proxmox's reason.
    if (!success) setFailedUpid((failed) => activeUpid ?? failed);
    if (success && lastAction) {
      const newStatus = expectedStatus(lastAction);
      if (newStatus) {
        const queryKey = [
          "clusters",
          clusterId,
          kind === "ct" ? "containers" : "vms",
          resourceId,
        ];
        queryClient.setQueryData(
          queryKey,
          (old: Record<string, unknown> | undefined) => {
            if (!old) return old;
            // A finished power task leaves no halted QEMU state, as the
            // server's own write after it (UpdateVMStatus) says.
            return { ...old, status: newStatus, run_state: "" };
          },
        );
      }
    }
    setActiveUpid(null);
    setLastAction(null);
  }

  function handleClick(config: ActionConfig) {
    if (config.needsConfirm) {
      setConfirmAction(config);
    } else {
      dispatchAction(config.action);
    }
  }

  // The actions are ranked rather than laid out ten abreast: the power action
  // that fits the guest's state is a button, its alternatives fold in beside
  // it, and what is rarely wanted or cannot be undone sits behind "More".
  // A halted VM is offered what Proxmox does for its QEMU state.
  const powerActions = lifecycleActions.filter(
    (a) =>
      a.showWhen(guestState(status, runState, lockState), kind) &&
      allowed(a.action, kind),
  );
  // The menus' rules (vm-action-defs), a hibernated VM's lock included.
  const manages = (action: ManagementAction) =>
    managementActions.some(
      (a) =>
        a.action === action &&
        a.showWhen(guestState(status, undefined, lockState), kind, template),
    );
  // Where resuming is offered it leads: it is what the guest waits for.
  const primaryPower =
    powerActions.find((a) => a.action === "resume") ?? powerActions[0];
  const otherPower = powerActions.filter((a) => a !== primaryPower);
  const canConvert =
    manages("convert-to-template") &&
    onConvertToTemplate &&
    allowed("convert-to-template", kind);
  const canClone = manages("clone") && allowed("clone", kind);
  const canCloneToTemplate =
    manages("clone-to-template") &&
    onCloneToTemplate &&
    allowed("clone-to-template", kind);
  const canDestroy = allowed("destroy", kind);
  // What the More menu holds once the role is counted; it goes when that is nothing.
  const anyMore =
    canClone ||
    canCloneToTemplate ||
    canConvert ||
    onManageHA !== undefined ||
    canDestroy;

  const banner = (
    <TaskProgressBanner
      clusterId={clusterId}
      upid={activeUpid ?? failedUpid}
      onComplete={handleTaskComplete}
      description={`${lastAction ?? "action"} ${name}`}
    />
  );

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        {children}

        {primaryPower && (
          <div className="flex">
            <Button
              variant="outline"
              size="sm"
              className={cn(
                "gap-1.5",
                otherPower.length > 0 && "rounded-r-none",
              )}
              disabled={blocked(primaryPower)}
              onClick={() => {
                handleClick(primaryPower);
              }}
            >
              {primaryPower.icon}
              {primaryPower.label}
            </Button>
            {otherPower.length > 0 && (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    variant="outline"
                    size="sm"
                    className="rounded-l-none border-l-0 px-2"
                    aria-label="More power actions"
                    disabled={otherPower.every(blocked)}
                  >
                    <ChevronDown />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start">
                  {otherPower.map((config) => (
                    <DropdownMenuItem
                      key={config.action}
                      className="gap-2"
                      disabled={blocked(config)}
                      onClick={() => {
                        handleClick(config);
                      }}
                    >
                      {config.icon}
                      {config.label}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>
        )}

        {manages("snapshot") && onSnapshot && allowed("snapshot", kind) && (
          <Button
            variant="outline"
            size="sm"
            className="gap-1.5"
            disabled={isPending}
            onClick={onSnapshot}
          >
            <Camera className="h-4 w-4" />
            Snapshot
          </Button>
        )}

        {template && onDeploy && allowed("deploy", kind) && (
          <Button
            variant="outline"
            size="sm"
            className="gap-1.5"
            disabled={isPending}
            onClick={onDeploy}
          >
            <Rocket className="h-4 w-4" />
            Deploy from template
          </Button>
        )}

        {manages("migrate") && allowed("migrate", kind) && (
          <Button
            variant="outline"
            size="sm"
            className="gap-1.5"
            disabled={isPending}
            onClick={onMigrate}
          >
            <ArrowRightLeft className="h-4 w-4" />
            Migrate
          </Button>
        )}

        {anyMore && (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button
                variant="outline"
                size="sm"
                className="px-2"
                aria-label="More actions"
                disabled={isPending}
              >
                <MoreHorizontal />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              {canClone && (
                <DropdownMenuItem className="gap-2" onClick={onClone}>
                  <Copy className="h-4 w-4" />
                  Clone
                </DropdownMenuItem>
              )}
              {canCloneToTemplate && (
                <DropdownMenuItem className="gap-2" onClick={onCloneToTemplate}>
                  <FileBox className="h-4 w-4" />
                  Clone to template
                </DropdownMenuItem>
              )}
              {canConvert && (
                <DropdownMenuItem
                  className="gap-2"
                  onClick={onConvertToTemplate}
                >
                  <FileBox className="h-4 w-4" />
                  Convert to template
                </DropdownMenuItem>
              )}
              {onManageHA && (
                <DropdownMenuItem className="gap-2" onClick={onManageHA}>
                  <HeartPulse className="h-4 w-4" />
                  Manage HA
                </DropdownMenuItem>
              )}
              {canDestroy && (
                <>
                  <DropdownMenuSeparator />
                  {/* A running guest cannot be destroyed; the item says so by
                    being unavailable rather than by vanishing. */}
                  <DropdownMenuItem
                    className="gap-2 text-destructive focus:text-destructive"
                    disabled={normalizedStatus === "running"}
                    onClick={onDestroy}
                  >
                    <Trash2 className="h-4 w-4" />
                    Destroy
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>

      {bannerContainer != null ? createPortal(banner, bannerContainer) : banner}

      {/* Confirmation dialog */}
      <Dialog
        open={confirmAction !== null}
        onOpenChange={(open) => {
          if (!open) setConfirmAction(null);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {confirmAction && actionVerb(confirmAction)} {name}?
            </DialogTitle>
            <DialogDescription>
              {confirmAction?.consequence ?? (
                <>
                  Are you sure you want to{" "}
                  {confirmAction && actionVerb(confirmAction).toLowerCase()}{" "}
                  <strong>{name}</strong>? This action may cause data loss.
                </>
              )}
            </DialogDescription>
          </DialogHeader>
          {confirmAction?.action === "stop" && overrule.shown && (
            <CheckField {...overrule.field} />
          )}
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                setConfirmAction(null);
              }}
            >
              Cancel
            </Button>
            <Button
              variant="destructive"
              disabled={actionMutation.isPending}
              onClick={() => {
                if (!confirmAction) return;
                dispatchAction(
                  confirmAction.action,
                  confirmAction.action === "stop"
                    ? overrule.options
                    : undefined,
                );
              }}
            >
              {confirmAction && actionVerb(confirmAction)}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
