import { useState } from "react";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Panel } from "@/components/page/Panel";
import { WarningCallout } from "@/components/WarningCallout";
import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { usePermissions } from "@/hooks/usePermissions";
import type { ClusterResponse } from "@/types/api";
import { useMapVeeamCluster } from "../api/backup-queries";
import type { VeeamCluster, VeeamInfrastructureGuest } from "../types/backup";
import { StateText } from "../components/StateText";
import { needsMapping } from "../lib/veeam-clusters";

/** Sentinel for "not mapped": Radix Select cannot hold an empty-string value. */
const UNMAPPED = "__unmapped__";
/**
 * Sentinel for "not managed here": unmapped, and nobody is asked to map it,
 * for a cluster another Nexara (or none) manages. Never on an earlier mapping.
 */
const NOT_MANAGED = "__not_managed__";

/** What a row is called: Veeam's name for the cluster, or what a placeholder is. */
function rowLabel(row: VeeamCluster): string {
  return row.is_placeholder ? "Earlier mapping" : row.name || row.veeam_ref;
}

/**
 * Maps each Proxmox cluster a Veeam server protects, as Veeam's inventory
 * names it, to a Nexara cluster.
 *
 * Load-bearing for authorization rather than cosmetic: every cluster-scoped
 * Veeam permission resolves through it, so until a row is mapped its backups,
 * jobs and runs are unattributable and only a holder of global view:veeam
 * sees them. Nexara maps a newly found cluster itself only when its corosync
 * name and every node Veeam lists are a Nexara cluster's; the (VMID, name)
 * suggestion beside an unmapped row is a hint the operator applies.
 */
