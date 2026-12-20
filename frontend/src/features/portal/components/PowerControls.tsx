import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  ChevronDown,
  Loader2,
  Play,
  Power,
  RotateCcw,
  Square,
  Zap,
} from "lucide-react";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";
import type { PortalMachineDetail } from "@/types/api";
import { usePortalPower } from "../api/portal-queries";
import { offeredActions, powerDef, type PowerAction } from "../lib/power";
import type { PowerStatus } from "../lib/use-power-watch";

const ICONS: Record<PowerAction, typeof Play> = {
  start: Play,
  startFresh: Play,
  shutdown: Power,
  forceOff: Square,
  restart: RotateCcw,
  reset: Zap,
};

function PowerIcon({ action }: { action: PowerAction }) {
  const Icon = ICONS[action];
  return <Icon className="h-4 w-4" />;
}

interface PowerControlsProps {
  machine: PortalMachineDetail;
  readOnly: boolean;
  status: PowerStatus;
  /** Called once the server accepted a request. */
  onRequested: (action: PowerAction) => void;
  /**
   * "row": a button for each action (a phone's Power panel). "split": the
   * first on a button and the rest in its menu, as the staff guest page's
   * power button (the page header on a computer).
   */
  layout?: "row" | "split";
}

/** The power buttons the caller holds and the state offers; a risky one asks first. */
export function PowerControls({
  machine,
  readOnly,
  status,
  onRequested,
  layout = "row",
}: PowerControlsProps) {
  const { t } = useTranslation("portal");
  const power = usePortalPower(machine.id);
  const [asking, setAsking] = useState<PowerAction | null>(null);
  const offered = offeredActions(machine, readOnly);
  // "Still waiting" is a note, not a lock: the buttons come back with it.
  const busy = power.isPending || status === "requested";

  const send = (action: PowerAction) => {
    power.mutate(action, {
      onSuccess: () => {
        onRequested(action);
      },
    });
  };

  const label = (action: PowerAction) =>
    action === "start" && machine.state !== "stopped"
      ? t("power.resume")
      : t(`power.${action}`);
  const choose = (action: PowerAction) => {
    if (powerDef(action).confirm) setAsking(action);
    else send(action);
  };
  const statusNote = status !== "idle" && (
    <span
      role="status"
      className="flex items-center gap-1.5 text-sm text-muted-foreground"
    >
      {status === "requested" && (
        <Loader2 className="h-3.5 w-3.5 animate-spin" />
      )}
      {status === "requested" ? t("power.requested") : t("power.stillWaiting")}
    </span>
  );
  const [main, ...rest] = offered;

  if (offered.length === 0 && status === "idle") return null;
  return (
    <div className="space-y-2">
      {layout === "split" ? (
        <div className="flex flex-wrap items-center gap-2">
          {statusNote}
          {main !== undefined && (
            <div className="flex">
              <Button
                variant="outline"
                size="sm"
                className={cn(rest.length > 0 && "rounded-r-none")}
                disabled={busy}
                onClick={() => {
                  choose(main.action);
                }}
              >
                <PowerIcon action={main.action} />
                {label(main.action)}
              </Button>
              {rest.length > 0 && (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button
                      variant="outline"
                      size="sm"
                      className="rounded-l-none border-l-0 px-2"
                      aria-label={t("power.more")}
                      disabled={busy}
                    >
                      <ChevronDown className="h-4 w-4" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    {rest.map((def) => (
                      <DropdownMenuItem
                        key={def.action}
                        className="gap-2"
                        onClick={() => {
                          choose(def.action);
                        }}
                      >
                        <PowerIcon action={def.action} />
                        {label(def.action)}
                      </DropdownMenuItem>
                    ))}
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
            </div>
          )}
        </div>
      ) : (
        <div className="flex flex-wrap items-center gap-2">
          {offered.map((def) => (
            <Button
              key={def.action}
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={() => {
                choose(def.action);
              }}
            >
              <PowerIcon action={def.action} />
              {label(def.action)}
            </Button>
          ))}
          {statusNote}
        </div>
      )}
      <ConfirmDeleteDialog
        target={asking}
        onClose={() => {
          setAsking(null);
        }}
        onConfirm={send}
        title={(a) => label(a) + "?"}
        description={(a) => t(`power.confirm.${a}`)}
        confirmLabel={(a) => label(a)}
        cancelLabel={t("power.confirm.cancel")}
        destructive={(a) =>
          a === "startFresh" || a === "forceOff" || a === "reset"
        }
      />
    </div>
  );
}
