import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ChevronRight } from "lucide-react";

import { ChangelogGroup } from "@/components/apt/PackageDialogs";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import type { HostRef } from "@/lib/host-ref";
import { useTransactionChangelogs } from "../api/apt-history-queries";
import { versionsText } from "../lib/apt-history";
import type { AptHistoryEntry } from "../types/apt-history";

/**
 * One transaction's changelogs, a group per source package with its versions
 * and how many entries it has; Expand all and Collapse all open the groups
 * (proxmox-widget-toolkit node/APTHistoryChangelogs.js).
 */
export function TransactionChangelogs({
  host,
  entry,
}: {
  host: HostRef;
  entry: AptHistoryEntry;
}) {
  const { t } = useTranslation("apt-history");
  const query = useTransactionChangelogs(host, entry, true);
  // Counts the presses of Expand all and Collapse all: a group remounts and takes the new state.
  const [all, setAll] = useState<{ open: boolean; press: number } | null>(null);
  const groups = query.data;
  if (!groups || groups.length === 0) {
    return (
      <QueryStateNotice
        query={query}
        subject={t("changelogs.subject")}
        empty={t("changelogs.empty")}
        skeletonClassName="h-24 w-full"
      />
    );
  }
  return (
    <div className="space-y-2">
      <div className="flex gap-2">
        {[true, false].map((open) => (
          <Button
            key={String(open)}
            variant="outline"
            size="sm"
            className="h-7"
            onClick={() => {
              setAll((a) => ({ open, press: (a?.press ?? 0) + 1 }));
            }}
          >
            {open ? t("changelogs.expandAll") : t("changelogs.collapseAll")}
          </Button>
        ))}
      </div>
      <div className="max-h-96 space-y-1 overflow-auto">
        {groups.map((group) => {
          const name = group.source ?? group.packages[0]?.package ?? "";
          const versions = [...new Set(group.packages.map(versionsText))].join(
            " / ",
          );
          const entries = group.entries;
          return (
            <details
              // Pressing Expand all or Collapse all remounts the group in its new state.
              key={`${name}-${String(all?.press ?? 0)}`}
              open={all?.open ?? false}
              className="group rounded border px-2 py-1"
            >
              <summary className="flex cursor-pointer flex-wrap items-center gap-x-3 text-sm">
                <ChevronRight className="h-3.5 w-3.5 transition-transform group-open:rotate-90" />
                <span className="font-mono font-medium">{name}</span>
                <span className="text-muted-foreground">{versions}</span>
                <span className="ml-auto text-xs text-muted-foreground">
                  {group.error
                    ? group.error
                    : group.source
                      ? t("changelogs.entries", { count: entries.length })
                      : t("changelogs.none")}
                </span>
              </summary>
              <div className="pt-2">
                {group.source && !group.error && entries.length === 0 ? (
                  <p className="text-xs text-muted-foreground">
                    {t("changelogs.noEntries")}
                  </p>
                ) : (
                  <ChangelogGroup group={group} />
                )}
              </div>
            </details>
          );
        })}
      </div>
    </div>
  );
}
