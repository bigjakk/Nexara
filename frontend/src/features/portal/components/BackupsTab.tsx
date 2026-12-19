import { useState } from "react";
import { useTranslation } from "react-i18next";
import { RotateCcw } from "lucide-react";

import { Panel } from "@/components/page/Panel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { formatBytes, formatDateTime } from "@/lib/format";
import type { PortalBackup, PortalMachineDetail } from "@/types/api";
import { usePortalBackups } from "../api/portal-backups";
import {
  heldForProvider,
  readOnlyReason,
  restoreIsOpen,
} from "../lib/machine-state";
import { RestoreDialog } from "./RestoreDialog";

/** The machine's own backups, newest first, and a restore from any that can be. */
export function BackupsTab({ machine }: { machine: PortalMachineDetail }) {
  const { t } = useTranslation("portal");
  const query = usePortalBackups(machine.id);
  const [restoring, setRestoring] = useState<PortalBackup | null>(null);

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
  const open = restoreIsOpen(data.restore) || restoreIsOpen(machine.restore);
  // From the machine read, which is kept fresh: the listing is not re-read.
  const held = heldForProvider(machine.restore);
  const blocked =
    readOnlyReason(machine) !== null ||
    open ||
    held ||
    data.restores_left_today <= 0;

  return (
    <Panel
      title={t("backups.title")}
      aside={
        canRestore &&
        (data.restores_left_today > 0
          ? t("backups.restoresLeft", { count: data.restores_left_today })
          : t("backups.noneLeft"))
      }
    >
      {held && (
        <p role="status" className="pb-2 text-sm text-muted-foreground">
          {t("backups.held")}
        </p>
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
                {b.status !== "available" && (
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
              </div>
            </li>
          ))}
        </ul>
      )}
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
  );
}
