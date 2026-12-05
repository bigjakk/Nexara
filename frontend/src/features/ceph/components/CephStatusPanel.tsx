import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Panel } from "@/components/page/Panel";
import { Stat, StatStrip, type StatTone } from "@/components/page/StatStrip";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { formatRunDuration } from "@/features/backup/lib/verify-job";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { formatBytes, formatBytesPerSecond, formatPercent } from "@/lib/format";
import { everyNodeAtLeast, PVE_NODE_FEATURES } from "@/lib/pve-version";
import { cn } from "@/lib/utils";
import {
  cephHealthLabel,
  cephSeverity,
  pgStateSummary,
  recoveryProgress,
  type CephSeverity,
} from "../lib/ceph-health";
import { useCephHealthMute } from "../api/ceph-queries";
import type { CephStatus } from "../types/ceph";
import { CephHealthChecks } from "./CephHealthChecks";
import { CephHealthMuteDialog } from "./CephHealthMuteDialog";

const HEALTH_TONE: Record<CephSeverity, StatTone> = {
  ok: "default",
  warn: "warn",
  err: "bad",
  unknown: "quiet",
};

const HEALTH_DOT: Record<CephSeverity, string> = {
  ok: "bg-emerald-500",
  warn: "bg-amber-500",
  err: "bg-red-500",
  unknown: "bg-muted-foreground/40",
};

/**
 * What state the Ceph cluster is in, above every view of the tab: health,
 * capacity and the daemon counts in one strip, and the health checks behind
 * a warning or an error under it.
 */
export function CephStatusPanel({
  status,
  clusterId,
}: {
  status: CephStatus;
  clusterId: string;
}) {
  const { t } = useTranslation("ceph");
  const { canManage } = usePermissions();
  const nodes = useClusterNodes(clusterId);
  const muteApi = useCephHealthMute();
  const [muting, setMuting] = useState<string | null>(null);
  const [unmuting, setUnmuting] = useState<string | null>(null);
  // The confirm closes as it sends, so a failure is toasted by the hook.
  const settle = useSaveOutcome(unmuting);
  // Offered once the nodes are read, and only if none is known to lack the route.
  const canMute =
    canManage("ceph") &&
    nodes.data !== undefined &&
    everyNodeAtLeast(
      nodes.data.map((n) => n.pve_version),
      PVE_NODE_FEATURES.CEPH_HEALTH_MUTE,
    );
  const { health, pgmap, osdmap, monmap } = status;
  const severity = cephSeverity(health.status);
  const checks = health.checks;
  // A muted check is listed but, as in Ceph's own status, not counted.
  const live = checks.filter((c) => c.muted !== true).length;
  const muted = checks.length - live;
  const raised =
    live === 0
      ? "No health checks raised"
      : live === 1
        ? "1 health check raised"
        : `${String(live)} health checks raised`;
  const usedPercent =
    pgmap.bytes_total > 0 ? (pgmap.bytes_used / pgmap.bytes_total) * 100 : null;

  const down = osdmap.num_osds - osdmap.num_up_osds;
  const out = osdmap.num_osds - osdmap.num_in_osds;
  const osdTone: StatTone =
    down > 0 || osdmap.full
      ? "bad"
      : out > 0 || osdmap.nearfull
        ? "warn"
        : "default";
  const osdNotes = [
    `${String(osdmap.num_in_osds)} in`,
    ...(out > 0 ? [`${String(out)} out`] : []),
    ...(osdmap.full ? ["full"] : osdmap.nearfull ? ["near full"] : []),
  ];

  // Absent from an answer older than the field; then the count stands alone.
  const pgStates =
    pgmap.pgs_by_state === undefined || pgmap.pgs_by_state.length === 0
      ? null
      : pgStateSummary(pgmap.pgs_by_state);
  const pgSub =
    pgStates === null
      ? undefined
      : pgStates.severity === "ok"
        ? t("pgsAllClean")
        : pgStates.states
            .map((s) =>
              t("pgStateCount", {
                count: s.count,
                state: s.state_name,
              }),
            )
            .join(", ");
  const recovery = recoveryProgress(pgmap);
  const recoveryLine =
    recovery === null
      ? null
      : recovery.secondsLeft === undefined
        ? t("pgRecovery", { percent: recovery.percent.toFixed(2) })
        : t("pgRecoveryRate", {
            percent: recovery.percent.toFixed(2),
            speed: formatBytesPerSecond(recovery.bytesPerSec),
            left: formatRunDuration(recovery.secondsLeft),
          });

  return (
    <Panel flush bodyClassName="py-4">
      <StatStrip>
        <Stat
          label="Health"
          tone={HEALTH_TONE[severity]}
          value={
            <span className="flex items-center gap-2">
              <span
                aria-hidden="true"
                className={cn(
                  "h-2.5 w-2.5 shrink-0 rounded-full",
                  HEALTH_DOT[severity],
                )}
              />
              <span className="truncate">{cephHealthLabel(health.status)}</span>
            </span>
          }
          sub={
            muted === 0
              ? raised
              : `${raised}, ${t("checksMuted", { count: muted })}`
          }
        />
        <Stat
          label="Capacity used"
          value={formatBytes(pgmap.bytes_used)}
          sub={
            usedPercent === null
              ? "No capacity reported"
              : `${formatPercent(usedPercent)} of ${formatBytes(pgmap.bytes_total)}`
          }
          percent={usedPercent}
        />
        <Stat
          label="OSDs up"
          tone={osdTone}
          value={`${String(osdmap.num_up_osds)} of ${String(osdmap.num_osds)}`}
          sub={osdNotes.join(", ")}
        />
        <Stat
          label="Monitors"
          tone={monmap.num_mons === 0 ? "quiet" : "default"}
          value={String(monmap.num_mons)}
        />
        <Stat
          label="Placement groups"
          tone={
            pgStates !== null && pgStates.severity !== "ok"
              ? HEALTH_TONE[pgStates.severity]
              : pgmap.num_pgs === 0
                ? "quiet"
                : "default"
          }
          value={String(pgmap.num_pgs)}
          sub={
            recoveryLine === null ? (
              pgSub
            ) : (
              <>
                {pgSub !== undefined && (
                  <span className="block truncate" title={pgSub}>
                    {pgSub}
                  </span>
                )}
                <span className="block truncate" title={recoveryLine}>
                  {recoveryLine}
                </span>
              </>
            )
          }
        />
      </StatStrip>
      {checks.length > 0 && (
        <div className="mt-4 border-t px-[18px] pt-3.5">
          <h3 className="mb-2 text-[13.5px] font-semibold">Health checks</h3>
          <CephHealthChecks
            checks={checks}
            {...(canMute
              ? {
                  onMute: (c: { type: string }) => {
                    setMuting(c.type);
                  },
                  onUnmute: (c: { type: string }) => {
                    setUnmuting(c.type);
                  },
                }
              : {})}
          />
        </div>
      )}
      {muting !== null && (
        <CephHealthMuteDialog
          clusterId={clusterId}
          code={muting}
          onClose={() => {
            setMuting(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={unmuting}
        destructive={false}
        onClose={() => {
          setUnmuting(null);
        }}
        title={(code) => t("unmuteTitle", { code })}
        description={() => t("unmuteDesc")}
        confirmLabel={t("unmute")}
        onConfirm={(code) => {
          settle(muteApi.mutateAsync({ clusterId, code, value: false }), {
            action: t("unmuteFailed", { code }),
            onError: () => undefined, // the dialog is gone: toasted
          });
        }}
      />
    </Panel>
  );
}
