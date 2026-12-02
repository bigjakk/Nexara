import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Panel } from "@/components/page/Panel";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { PBSTaskDialog } from "@/features/backup/components/PBSTaskDialog";
import { StateText } from "@/features/backup/components/StateText";
import { pbsTaskOutcome } from "@/features/backup/lib/pbs-live-tasks";
import { formatRunDuration } from "@/features/backup/lib/verify-job";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { useSummaryDays } from "./days-store";
import { useTaskSummary } from "./status-queries";
import { taskTitle } from "./summary";

/** PBS's Longest Tasks: the ten longest of the last N days; a row opens the task. */
export function LongestTasksCard({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const days = useSummaryDays();
  const can = usePBSServerCan(pbsId);
  const { data } = useTaskSummary(pbsId, days);
  const [open, setOpen] = useState<{ upid: string; title: string } | null>(
    null,
  );
  const tasks = data?.longest ?? [];

  return (
    <Panel flush title={t("dashboard.longestTasks", { count: days })}>
      {tasks.length === 0 ? (
        <p className="px-[18px] pb-4 text-sm text-muted-foreground">
          {t("dashboard.noTasks")}
        </p>
      ) : (
        <Table>
          <TableBody>
            {tasks.map((task) => {
              const outcome = pbsTaskOutcome(task);
              return (
                <TableRow
                  key={task.upid}
                  className="cursor-pointer"
                  onClick={() => {
                    setOpen({ upid: task.upid, title: taskTitle(task) });
                  }}
                >
                  <TableCell className="font-mono text-[12.5px]">
                    {taskTitle(task)}
                  </TableCell>
                  <TableCell className="whitespace-nowrap tabular-nums">
                    {formatRunDuration(task.duration)}
                  </TableCell>
                  <TableCell>
                    {outcome === "running" && (
                      <StateText tone="running">
                        {t("dashboard.running")}
                      </StateText>
                    )}
                    {outcome === "ok" && <StateText tone="ok">OK</StateText>}
                    {outcome === "warning" && (
                      <StateText tone="warn" title={task.status}>
                        {t("dashboard.results.warning")}
                      </StateText>
                    )}
                    {outcome === "failed" && (
                      <StateText tone="bad" title={task.status}>
                        {t("dashboard.results.error")}
                      </StateText>
                    )}
                    {outcome === "unknown" && (
                      <span className="text-muted-foreground">
                        {t("dashboard.unknown")}
                      </span>
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
      <PBSTaskDialog
        pbsId={pbsId}
        upid={open?.upid ?? null}
        title={open?.title ?? ""}
        canStop={can.server("manage", "backup")}
        onClose={() => {
          setOpen(null);
        }}
      />
    </Panel>
  );
}
