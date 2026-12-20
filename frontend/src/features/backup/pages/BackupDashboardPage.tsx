import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router-dom";
import { DatabaseBackup, ExternalLink, ServerOff } from "lucide-react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Segmented } from "@/components/ui/segmented";
import { EmptyState } from "@/components/EmptyState";
import { PageHeader } from "@/components/page/PageHeader";
import { Panel } from "@/components/page/Panel";
import { ApiClientError } from "@/lib/api-client";
import { usePermissions } from "@/hooks/usePermissions";
import {
  usePBSProbe,
  type PBSProbe,
} from "@/features/pbs-server/api/pbs-server-queries";
import { PBSPrivilegeNotice } from "@/features/pbs-server/components/PBSPrivilegeNotice";
import { isPBSRefusal } from "@/features/pbs-server/lib/refusal";
import { usePBSServerCan } from "@/features/pbs-server/hooks/usePBSServerCan";
import { helpTopicPath } from "@/lib/help-topics";
import {
  usePBSServers,
  usePBSDatastoreStatus,
  usePBSSnapshots,
  usePBSSyncJobs,
  usePBSVerifyJobs,
  usePBSTasks,
  PBS_TASK_PAGE_SIZE,
  useBackupCoverage,
  usePVEBackupStorages,
  useVeeamServers,
} from "../api/backup-queries";
import { usePBSPruneJobs } from "../api/pbs-job-queries";
import { useCanAddPBSServer } from "../hooks/useCanAddPBSServer";
import { SameServerBadge } from "@/features/pbs-server/components/SameServerBadge";
import { usePBSVersion } from "../lib/pbs-version";
import { DatastoreOverview } from "../components/DatastoreOverview";
import { SnapshotTable } from "../components/SnapshotTable";
import { SyncJobTable } from "../components/SyncJobTable";
import { VerifyJobTable } from "../components/VerifyJobTable";
import { PruneJobTable } from "../components/PruneJobTable";
import { PBSTaskTable } from "../components/PBSTaskTable";
import { PBSHistoryTabContent } from "../components/PBSHistoryTab";
import { HistoryTabTrigger } from "@/features/history/components/HistoryTab";
import { backupHistories } from "@/features/history/lib/backup-histories";
import { AddPBSServerDialog } from "../components/AddPBSServerDialog";
import { EditPBSServerDialog } from "../components/EditPBSServerDialog";
import { DeletePBSServerDialog } from "../components/DeletePBSServerDialog";
import { BackupCoverageReport } from "../components/BackupCoverageReport";
import { PVEBackupsTab } from "../pve/PVEBackupsTab";
import { ServerActions } from "../components/ServerActions";
import { VeeamServersPanel } from "../veeam/VeeamServersPanel";
import { AddVeeamServerDialog } from "../veeam/AddVeeamServerDialog";
import { Badge } from "@/components/ui/badge";
import {
  ProviderHeader,
  ProviderTabLabel,
  ProviderTrademarkNote,
} from "../components/ProviderIdentity";
import {
  coverageStats,
  coverageSummaryLine,
  pbsSummaryLine,
  pveSummaryLine,
  veeamSummaryLine,
} from "../lib/backup-summary";
import { probeMessage } from "@/features/pbs-server/lib/check-problems";

type ProviderTab = "pve" | "pbs" | "veeam" | "coverage";

const PROVIDER_TABS: readonly ProviderTab[] = [
  "pve",
  "pbs",
  "veeam",
  "coverage",
];

const PVE_PURPOSE =
  "Backups Proxmox VE keeps on your clusters' own storage, and the jobs that write them";
const PBS_PURPOSE =
  "Datastores, snapshots and jobs on your Proxmox Backup Servers";
const VEEAM_PURPOSE =
  "Proxmox backup jobs on your Veeam Backup & Replication servers";
const COVERAGE_PURPOSE =
  "Which guests are backed up, by which provider, and which are not";

