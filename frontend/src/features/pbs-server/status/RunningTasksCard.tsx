import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Panel } from "@/components/page/Panel";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { DateTime } from "@/components/DateTime";
import { PBSTaskDialog } from "@/features/backup/components/PBSTaskDialog";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { useRunningTasks } from "./status-queries";
import { taskTitle } from "./summary";

/** PBS's Running Tasks: what is running now, read every ten seconds; a row opens the task. */
export function RunningTasksCard({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const can = usePBSServerCan(pbsId);
  const { data } = useRunningTasks(pbsId);
  const [open, setOpen] = useState<{ upid: string; title: string } | null>(
    null,
  );
  const tasks = data ?? [];

  return (
    <Panel flush title={t("dashboard.runningTasks")}>
      {tasks.length === 0 ? (
        <p className="px-[18px] pb-4 text-sm text-muted-foreground">
          {t("dashboard.noRunning")}
        </p>
      ) : (
        <Table>
          <TableBody>
            {tasks.map((task) => (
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
                <TableCell>{task.user}</TableCell>
                <TableCell className="whitespace-nowrap">
                  <DateTime value={task.starttime * 1000} />
                </TableCell>
              </TableRow>
            ))}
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
