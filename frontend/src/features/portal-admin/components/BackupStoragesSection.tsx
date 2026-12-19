import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Loader2 } from "lucide-react";

import { HelpLink } from "@/components/HelpLink";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Panel } from "@/components/page/Panel";
import { useClusters } from "@/features/dashboard/api/dashboard-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePermissions } from "@/hooks/usePermissions";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import type { ClusterResponse } from "@/types/api";
import {
  useBackupStorages,
  useSaveBackupStorages,
} from "../api/portal-admin-queries";

/** Which backup storages of each cluster a customer may restore their own backups from. */
export function BackupStoragesSection() {
  const { t } = useTranslation("portal-admin");
  const clusters = useClusters();
  const list = clusters.data ?? [];
  if (list.length === 0) return null;
  return (
    <Panel
      title={
        <span className="inline-flex items-center gap-1">
          {t("storages.title")}
          <HelpLink topic="portalBackups" />
        </span>
      }
    >
      <p className="mb-3 max-w-[65ch] text-sm text-muted-foreground">
        {t("storages.description")}
      </p>
      <div className="space-y-5">
        {list.map((c) => (
          <ClusterStorages key={c.id} cluster={c} />
        ))}
      </div>
    </Panel>
  );
}

function ClusterStorages({ cluster }: { cluster: ClusterResponse }) {
  const { t } = useTranslation("portal-admin");
  const { hasPermission } = usePermissions();
  const query = useBackupStorages(cluster.id);
  const save = useSaveBackupStorages(cluster.id);
  const settle = useSaveOutcome();
  // null: the boxes follow the server's answer.
  const [ticked, setTicked] = useState<string[] | null>(null);
  const [error, setError] = useState<unknown>(null);

  // The server's 403 hides the block: this caller may not choose here.
  if (query.error instanceof ApiClientError && query.error.status === 403) {
    return null;
  }
  if (query.data === undefined) {
    return query.error === null ? null : (
      <section aria-label={cluster.name} className="space-y-2">
        <h3 className="text-sm font-medium">{cluster.name}</h3>
        <p role="alert" className="text-sm text-destructive">
          {describeError(query.error)}
        </p>
      </section>
    );
  }

  const rows = query.data;
  const chosen = rows.filter((r) => r.chosen).map((r) => r.storage);
  const current = ticked ?? chosen;
  const dirty =
    [...current].sort().join("\n") !== [...chosen].sort().join("\n");
  const canSave =
    hasPermission("manage", "portal") &&
    hasPermission("manage", "backup") &&
    hasPermission("delete", "vm");

  return (
    <section aria-label={cluster.name} className="space-y-2">
      <h3 className="text-sm font-medium">{cluster.name}</h3>
      {rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("storages.none")}</p>
      ) : (
        <ul className="space-y-1.5">
          {rows.map((r) => {
            const id = `portal-storage-${cluster.id}-${r.storage}`;
            return (
              <li
                key={r.storage}
                className="flex flex-wrap items-center gap-x-3 gap-y-1"
              >
                <Checkbox
                  id={id}
                  checked={current.includes(r.storage)}
                  disabled={!canSave}
                  onCheckedChange={(on) => {
                    setTicked(
                      on === true
                        ? [...current, r.storage]
                        : current.filter((s) => s !== r.storage),
                    );
                  }}
                />
                <label htmlFor={id} className="text-sm font-medium">
                  {r.storage}
                </label>
                {r.missing !== true && (
                  <span className="text-[12.5px] text-muted-foreground">
                    {r.type} ·{" "}
                    {r.shared ? t("storages.shared") : t("storages.oneNode")}
                  </span>
                )}
                {r.missing === true && (
                  <Badge variant="warning">{t("storages.missing")}</Badge>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {error !== null && (
        <p role="alert" className="text-sm text-destructive">
          {describeError(error)}
        </p>
      )}
      {canSave && (
        <Button
          size="sm"
          disabled={!dirty || save.isPending}
          onClick={() => {
            setError(null);
            settle(save.mutateAsync(current), {
              action: `Saving the backup storages of ${cluster.name}`,
              onSuccess: () => {
                setTicked(null);
              },
              onError: setError,
            });
          }}
        >
          {save.isPending ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
          {t("page.save")}
        </Button>
      )}
    </section>
  );
}
