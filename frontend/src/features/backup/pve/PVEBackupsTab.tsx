import { useState } from "react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Skeleton } from "@/components/ui/skeleton";
import { Segmented } from "@/components/ui/segmented";
import { Panel } from "@/components/page/Panel";
import { usePermissions } from "@/hooks/usePermissions";
import { useClusters } from "@/features/dashboard/api/dashboard-queries";
import { usePVEBackupStorages } from "../api/backup-queries";
import { ClusterBackupTab } from "../components/ClusterBackupTab";
import { PVEArchiveTable } from "./PVEArchiveTable";
import { PVEStorageTable } from "./PVEStorageTable";

/**
 * The backup jobs of every cluster, one cluster at a time. Proxmox VE's own
 * vzdump jobs write to any storage that holds backups, PBS included, so they
 * live here rather than under one PBS server.
 */
function PVESchedules() {
  const { hasPermission } = usePermissions();
  const clustersQuery = useClusters();
  const clusters = clustersQuery.data ?? [];
  const [selected, setSelected] = useState("");
  // Reconciled against the list, not merely defaulted: a selection whose
  // cluster was removed would otherwise point every query at a 404.
  const active = clusters.some((c) => c.id === selected)
    ? selected
    : (clusters[0]?.id ?? "");

  if (clustersQuery.isLoading) {
    return <Skeleton className="h-40 w-full rounded-[10px]" />;
  }
  if (active === "") {
    return (
      <Panel>
        <p className="py-6 text-center text-sm text-muted-foreground">
          Add a cluster to see its backup jobs.
        </p>
      </Panel>
    );
  }
  return (
    <ClusterBackupTab
      clusterId={active}
      canManage={hasPermission("manage", "backup")}
      switcher={
        clusters.length > 1 ? (
          <Segmented
            aria-label="Cluster"
            value={active}
            onValueChange={setSelected}
            options={clusters.map((c) => ({ value: c.id, label: c.name }))}
          />
        ) : undefined
      }
    />
  );
}

/**
 * The Backup page's Proxmox VE tab: the backups Proxmox VE keeps on the
 * clusters' own backup storages, the storages themselves, and the backup jobs
 * that write them.
 */
export function PVEBackupsTab() {
  const storagesQuery = usePVEBackupStorages();
  const storages = storagesQuery.data ?? [];
  const archiveCount = storages
    .filter((s) => s.state !== "registered_pbs")
    .reduce((n, s) => n + s.archive_count, 0);

  return (
    <Tabs defaultValue="storages">
      <TabsList>
        <TabsTrigger value="storages">Storages ({storages.length})</TabsTrigger>
        <TabsTrigger value="archives">Archives ({archiveCount})</TabsTrigger>
        <TabsTrigger value="schedules">Schedules</TabsTrigger>
      </TabsList>
      <TabsContent value="storages">
        {storagesQuery.isLoading ? (
          <Skeleton className="h-64 w-full rounded-[10px]" />
        ) : storagesQuery.isError ? (
          <Panel>
            <p className="text-sm text-destructive">
              Could not load the backup storages: {storagesQuery.error.message}
            </p>
          </Panel>
        ) : (
          <PVEStorageTable storages={storages} />
        )}
      </TabsContent>
      <TabsContent value="archives">
        <PVEArchiveTable />
      </TabsContent>
      <TabsContent value="schedules">
        <PVESchedules />
      </TabsContent>
    </Tabs>
  );
}
