import { useMemo } from "react";
import { DateTime } from "@/components/DateTime";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { cn } from "@/lib/utils";
import { useClusterLog } from "../api/cluster-log-queries";

const SEVERITIES = [
  "emergency",
  "alert",
  "critical",
  "error",
  "warning",
  "notice",
  "info",
  "debug",
];

/**
 * The cluster log, as Proxmox's log panel shows it: what the nodes report to the
 * whole cluster, newest first, with the lines at error priority or worse marked.
 */
export function ClusterLogTab({ clusterId }: { clusterId: string }) {
  const query = useClusterLog(clusterId);
  const { data } = query;
  const entries = useMemo(
    () => [...(data ?? [])].sort((a, b) => b.time - a.time || b.uid - a.uid),
    [data],
  );

  return (
    <Panel flush title="Cluster log">
      {entries.length > 0 ? (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Time</TableHead>
              <TableHead>Node</TableHead>
              <TableHead>Service</TableHead>
              <TableHead>PID</TableHead>
              <TableHead>User name</TableHead>
              <TableHead>Severity</TableHead>
              <TableHead>Message</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {entries.map((e) => (
              <TableRow
                key={e.id ?? `${String(e.uid)}:${e.node}`}
                data-severity={e.pri <= 3 ? "error" : undefined}
              >
                <TableCell className="whitespace-nowrap">
                  <DateTime value={e.time * 1000} fallback="-" />
                </TableCell>
                <TableCell>{e.node}</TableCell>
                <TableCell>{e.tag}</TableCell>
                <TableCell className="tabular-nums">{e.pid}</TableCell>
                <TableCell>{e.user}</TableCell>
                <TableCell
                  className={cn(
                    e.pri <= 3 && "font-medium text-red-700 dark:text-red-400",
                  )}
                >
                  {SEVERITIES[e.pri] ?? String(e.pri)}
                </TableCell>
                <TableCell className="break-all">{e.msg}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      ) : (
        <div className="px-[18px]">
          <QueryStateNotice
            query={query}
            subject="the cluster log"
            empty="No log entries."
          />
        </div>
      )}
      <p className="px-[18px] pt-3 text-xs text-muted-foreground">
        Proxmox shows every entry only to a token with Sys.Syslog on /;
        otherwise just the token&apos;s own.
      </p>
    </Panel>
  );
}
