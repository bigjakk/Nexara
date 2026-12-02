import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { CheckCircle2, Loader2, XCircle } from "lucide-react";
import { usePBSTaskStatus } from "@/features/backup/api/pbs-task-queries";

/**
 * A PBS task Nexara just started, as the PVE node screens' task banner shows
 * one: running, then its outcome. `onDone` runs once when the task stops, so
 * the screen reads again what the task changed.
 */
export function PBSTaskBanner({
  pbsId,
  upid,
  onDone,
}: {
  pbsId: string;
  upid: string;
  onDone?: (ok: boolean) => void;
}) {
  const { t } = useTranslation("pbs-server");
  const { data: task } = usePBSTaskStatus(pbsId, upid);
  const stopped = task?.status === "stopped";
  const exit = task?.exitstatus ?? "";
  // A task that ended with warnings did its work.
  const ok =
    stopped && (exit === "OK" || exit === "" || exit.startsWith("WARNINGS"));
  const fired = useRef<string | null>(null);
  useEffect(() => {
    if (stopped && fired.current !== upid) {
      fired.current = upid;
      onDone?.(ok);
    }
  }, [stopped, ok, upid, onDone]);

  return (
    <div
      role="status"
      className="flex items-center gap-2 rounded-[10px] bg-info/10 px-3.5 py-2.5 text-sm"
    >
      {!stopped && (
        <>
          <Loader2 className="h-4 w-4 animate-spin text-info" />
          <span>{t("admin.task.running")}</span>
        </>
      )}
      {stopped && ok && (
        <>
          <CheckCircle2 className="h-4 w-4 text-emerald-500" />
          <span>{t("admin.task.done")}</span>
        </>
      )}
      {stopped && !ok && (
        <>
          <XCircle className="h-4 w-4 text-red-500" />
          <span>{t("admin.task.failed", { reason: exit })}</span>
        </>
      )}
    </div>
  );
}