/** The header's sentence while the Proxmox VE tab is open. */
function PVESummary() {
  const { data } = usePVEBackupStorages();
  return <>{(data && pveSummaryLine(data)) ?? PVE_PURPOSE}</>;
}

/**
 * The header's sentence while the Veeam tab is open. A component of its own
 * so the servers are read only then, as the tab's panel reads them.
 */
function VeeamSummary() {
  const { data } = useVeeamServers();
  return <>{(data && veeamSummaryLine(data)) ?? VEEAM_PURPOSE}</>;
}

/** The header's sentence while the Coverage tab is open. */
function CoverageSummary() {
  const { data } = useBackupCoverage();
  return (
    <>{data ? coverageSummaryLine(coverageStats(data)) : COVERAGE_PURPOSE}</>
  );
}

/**
 * The header's Add button on the Veeam tab. Offered once the registry has
 * been read, as it always was: a caller who cannot list the servers cannot
 * add one either.
 */
function AddVeeamServerAction() {
  const { isSuccess } = useVeeamServers();
  return isSuccess ? <AddVeeamServerDialog /> : null;
}

/**
 * Why the server's data could not be read, once the server answered the
 * status read with an error. The probe says whether PBS took the token at all;
 * short of that, a permission is the likelier cause than connectivity.
 */
function PBSDataError({
  probe,
  error,
}: {
  probe: PBSProbe | undefined;
  error: unknown;
}) {
  const { t } = useTranslation("pbs-server");
  if (isPBSRefusal(error)) return <PBSPrivilegeNotice error={error} />;
  return (
    <Panel>
      <p className="text-sm text-destructive">
        {probe && !probe.authenticated
          ? probeMessage(probe, t)
          : t("frame.dataNotRead")}{" "}
        <Link to={helpTopicPath("pbsTokenPrivileges")} className="underline">
          {t("frame.whatTheTokenNeeds")}
        </Link>
      </p>
    </Panel>
  );
}

