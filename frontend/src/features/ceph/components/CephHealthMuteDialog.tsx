import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { describeError } from "@/lib/api-error";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useCephHealthMute } from "../api/ceph-queries";
import { isCephTTL, MUTE_PRESETS } from "../lib/health-mute";

interface CephHealthMuteDialogProps {
  clusterId: string;
  /** The check to mute; the dialog is open while it is set. */
  code: string | null;
  onClose: () => void;
}

/** Proxmox's Mute dialog (HealthMute.js): how long, and whether it survives the check getting worse. */
export function CephHealthMuteDialog({
  clusterId,
  code,
  onClose,
}: CephHealthMuteDialogProps) {
  const { t } = useTranslation("ceph");
  const id = useId();
  const [ttl, setTtl] = useState("");
  const [sticky, setSticky] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const mute = useCephHealthMute();
  const settle = useSaveOutcome();

  const trimmed = ttl.trim();
  const invalid = trimmed !== "" && !isCephTTL(trimmed);

  function handleMute(checked: string) {
    setError(null);
    settle(
      mute.mutateAsync({
        clusterId,
        code: checked,
        value: true,
        ttl: trimmed,
        sticky,
      }),
      {
        action: t("muteFailed", { code: checked }),
        onSuccess: onClose,
        onError: (err) => {
          setError(describeError(err));
        },
      },
    );
  }

  return (
    <Dialog
      open={code !== null}
      onOpenChange={(open: boolean) => {
        if (!open) onClose();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("muteTitle", { code: code ?? "" })}</DialogTitle>
          <DialogDescription>{t("muteDesc")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor={`${id}-ttl`}>{t("muteDuration")}</Label>
            <Input
              id={`${id}-ttl`}
              value={ttl}
              maxLength={64}
              aria-invalid={invalid}
              onChange={(e) => {
                setTtl(e.target.value);
              }}
            />
            <div className="flex flex-wrap gap-1.5">
              {MUTE_PRESETS.map((p) => (
                <Button
                  key={p.ttl}
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setTtl(p.ttl);
                  }}
                >
                  {t(p.key)}
                </Button>
              ))}
            </div>
            <p
              className={
                invalid
                  ? "text-sm text-destructive"
                  : "text-sm text-muted-foreground"
              }
            >
              {invalid ? t("muteDurationInvalid") : t("muteDurationHint")}
            </p>
          </div>
          <div className="flex items-center gap-2">
            <Checkbox
              id={`${id}-sticky`}
              checked={sticky}
              onCheckedChange={(v) => {
                setSticky(v === true);
              }}
            />
            <Label htmlFor={`${id}-sticky`} className="text-sm font-normal">
              {t("muteKeep")}
            </Label>
          </div>
          {error !== null && (
            <p className="text-sm text-destructive">{error}</p>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button
            disabled={code === null || invalid || mute.isPending}
            onClick={() => {
              if (code !== null) handleMute(code);
            }}
          >
            {mute.isPending ? t("muteWorking") : t("mute")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
