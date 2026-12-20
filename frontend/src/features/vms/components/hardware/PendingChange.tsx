import { use } from "react";
import { useTranslation } from "react-i18next";
import { RotateCcw } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { PendingChange } from "../../lib/pending-config";
import { RowsReadOnlyContext } from "./read-only";

/**
 * What Proxmox has queued for the VM's next start, as its Hardware tab shows
 * it: blue, where what waits on a Save is amber. The panel's fields show the
 * queued values; these say what runs now.
 */

/** A device row's marker for its queued change. */
export function PendingMarker({
  change,
}: {
  change: PendingChange | undefined;
}) {
  const { t } = useTranslation("vms");
  if (!change) return null;
  if (change.removal) {
    return <Badge variant="info">{t("pendingChange.removalPending")}</Badge>;
  }
  if (change.current === undefined) {
    return <Badge variant="info">{t("pendingChange.addedAtNextStart")}</Badge>;
  }
  // The value running now, shown: a hover title reaches neither touch nor keyboard.
  return (
    <>
      <Badge variant="info">{t("pendingChange.appliesAtNextStart")}</Badge>
      <span className="min-w-0 break-all font-mono text-xs text-muted-foreground">
        {t("pendingChange.nowValue", { value: change.current })}
      </span>
    </>
  );
}

/** Revert for a row's or a group's queued changes; none on a read-only tab. */
export function RevertButton({
  label,
  disabled,
  onRevert,
}: {
  label: string;
  disabled?: boolean | undefined;
  onRevert: () => void;
}) {
  const { t } = useTranslation("vms");
  if (use(RowsReadOnlyContext)) return null;
  return (
    <Button
      variant="ghost"
      size="sm"
      className="h-7 gap-1 px-2"
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={onRevert}
    >
      <RotateCcw className="h-3.5 w-3.5" />
      {t("pendingChange.revert")}
    </Button>
  );
}

/** A group's queued changes: each key's value now and at the next start. */
export function PendingNote({
  changes,
  disabled,
  onRevert,
  perKey,
}: {
  changes: readonly PendingChange[];
  disabled?: boolean | undefined;
  onRevert: (changes: readonly PendingChange[]) => void;
  /** A Revert on each key, not one for the group: Proxmox reverts a row's key. */
  perKey?: boolean | undefined;
}) {
  const { t } = useTranslation("vms");
  if (changes.length === 0) return null;
  const none = t("pendingChange.none");
  return (
    <div className="flex flex-wrap items-start gap-x-3 gap-y-1 rounded-md border border-info/30 bg-info/5 px-3 py-2 text-[12.5px]">
      <div className="min-w-0 flex-1 space-y-0.5">
        <p className="font-medium text-info">
          {t("pendingChange.appliesAtNextStartLong")}
        </p>
        <ul className="space-y-0.5">
          {changes.map((change) => (
            <li
              key={change.key}
              className="flex items-center gap-2 break-all font-mono"
            >
              {t("pendingChange.line", {
                key: change.key,
                current: change.current ?? none,
                next: change.removal
                  ? t("pendingChange.removed")
                  : (change.next ?? none),
              })}
              {perKey && (
                <RevertButton
                  label={t("pendingChange.revertKeys", { keys: change.key })}
                  disabled={disabled}
                  onRevert={() => {
                    onRevert([change]);
                  }}
                />
              )}
            </li>
          ))}
        </ul>
      </div>
      {!perKey && (
        <RevertButton
          label={t("pendingChange.revertKeys", {
            keys: changes.map((c) => c.key).join(", "),
          })}
          disabled={disabled}
          onRevert={() => {
            onRevert(changes);
          }}
        />
      )}
    </div>
  );
}
