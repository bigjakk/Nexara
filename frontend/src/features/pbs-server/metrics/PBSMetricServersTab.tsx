import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Plus, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Panel } from "@/components/page/Panel";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { PBSInfluxDBDialog } from "./PBSInfluxDBDialog";
import {
  useDeletePBSMetricServer,
  usePBSMetricServers,
  type PBSMetricKind,
  type PBSMetricServer,
} from "./pbs-metrics-queries";

/**
 * PBS's Metric Server tab (config/MetricServerView.js): the InfluxDB servers
 * PBS pushes its metrics to, with Add (HTTP or UDP), Edit and Remove.
 */
export function PBSMetricServersTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-metrics");
  const can = usePBSServerCan(pbsId);
  const canWrite = can.server("manage", "pbs");
  const servers = usePBSMetricServers(pbsId);
  const remove = useDeletePBSMetricServer(pbsId);
  // The dialog open: a kind to add, or a server to edit.
  const [dialog, setDialog] = useState<{
    kind: PBSMetricKind;
    name: string | null;
  } | null>(null);
  const [removing, setRemoving] = useState<PBSMetricServer | null>(null);

  if (servers.isError && isPBSRefusal(servers.error)) {
    return <PBSPrivilegeNotice error={servers.error} />;
  }
  return (
    <Panel
      title={t("title")}
      actions={
        canWrite ? (
          <div className="flex gap-2">
            {(["influxdb-http", "influxdb-udp"] as const).map((kind) => (
              <Button
                key={kind}
                size="sm"
                variant="outline"
                onClick={() => {
                  setDialog({ kind, name: null });
                }}
              >
                <Plus className="h-4 w-4" />
                {kind === "influxdb-http" ? t("add.http") : t("add.udp")}
              </Button>
            ))}
          </div>
        ) : undefined
      }
    >
      <p className="mb-3 text-sm text-muted-foreground">{t("hint")}</p>
      {servers.isLoading ? (
        <Skeleton className="h-16 w-full" />
      ) : servers.isError ? (
        <p className="text-sm text-destructive">{servers.error.message}</p>
      ) : (servers.data ?? []).length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("none")}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("fields.name")}</TableHead>
              <TableHead>{t("columns.type")}</TableHead>
              <TableHead>{t("fields.enabled")}</TableHead>
              <TableHead>{t("columns.server")}</TableHead>
              <TableHead>{t("fields.comment")}</TableHead>
              <TableHead className="w-0">
                <span className="sr-only">{t("common:actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {(servers.data ?? []).map((server) => (
              <TableRow key={`${server.type}/${server.name}`}>
                <TableCell className="font-medium">{server.name}</TableCell>
                <TableCell>
                  {server.type === "influxdb-http"
                    ? t("types.http")
                    : t("types.udp")}
                </TableCell>
                <TableCell>
                  <Badge variant={server.enable ? "default" : "outline"}>
                    {server.enable ? t("common:yes") : t("common:no")}
                  </Badge>
                </TableCell>
                <TableCell className="break-all">{server.server}</TableCell>
                <TableCell>{server.comment ?? ""}</TableCell>
                <TableCell className="whitespace-nowrap py-1 text-right">
                  {canWrite && (
                    <>
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => {
                          setDialog({ kind: server.type, name: server.name });
                        }}
                      >
                        {t("common:edit")}
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        className="h-8 w-8 text-muted-foreground hover:text-destructive"
                        aria-label={t("removeAria", { name: server.name })}
                        onClick={() => {
                          setRemoving(server);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {dialog !== null && (
        <PBSInfluxDBDialog
          pbsId={pbsId}
          kind={dialog.kind}
          name={dialog.name}
          onClose={() => {
            setDialog(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(server) => {
          remove.mutate({ kind: server.type, name: server.name });
        }}
        title={(server) => t("removeTitle", { name: server.name })}
        description={() => t("removeDescription")}
        confirmLabel={t("common:remove")}
      />
    </Panel>
  );
}
