import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Panel } from "@/components/page/Panel";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { useAuth } from "@/hooks/useAuth";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import {
  type MetricServerConfig,
  useMetricServers,
  useDeleteMetricServer,
  useSetMetricServerEnabled,
} from "../api/metric-server-queries";
import { METRIC_SERVER_TYPES } from "../lib/metric-server-form";
import {
  MetricServerDialog,
  type MetricServerTarget,
} from "./MetricServerDialog";

interface ClusterMetricServersTabProps {
  clusterId: string;
}

export function ClusterMetricServersTab({
  clusterId,
}: ClusterMetricServersTabProps) {
  const { canManage } = useAuth();
  const serversQuery = useMetricServers(clusterId);
  const deleteServer = useDeleteMetricServer(clusterId);
  const setEnabled = useSetMetricServerEnabled(clusterId);

  const [editor, setEditor] = useState<MetricServerTarget | null>(null);
  const [pendingDelete, setPendingDelete] = useState<MetricServerConfig | null>(
    null,
  );

  const servers = serversQuery.data ?? [];
  const disabledCount = servers.filter((sv) => sv.disable).length;
  const typeLabel = (type: string) =>
    METRIC_SERVER_TYPES.find((t) => t.value === type)?.label ?? type;
  // The types the dialog has a form for; another can be enabled, disabled and
  // deleted here, and edited in Proxmox.
  const editable = (type: string) =>
    METRIC_SERVER_TYPES.some((t) => t.value === type);

  return (
    <Panel
      flush
      title="Metric servers"
      aside={
        <span className="flex flex-wrap items-center gap-x-2">
          <ClusterHistoryButton
            history={clusterHistories.metrics(clusterId)}
            title="metric servers"
          />
          {servers.length === 0
            ? "Where Proxmox sends this cluster's metrics, besides Nexara"
            : `${String(servers.length)} ${servers.length === 1 ? "server" : "servers"}${disabledCount > 0 ? `, ${String(disabledCount)} disabled` : ""}`}
        </span>
      }
      actions={
        canManage("cluster") ? (
          <Button
            size="sm"
            onClick={() => {
              setEditor({ mode: "create" });
            }}
          >
            <Plus className="h-4 w-4" />
            Add server
          </Button>
        ) : undefined
      }
    >
      {servers.length === 0 ? (
        <div className="px-[18px] pb-1">
          <QueryStateNotice
            query={serversQuery}
            subject="this cluster's metric servers"
            empty="No external metric servers configured."
            identity={clusterId}
            skeletonClassName="h-20 w-full"
          />
        </div>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Type</TableHead>
              <TableHead>Enabled</TableHead>
              <TableHead>Server</TableHead>
              <TableHead>Port</TableHead>
              {canManage("cluster") && (
                <TableHead className="w-0">
                  <span className="sr-only">Actions</span>
                </TableHead>
              )}
            </TableRow>
          </TableHeader>
          <TableBody>
            {servers.map((s) => (
              <TableRow key={s.id}>
                <TableCell className="font-medium">
                  {s.id}
                  <ClusterHistoryButton
                    history={clusterHistories.metricServer(clusterId, s.id)}
                    title={s.id}
                  />
                </TableCell>
                <TableCell>{typeLabel(s.type)}</TableCell>
                <TableCell>
                  {/* Proxmox tests the connection of a server it enables. */}
                  <Checkbox
                    aria-label={`${s.id} enabled`}
                    checked={!s.disable}
                    disabled={!canManage("cluster") || setEnabled.isPending}
                    onCheckedChange={(v) => {
                      setEnabled.mutate({ id: s.id, enabled: v === true });
                    }}
                  />
                </TableCell>
                <TableCell className="font-mono text-[12.5px]">
                  {s.server}
                </TableCell>
                <TableCell className="font-mono text-[12.5px] tabular-nums">
                  {s.port}
                </TableCell>
                {canManage("cluster") && (
                  <TableCell className="whitespace-nowrap py-1 text-right">
                    {editable(s.type) && (
                      <Button
                        aria-label={`Edit ${s.id}`}
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8 text-muted-foreground hover:text-foreground"
                        onClick={() => {
                          setEditor({ mode: "edit", id: s.id, type: s.type });
                        }}
                      >
                        <Pencil className="h-4 w-4" />
                      </Button>
                    )}
                    <Button
                      aria-label={`Delete ${s.id}`}
                      variant="ghost"
                      size="icon"
                      className="h-8 w-8 text-muted-foreground hover:text-destructive"
                      onClick={() => {
                        setPendingDelete(s);
                      }}
                    >
                      <Trash2 className="h-4 w-4" />
                    </Button>
                  </TableCell>
                )}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {/*
        pve-manager PVE/API2/Cluster/MetricServer.pm "delete" drops the entry
        from status.cfg after the plugin's on_delete_hook, which for InfluxDB
        (PVE/Status/InfluxDB.pm) unlinks the token file stored for it. Nothing
        is sent to the metric server itself.
      */}
      {editor !== null && (
        <MetricServerDialog
          key={editor.mode === "edit" ? `edit:${editor.id}` : "create"}
          clusterId={clusterId}
          target={editor}
          onClose={() => {
            setEditor(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={pendingDelete}
        onClose={() => {
          setPendingDelete(null);
        }}
        onConfirm={(s) => {
          deleteServer.mutate(s.id);
        }}
        title={(s) => `Delete metric server ${s.id}?`}
        description={(s) =>
          `${
            s.disable
              ? `Proxmox deletes this metric server as soon as you confirm. It is disabled, so no metrics are being sent to ${s.server}:${String(s.port)} now.`
              : `Proxmox deletes this metric server as soon as you confirm and stops sending the cluster's metrics to ${s.server}:${String(s.port)}.`
          } Its settings are gone, including any InfluxDB token Proxmox stored for it. Metrics already sent stay on ${s.server}. To undo, add the server again.`
        }
      />
    </Panel>
  );
}
