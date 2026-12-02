import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useQueryClient } from "@tanstack/react-query";
import { Loader2, RefreshCw } from "lucide-react";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { PackagePreviewTable } from "@/features/rolling-updates/components/PackagePreviewTable";
import { securityPackageCount } from "@/features/rolling-updates/lib/packages";
import type { HostRef } from "@/lib/host-ref";
import type { AptPackage } from "@/types/api";
import { packagesKey, usePackages, useRefreshPackages } from "./apt-queries";
import { VersionsDialog } from "./PackageDialogs";

/**
 * A host's pending apt updates as Proxmox's Updates panel shows them
 * (widget-toolkit node/APT.js): the packages by origin, Package versions and
 * Refresh. A node's and a PBS server's share it; what only one of them does
 * (a node's Update this node, the changelogs) is passed in.
 */
export function PackageUpdatesCard({
  host,
  canManage,
  actions,
  onChangelog,
  taskBanner,
  notice,
  children,
}: {
  host: HostRef;
  /** Refresh needs Sys.Modify on the host, as Proxmox's does. */
  canManage: boolean;
  /** More buttons after Refresh, in the card's header. */
  actions?: ReactNode;
  /** Offers each row's Changelog; omitted, there is none. */
  onChangelog?: ((pkg: AptPackage) => void) | undefined;
  /** Follows the Refresh task; `onDone` reads the packages again. */
  taskBanner?: (upid: string, onDone: () => void) => ReactNode;
  /** Replaces the failure notice for a read PBS refused, when it has something to say. */
  notice?: ((error: unknown) => ReactNode) | undefined;
  /** Under the packages. */
  children?: ReactNode;
}) {
  const { t } = useTranslation("security");
  const queryClient = useQueryClient();
  const refresh = useRefreshPackages(host);
  const [refreshUpid, setRefreshUpid] = useState<string | null>(null);
  const [versionsOpen, setVersionsOpen] = useState(false);

  const query = usePackages(host);
  const { data: packages } = query;
  const count = packages?.length ?? 0;
  const securityCount = securityPackageCount(packages);
  const hasTable = count > 0 && packages !== undefined;
  const refusal = notice?.(query.error) ?? null;

  return (
    <Panel
      flush
      title="Pending updates"
      aside={
        count > 0 ? (
          <>
            {count} {count === 1 ? "package" : "packages"}
            {securityCount > 0 && (
              <span className="text-amber-700 dark:text-amber-400">
                , {securityCount} security
              </span>
            )}
          </>
        ) : undefined
      }
      actions={
        <>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              setVersionsOpen(true);
            }}
          >
            {t("nodeUpdatePanel.versions")}
          </Button>
          {/* Proxmox needs Sys.Modify on the host for both. */}
          {canManage && (
            <Button
              variant="outline"
              size="sm"
              disabled={refresh.isPending}
              onClick={() => {
                refresh.mutate(undefined, {
                  onSuccess: (data) => {
                    setRefreshUpid(data.upid);
                  },
                });
              }}
            >
              {refresh.isPending ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <RefreshCw className="h-3.5 w-3.5" />
              )}
              {t("nodeUpdatePanel.refresh")}
            </Button>
          )}
          {actions}
        </>
      }
    >
      {/* Rendered in place of the table, never alongside it, so a read that
          failed can never be mistaken for a node with nothing pending — the
          distinction this panel is read for. */}
      {refreshUpid !== null && taskBanner && (
        <div className="px-[18px] pb-3">
          {taskBanner(refreshUpid, () => {
            void queryClient.invalidateQueries({
              queryKey: packagesKey(host),
            });
          })}
        </div>
      )}
      {hasTable ? (
        <PackagePreviewTable
          packages={packages}
          onChangelog={canManage ? onChangelog : undefined}
        />
      ) : refusal ? (
        <div className="px-[18px] pb-1">{refusal}</div>
      ) : (
        <div className="px-[18px] pb-1 text-sm">
          <QueryStateNotice
            query={query}
            subject="pending updates"
            empty={
              <span className="flex items-center gap-[7px]">
                <span
                  aria-hidden="true"
                  className="h-2 w-2 shrink-0 rounded-full bg-emerald-500"
                />
                Up to date — no pending packages.
              </span>
            }
          />
        </div>
      )}
      {children}
      <VersionsDialog
        host={host}
        open={versionsOpen}
        onOpenChange={setVersionsOpen}
      />
    </Panel>
  );
}