export function BackupDashboardPage() {
  const { t } = useTranslation("backup");
  // The provider tab and the server picked are in the URL (?provider=&server=),
  // so a link can name them: the server page's crumb lands on its own server.
  // Proxmox VE first: every install has it, and it needs no extra server.
  const [searchParams, setSearchParams] = useSearchParams();
  const providerParam = searchParams.get("provider") ?? "";
  const providerTab: ProviderTab =
    PROVIDER_TABS.find((tab) => tab === providerParam) ?? "pve";
  const selectedServerId = searchParams.get("server") ?? "";
  const setProviderTab = (tab: ProviderTab) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set("provider", tab);
        return next;
      },
      { replace: true },
    );
  };
  const setSelectedServerId = (id: string) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set("server", id);
        return next;
      },
      { replace: true },
    );
  };
  const serversQuery = usePBSServers();
  const servers = serversQuery.data ?? [];
  const [editOpen, setEditOpen] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);

  // Reconciled against the list, not merely defaulted — the same fix
  // VeeamServersPanel carries. A bare `selectedServerId || servers[0]` keeps
  // pointing at a server that has just been deleted, because the stale id is
  // still non-empty: every query then targets a 404, no switcher button is
  // highlighted, and the whole server line (including the Delete item that
  // caused it) disappears, with no way back but a reload.
  const selectionIsLive = servers.some((srv) => srv.id === selectedServerId);
  const activeServerId = selectionIsLive
    ? selectedServerId
    : (servers[0]?.id ?? "");

  const activeServer = servers.find((srv) => srv.id === activeServerId);

  const dsStatusQuery = usePBSDatastoreStatus(activeServerId);
  const snapshotsQuery = usePBSSnapshots(activeServerId);
  const syncJobsQuery = usePBSSyncJobs(activeServerId);
  const verifyJobsQuery = usePBSVerifyJobs(activeServerId);
  const pruneJobsQuery = usePBSPruneJobs(activeServerId);
  const tasksQuery = usePBSTasks(activeServerId);
  const pbsVersion = usePBSVersion(activeServerId);
  // Read only to word a failed datastore read (PBSDataError), so only then.
  const dataReadFailed =
    dsStatusQuery.isError &&
    !(
      dsStatusQuery.error instanceof ApiClientError &&
      dsStatusQuery.error.status === 404
    );
  const probe = usePBSProbe(dataReadFailed ? activeServerId : "");

  const { hasPermission } = usePermissions();
  const canAddPBS = useCanAddPBSServer();
  // A PBS server's routes take their grant on the cluster it is attached to,
  // and install-wide when it is standalone (requirePBSPerm, PBSHandler).
  const onServer = usePBSServerCan(activeServerId).server;
  const canEditServer = onServer("manage", "pbs");
  const canDeleteServer = onServer("delete", "pbs");
  const canManageBackups = onServer("manage", "backup");
  const canDeleteBackups = onServer("delete", "backup");

  const datastores = dsStatusQuery.data ?? [];
  const snapshots = snapshotsQuery.data ?? [];
  const syncJobs = syncJobsQuery.data ?? [];
  const verifyJobs = verifyJobsQuery.data ?? [];
  const pruneJobs = pruneJobsQuery.data ?? [];
  const tasks = tasksQuery.data ?? [];

  const isNotFound =
    dsStatusQuery.isError &&
    dsStatusQuery.error instanceof ApiClientError &&
    dsStatusQuery.error.status === 404;

  /**
   * The state of the selected PBS server, on its line.
   *
   * Deliberately narrower than "the status query failed". `isNotFound` is a
   * 404 — the server really is unreachable. Any other error is most often a
   * token missing Datastore.Audit, where the server is reachable and
   * authenticated and only the permission is wrong; telling that operator to
   * check connectivity sends them the wrong way. The unreachable state further
   * down the tab draws the same distinction.
   */
  function pbsStatusBadge() {
    if (dsStatusQuery.isLoading) {
      // Reserve the space rather than popping a badge in on second paint.
      return <Skeleton className="h-5 w-20" />;
    }
    if (isNotFound) {
      return <Badge variant="destructive">Unreachable</Badge>;
    }
    if (dsStatusQuery.isError) {
      return <Badge variant="secondary">Status unavailable</Badge>;
    }
    return <Badge variant="healthy">Connected</Badge>;
  }

  const pbsSummary =
    pbsSummaryLine({
      serverCount: servers.length,
      activeName: activeServer?.name ?? "",
      datastores: dsStatusQuery.data,
      snapshotCount: snapshotsQuery.data?.length,
    }) ?? PBS_PURPOSE;

  return (
    <div className="space-y-5">
      {/* The sentence and the Add button follow the provider tab: each
          provider is a system of its own, and the page has one primary
          action at a time. */}
      <PageHeader
        help="backup"
        title="Backup"
        summary={
          providerTab === "pve" ? (
            <PVESummary />
          ) : providerTab === "pbs" ? (
            pbsSummary
          ) : providerTab === "veeam" ? (
            <VeeamSummary />
          ) : (
            <CoverageSummary />
          )
        }
        actions={
          providerTab === "pbs" ? (
            <AddPBSServerDialog />
          ) : providerTab === "veeam" ? (
            <AddVeeamServerAction />
          ) : undefined
        }
      />

      {/* Provider tabs. Proxmox VE's own backup storage, PBS and Veeam are
          independent providers with nothing in common at the connection
          level, and any can be in use without the others — so each must be
          reachable even when no PBS server exists.

          Coverage sits BESIDE them rather than inside any. It is the one
          view that spans every provider — "which guests are protected, by
          what, and which genuinely aren't" — so filing it under one provider
          made it a claim about that provider alone. It was previously a PBS
          sub-tab nested inside the `activeServerId && !isError` guard, which
          meant a Veeam-only install, or one whose PBS server was unreachable,
          could not reach the unified report at all. */}
      <Tabs
        value={providerTab}
        onValueChange={(value) => {
          setProviderTab(value as ProviderTab);
        }}
      >
        <TabsList>
          <TabsTrigger value="pve">
            <ProviderTabLabel provider="pve">Proxmox VE</ProviderTabLabel>
          </TabsTrigger>
          <TabsTrigger value="pbs">
            <ProviderTabLabel provider="pbs">
              Proxmox Backup Server
            </ProviderTabLabel>
          </TabsTrigger>
          <TabsTrigger value="veeam">
            <ProviderTabLabel provider="veeam">Veeam</ProviderTabLabel>
          </TabsTrigger>
          {/* Left unmarked on purpose. Coverage answers across both providers,
              so wearing either one's accent would make it a claim about that
              provider alone. */}
          <TabsTrigger value="coverage">Coverage</TabsTrigger>
        </TabsList>

        <TabsContent value="pve" className="mt-5 space-y-4">
          <PVEBackupsTab />
        </TabsContent>

        <TabsContent value="pbs" className="mt-5 space-y-4">
          {activeServer && (
            <>
              <ProviderHeader
                provider="pbs"
                product="Proxmox Backup Server"
                name={activeServer.name}
                nameTo={`/backup/pbs/${activeServer.id}`}
                address={activeServer.api_url}
                facts={[pbsVersion === "" ? "" : `Version ${pbsVersion}`]}
                status={
                  <>
                    {pbsStatusBadge()}
                    <SameServerBadge server={activeServer} />
                  </>
                }
                switcher={
                  servers.length > 1 ? (
                    <Segmented
                      aria-label="Backup server"
                      value={activeServerId}
                      onValueChange={setSelectedServerId}
                      options={servers.map((server) => ({
                        value: server.id,
                        label: server.name,
                      }))}
                    />
                  ) : undefined
                }
                actions={
                  <>
                    <Button
                      variant="outline"
                      size="sm"
                      className="gap-1.5"
                      asChild
                    >
                      <Link to={`/backup/pbs/${activeServer.id}`}>
                        <ExternalLink className="h-3.5 w-3.5" />
                        {t("pbs-server:frame.openServerPage")}
                      </Link>
                    </Button>
                    <ServerActions
                      name={activeServer.name}
                      canEdit={canEditServer}
                      canDelete={canDeleteServer}
                      onEdit={() => {
                        setEditOpen(true);
                      }}
                      // A viewer is shown the server's settings, read-only.
                      onView={() => {
                        setEditOpen(true);
                      }}
                      onDelete={() => {
                        setDeleteOpen(true);
                      }}
                    />
                  </>
                }
              />
              <EditPBSServerDialog
                server={activeServer}
                open={editOpen}
                onOpenChange={setEditOpen}
                readOnly={!canEditServer}
              />
              <DeletePBSServerDialog
                server={activeServer}
                open={deleteOpen}
                onOpenChange={setDeleteOpen}
              />
            </>
          )}

          {(serversQuery.isLoading || dsStatusQuery.isLoading) && (
            <div className="space-y-4">
              {serversQuery.isLoading && <Skeleton className="h-7 w-72" />}
              <Skeleton className="h-9 w-full max-w-xl" />
              <Skeleton className="h-64 w-full rounded-[10px]" />
            </div>
          )}

          {!serversQuery.isLoading && servers.length === 0 && (
            <EmptyState
              icon={DatabaseBackup}
              title="No PBS servers yet"
              description={
                canAddPBS
                  ? "Register a Proxmox Backup Server to see its datastores, snapshots and jobs here, and to restore from it."
                  : t("noPBSServersAddedYet")
              }
            />
          )}

          {isNotFound && (
            <EmptyState
              icon={ServerOff}
              title="PBS server unreachable"
              description={
                // Its credentials are changed with Edit (manage:pbs).
                canEditServer
                  ? "Could not connect to the PBS server. Check credentials and connectivity."
                  : "Could not connect to the PBS server."
              }
            />
          )}

          {dsStatusQuery.isError && !isNotFound && (
            <PBSDataError probe={probe.data} error={dsStatusQuery.error} />
          )}

          {activeServerId &&
            !dsStatusQuery.isLoading &&
            !dsStatusQuery.isError && (
              <Tabs defaultValue="overview">
                <TabsList>
                  <TabsTrigger value="overview">Overview</TabsTrigger>
                  <TabsTrigger value="snapshots">
                    Snapshots ({snapshots.length})
                  </TabsTrigger>
                  <TabsTrigger value="replication">
                    Replication ({syncJobs.length})
                  </TabsTrigger>
                  <TabsTrigger value="verification">
                    Verification ({verifyJobs.length})
                  </TabsTrigger>
                  <TabsTrigger value="prune">
                    {t("pruneJobs.tab", { count: pruneJobs.length })}
                  </TabsTrigger>
                  <TabsTrigger value="tasks">
                    Tasks (
                    {tasks.length >= PBS_TASK_PAGE_SIZE
                      ? `${String(PBS_TASK_PAGE_SIZE)}+`
                      : tasks.length}
                    )
                  </TabsTrigger>
                  <HistoryTabTrigger
                    history={backupHistories.pbsServer(activeServerId)}
                  />
                </TabsList>

                <TabsContent value="overview" className="space-y-4">
                  <DatastoreOverview
                    datastores={datastores}
                    pbsId={activeServerId}
                    canManage={canManageBackups}
                  />
                </TabsContent>

                <TabsContent value="snapshots">
                  <SnapshotTable
                    snapshots={snapshots}
                    pbsId={activeServerId}
                    canManage={canManageBackups}
                    canDelete={canDeleteBackups}
                    canRestore={hasPermission("manage", "backup")}
                  />
                </TabsContent>

                <TabsContent value="replication">
                  <SyncJobTable
                    jobs={syncJobs}
                    pbsId={activeServerId}
                    canRun={canManageBackups}
                    canManage={canManageBackups}
                    canDelete={canDeleteBackups}
                  />
                </TabsContent>

                <TabsContent value="verification">
                  <VerifyJobTable
                    jobs={verifyJobs}
                    pbsId={activeServerId}
                    canRun={canManageBackups}
                    canManage={canManageBackups}
                    canDelete={canDeleteBackups}
                  />
                </TabsContent>

                {/* Read live from PBS: Nexara keeps no copy of its prune jobs.
                    A prune job deletes backups, so adding, editing and running
                    one take delete:backup; stopping its task, manage:backup. */}
                <TabsContent value="prune">
                  <PruneJobTable
                    jobs={pruneJobs}
                    pbsId={activeServerId}
                    failed={pruneJobsQuery.isError}
                    canRun={canDeleteBackups}
                    canManage={canDeleteBackups}
                    canDelete={canDeleteBackups}
                    canStop={canManageBackups}
                  />
                </TabsContent>

                <TabsContent value="tasks">
                  <PBSTaskTable
                    key={activeServerId}
                    pbsId={activeServerId}
                    datastores={datastores.map((ds) => ds.store)}
                    canManage={canManageBackups}
                  />
                </TabsContent>

                <PBSHistoryTabContent pbsId={activeServerId} />
              </Tabs>
            )}
        </TabsContent>

        <TabsContent value="veeam" className="mt-5 space-y-4">
          <VeeamServersPanel />
        </TabsContent>

        {/* Multi-provider by design: the report asks each cluster's
            /backup-coverage, which answers across every provider together and
            models eligibility, so it needs no provider to be selected. */}
        <TabsContent value="coverage" className="mt-5 space-y-4">
          <BackupCoverageReport />
        </TabsContent>
      </Tabs>

      {/* Below the tab set, not inside a tab: the Coverage report names Veeam
          in its own right, and a note nested in a provider panel would miss
          that panel's own loading and error returns. */}
      <ProviderTrademarkNote providers={["pve", "pbs", "veeam"]} />
    </div>
  );
}
