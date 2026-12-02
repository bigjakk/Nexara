import { useMemo } from "react";
import { TabsContent } from "@/components/ui/tabs";
import { HistoryTimeline } from "@/features/history/components/HistoryTimeline";
import { useCanViewHistory } from "@/features/history/hooks/useCanViewHistory";
import { backupHistories } from "@/features/history/lib/backup-histories";
import { usePBSTasks } from "../api/backup-queries";
import { entryPbsUpid, latestTasks, tasksSince } from "../lib/pbs-live-tasks";
import { PBSLiveTaskRows } from "./PBSLiveTaskRows";

/**
 * A Proxmox Backup Server's History: what was done to it in Nexara — its
 * configuration, datastore maintenance, jobs run, restores from it — and, above
 * the first page, the server's own latest tasks, live. A task Nexara started is
 * one row, named by who started it: its entry is the page's, and the live row
 * stands for it while the server still lists the task and the time filter
 * reaches it, as it does the live rows. A refresh that failed
 * leaves the last tasks read in the query, so the entries come back with the
 * block's "could not read": nothing stands for them.
 */
export function PBSHistoryTabContent({ pbsId }: { pbsId: string }) {
  const history = useMemo(() => backupHistories.pbsServer(pbsId), [pbsId]);
  const can = useCanViewHistory(
    history.permission,
    history.target.clusterId === null,
  );
  // Read whether or not the History is offered, as it always was: the same
  // query the Tasks tab and the timeline below share.
  usePBSTasks(pbsId);
  if (!can) return null;
  return (
    <TabsContent value="history" className="mt-4">
      <PBSHistoryTimeline pbsId={pbsId} />
    </TabsContent>
  );
}

/**
 * The History itself, for a page that is not the Backup page's tab set (the
 * server page). The caller has decided the viewer may read it.
 */
export function PBSHistoryTimeline({ pbsId }: { pbsId: string }) {
  const history = useMemo(() => backupHistories.pbsServer(pbsId), [pbsId]);
  const { data, isError } = usePBSTasks(pbsId);
  const latest = useMemo(() => latestTasks(data ?? []), [data]);
  return (
    <HistoryTimeline
      kind={history.kind}
      target={history.target}
      rowsAbove={(colSpan, entries, since) => (
        <PBSLiveTaskRows
          tasks={tasksSince(latest, since)}
          failed={isError}
          entries={entries}
          colSpan={colSpan}
        />
      )}
      absorbs={
        isError
          ? undefined
          : (entry, since) =>
              tasksSince(latest, since).some(
                (task) => task.upid === entryPbsUpid(entry),
              )
      }
    />
  );
}
