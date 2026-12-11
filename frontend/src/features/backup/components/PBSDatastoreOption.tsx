import { useTranslation } from "react-i18next";
import { Wrench } from "lucide-react";
import { maintenanceLabel } from "../lib/datastore-options";
import type { PBSDatastore } from "../types/backup";

/**
 * A datastore as PBS's pickers show it (www/form/DataStoreSelector.js): its
 * name, with a wrench and the mode in words while it is in maintenance, and
 * "Not mounted" for a removable one that is not (NavigationTree.js).
 */
export function PBSDatastoreOption({ datastore }: { datastore: PBSDatastore }) {
  const { t } = useTranslation("backup");
  const maintenance = maintenanceLabel(datastore.maintenance);
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      <span className="max-w-full shrink-0 truncate">{datastore.store}</span>
      {maintenance !== null && (
        <span className="inline-flex min-w-0 items-center gap-1 text-xs text-amber-700 dark:text-amber-400">
          <Wrench
            aria-label={t("pbsDatastoreOption.maintenance")}
            className="h-3 w-3 shrink-0"
          />
          <span className="truncate" title={maintenance}>
            {maintenance}
          </span>
        </span>
      )}
      {datastore["mount-status"] === "notmounted" && (
        <span className="text-xs text-muted-foreground">
          {t("pbsDatastoreOption.notMounted")}
        </span>
      )}
    </span>
  );
}
