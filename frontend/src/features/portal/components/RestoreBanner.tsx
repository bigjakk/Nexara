import { useTranslation } from "react-i18next";
import { Loader2 } from "lucide-react";

import { formatDateTime } from "@/lib/format";
import type { PortalRestore } from "@/types/api";
import { restoreIsOpen } from "../lib/machine-state";

/** How long the sentence about an ended restore stays on the overview. */
const ENDED_SHOWN_MS = 24 * 60 * 60 * 1000;

const STAFF_FLAGGED: ReadonlySet<string> = new Set([
  "failed_locked",
  "failed_gone",
  "failed_unknown",
  "finalize_failed",
]);

/** The outcomes whose plain sentence says the provider was told. */
const TELLS_PROVIDER: ReadonlySet<string> = new Set([
  "failed_empty",
  ...STAFF_FLAGGED,
]);

/** What the overview says of the open restore, or of one that ended within a day. */
export function RestoreBanner({ restore }: { restore: PortalRestore | null }) {
  const { t } = useTranslation("portal");
  if (restore === null) return null;
  const time = formatDateTime(restore.backup_time);

  if (restoreIsOpen(restore)) {
    return (
      <div role="status" className="space-y-0.5 rounded-md bg-muted px-3 py-2">
        <p className="flex items-center gap-2 text-sm font-medium">
          <Loader2 className="h-4 w-4 shrink-0 animate-spin" />
          {t("backups.banner", { time })}
        </p>
        <p className="text-xs text-muted-foreground">
          {t("backups.bannerStarted", {
            time: formatDateTime(restore.started_at),
          })}
        </p>
      </div>
    );
  }
  if (restore.outcome === "") return null;
  // These always flag the machine for staff: unflagged means they resolved it.
  if (!restore.attention && STAFF_FLAGGED.has(restore.outcome)) return null;
  // A machine staff hold keeps its sentence until they let it go.
  if (
    !restore.attention &&
    Date.now() - Date.parse(restore.started_at) >= ENDED_SHOWN_MS
  ) {
    return null;
  }
  const held =
    restore.attention &&
    (restore.outcome === "restored" || restore.outcome === "failed_empty");
  // These sentences say the provider was told, so they need that to be true.
  const untold =
    !restore.provider_told && (held || TELLS_PROVIDER.has(restore.outcome));
  const group = `${held ? "outcomeHeld" : "outcome"}${untold ? "Untold" : ""}`;
  return (
    <p role="status" className="rounded-md bg-muted px-3 py-2 text-sm">
      {t(`backups.${group}.${restore.outcome}`, { time })}
    </p>
  );
}