export function VeeamClusterMapping({
  serverId,
  veeamClusters,
  infrastructure,
}: {
  serverId: string;
  veeamClusters: VeeamCluster[];
  infrastructure: VeeamInfrastructureGuest[];
}) {
  const { data: clusters } = useQuery({
    queryKey: ["clusters"],
    queryFn: () => apiClient.list<ClusterResponse>(apiPath`/api/v1/clusters`),
  });
  const mapCluster = useMapVeeamCluster(serverId);
  // Mapping takes manage:veeam install-wide; without it the mapping is shown,
  // not offered.
  const canMap = usePermissions().hasGlobalPermission("manage", "veeam");
  // Which row is in flight, so one pending mutation does not freeze the whole
  // table.
  const [pending, setPending] = useState<string | null>(null);

  const unmapped = veeamClusters.filter(needsMapping);
  // An earlier mapping cannot be marked, so the hint is for real rows only.
  const markable = canMap && unmapped.some((row) => !row.is_placeholder);
  const map = (
    row: VeeamCluster,
    clusterId: string | null,
    notManaged = false,
  ) => {
    setPending(row.id);
    mapCluster.mutate(
      { veeamClusterId: row.id, clusterId, notManaged },
      {
        onSettled: () => {
          setPending(null);
        },
      },
    );
  };

  if (veeamClusters.length === 0) {
    return (
      <Panel>
        <p className="py-6 text-center text-sm text-muted-foreground">
          No Proxmox clusters seen yet. They appear once the collector has read
          this server&apos;s inventory.
        </p>
      </Panel>
    );
  }

  return (
    <div className="space-y-4">
      {unmapped.length > 0 && (
        <WarningCallout>
          <p>
            {unmapped.length === 1
              ? "One Veeam cluster is not mapped to a cluster. Its backups cannot be matched to guests, they are missing from backup coverage, and only administrators with global Veeam access can see them at all."
              : `${String(unmapped.length)} Veeam clusters are not mapped to a cluster. Their backups cannot be matched to guests, they are missing from backup coverage, and only administrators with global Veeam access can see them at all.`}
            {markable &&
              " Choose Not managed here for a cluster this Nexara does not manage."}
          </p>
        </WarningCallout>
      )}

      <Panel flush title="Proxmox clusters">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Veeam cluster</TableHead>
              <TableHead className="text-right">Guests in Veeam</TableHead>
              <TableHead className="text-right">Backed up</TableHead>
              <TableHead>Nexara cluster</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {veeamClusters.map((row) => {
              const suggested =
                row.suggested_cluster_id !== null &&
                row.suggested_cluster_id !== row.cluster_id
                  ? row.suggested_cluster_id
                  : null;
              const matches = `${String(row.suggestion_matches)} of ${String(row.inventory_guests)} guests match`;
              return (
                <TableRow key={row.id}>
                  <TableCell>
                    <div className="font-medium">{rowLabel(row)}</div>
                    {row.is_placeholder && (
                      <div className="text-xs text-muted-foreground">
                        {needsMapping(row) || row.cluster_id !== null
                          ? "Backups placed before Nexara could tell Veeam's clusters apart"
                          : "Holds no backups. Kept so new clusters are not mapped automatically"}
                      </div>
                    )}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {row.is_placeholder ? "-" : row.inventory_guests}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {row.object_count}
                  </TableCell>
                  <TableCell>
                    <div className="flex items-center gap-2">
                      <Select
                        value={
                          row.cluster_id ??
                          (row.not_managed ? NOT_MANAGED : UNMAPPED)
                        }
                        onValueChange={(v) => {
                          if (v === NOT_MANAGED) {
                            map(row, null, true);
                          } else {
                            map(row, v === UNMAPPED ? null : v);
                          }
                        }}
                        disabled={!canMap || pending === row.id}
                      >
                        <SelectTrigger
                          className="w-56"
                          aria-label={`Nexara cluster for ${rowLabel(row)}`}
                        >
                          <SelectValue placeholder="Not mapped" />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value={UNMAPPED}>Not mapped</SelectItem>
                          {!row.is_placeholder && (
                            <SelectItem value={NOT_MANAGED}>
                              Not managed here
                            </SelectItem>
                          )}
                          {/*
                            The cluster listing is filtered by view:cluster,
                            while changing this mapping needs only global
                            manage:veeam — so a legitimate operator can be
                            mapped to a cluster that is not in their list, and
                            the Select would fall back to the "Not mapped"
                            placeholder beside a "Mapped" badge. On an
                            authorization-load-bearing control that is the one
                            claim it must never get wrong.
                          */}
                          {row.cluster_id !== null &&
                            !(clusters ?? []).some(
                              (c) => c.id === row.cluster_id,
                            ) && (
                              <SelectItem value={row.cluster_id}>
                                {row.cluster_name || row.cluster_id}
                              </SelectItem>
                            )}
                          {clusters?.map((c) => (
                            <SelectItem key={c.id} value={c.id}>
                              {c.name}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      {row.cluster_id !== null && (
                        <StateText tone="ok">Mapped</StateText>
                      )}
                    </div>
                    {suggested !== null && row.cluster_id === null && (
                      <div className="mt-1 flex items-center gap-2 text-xs text-muted-foreground">
                        <span>
                          Suggested: {row.suggested_cluster_name}, {matches}
                        </span>
                        {canMap && (
                          <Button
                            variant="outline"
                            size="sm"
                            className="h-6 px-2 text-xs"
                            disabled={pending === row.id}
                            onClick={() => {
                              map(row, suggested);
                            }}
                          >
                            Use
                          </Button>
                        )}
                      </div>
                    )}
                    {suggested !== null && row.cluster_id !== null && (
                      <StateText tone="warn" className="mt-1 text-xs">
                        Its guests match {row.suggested_cluster_name} ({matches}
                        ), not {row.cluster_name}
                      </StateText>
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </Panel>

      <VeeamOwnGuests infrastructure={infrastructure} />
    </div>
  );
}

/**
 * The guests that belong to the Veeam deployment rather than to the workload
 * it protects — worker appliances, and the VBR server when it runs on the
 * cluster it protects.
 *
 * Shown because backup coverage EXCLUDES them, and an exclusion nobody can
 * inspect is indistinguishable from a coverage bug. A row that resolved to no
 * guest is worth seeing too: it means Veeam names a machine Nexara cannot find
 * on any mapped cluster, so it is still being counted as an ordinary
 * unprotected VM.
 */
function VeeamOwnGuests({
  infrastructure,
}: {
  infrastructure: VeeamInfrastructureGuest[];
}) {
  if (infrastructure.length === 0) {
    return null;
  }
  return (
    <Panel
      flush
      title="Veeam's own guests"
      aside="Excluded from backup coverage and, unless you turn that off in DRS, never migrated."
    >
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Name in Veeam</TableHead>
            <TableHead>Role</TableHead>
            <TableHead>Matched guest</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {infrastructure.map((row) => (
            <TableRow key={row.id}>
              <TableCell className="font-medium">{row.name}</TableCell>
              <TableCell>
                {row.role === "backup_server" ? "Backup server" : "Worker"}
              </TableCell>
              <TableCell>
                {row.vmid === null ? (
                  <span className="text-muted-foreground">
                    No guest on a mapped cluster
                  </span>
                ) : (
                  <>
                    {row.guest_name || row.name}{" "}
                    <span className="font-mono text-xs text-muted-foreground">
                      ({row.cluster_name} #{row.vmid})
                    </span>
                  </>
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Panel>
  );
}
