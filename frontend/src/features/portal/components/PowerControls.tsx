import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Loader2, Play, Power, RotateCcw, Square, Zap } from "lucide-react";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Button } from "@/components/ui/button";
import type { PortalMachineDetail } from "@/types/api";
import { usePortalPower } from "../api/portal-queries";
import { offeredActions, type PowerAction } from "../lib/power";
import type { PowerStatus } from "../lib/use-power-watch";

const ICONS: Record<PowerAction, typeof Play> = {
  start: Play,
  shutdown: Power,
  forceOff: Square,
  restart: RotateCcw,
  reset: Zap,
};

interface PowerControlsProps {
  machine: PortalMachineDetail;
  readOnly: boolean;
  status: PowerStatus;
  /** Called once the server accepted a request. */
  onRequested: (action: PowerAction) => void;
}

/** The power buttons the caller holds and the state offers; a risky one asks first. */
export function PowerControls({
  machine,
  readOnly,
  status,
  onRequested,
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

  if (offered.length === 0 && status === "idle") return null;
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        {offered.map((def) => {
          const Icon = ICONS[def.action];
          return (
            <Button
              key={def.action}
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={() => {
                if (def.confirm) setAsking(def.action);
                else send(def.action);
              }}
            >
              <Icon className="h-4 w-4" />
              {label(def.action)}
            </Button>
          );
        })}
        {status !== "idle" && (
          <span
            role="status"
            className="flex items-center gap-1.5 text-sm text-muted-foreground"
          >
            {status === "requested" && (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            )}
            {status === "requested"
              ? t("power.requested")
              : t("power.stillWaiting")}
          </span>
        )}
      </div>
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
        destructive={(a) => a === "forceOff" || a === "reset"}
      />
    </div>
  );
}
