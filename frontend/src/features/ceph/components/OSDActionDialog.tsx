import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Skeleton } from "@/components/ui/skeleton";
import { AlertTriangle, ShieldAlert } from "lucide-react";
import { useState } from "react";
import { ApiClientError } from "@/lib/api-client";
import { cn } from "@/lib/utils";
import { useCephOSDAction, useCephOSDPreflight } from "../api/ceph-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import type {
  CephOSD,
  CephOSDAction,
  CephOSDPreflight,
  CephSafetyReport,
} from "../types/ceph";

/** The slugs of the 409 and 503 a stop or restart answers Ceph's verdict with (handlers.CephNotOKToStopCode, CephSafetyUnavailableCode). */
const CEPH_SAFETY_REFUSALS = new Set([
  "ceph_not_ok_to_stop",
  "ceph_safety_unavailable",
]);

/** The API hint the server ends a refusal with; the dialog has its own wording. */
export const API_HINT =
  " Nothing was done; override_ceph_safety=true proceeds anyway.";

function refusalText(err: Error): string {
  return err.message.endsWith(API_HINT)
    ? err.message.slice(0, -API_HINT.length)
    : err.message;
}

/** Whether Ceph's verdict stands in the way: it said no, or could not be asked. */
function cephObjects(safety: CephSafetyReport | undefined): boolean {
  return (
    safety !== undefined &&
    safety.asked &&
    (safety.error !== undefined || !safety.safe)
  );
}

interface OSDActionDialogProps {
  clusterId: string;
  osd: CephOSD | null;
  action: CephOSDAction | null;
  onClose: () => void;
}

const actionCopy: Record<
  CephOSDAction,
  { title: string; verb: string; description: string }
> = {
  in: {
    title: "Mark %s in",
    verb: "Mark in",
    description:
      "Ceph will start backfilling placement groups onto this OSD. Expect recovery traffic until the cluster rebalances.",
  },
  out: {
    title: "Mark %s out",
    verb: "Mark out",
    description:
      "The daemon keeps running, but Ceph remaps its placement groups onto the remaining OSDs. Use this to drain an OSD before maintenance.",
  },
  start: {
    title: "Start %s",
    verb: "Start",
    description:
      "Starts the OSD daemon. Ceph marks it up once it finishes booting and peering.",
  },
  stop: {
    title: "Stop %s",
    verb: "Stop",
    description:
      "Stops the OSD daemon. Ceph marks it down immediately, and marks it out once mon_osd_down_out_interval elapses (10 minutes by default), which then triggers a rebalance.",
  },
  restart: {
    title: "Restart %s",
    verb: "Restart",
    description:
      "Restarts the OSD daemon. It will be down for the duration of the restart.",
  },
};

/**
 * Renders nothing until an action is picked, so the pre-flight request fires
 * when the dialog opens rather than sitting stale in the cache.
 */
export function OSDActionDialog({
  clusterId,
  osd,
  action,
  onClose,
}: OSDActionDialogProps) {
  if (osd === null || action === null) return null;

  return (
    <OSDActionDialogContent
      key={`${String(osd.id)}:${action}`}
      clusterId={clusterId}
      osd={osd}
      action={action}
      onClose={onClose}
    />
  );
}

interface OSDActionDialogContentProps {
  clusterId: string;
  osd: CephOSD;
  action: CephOSDAction;
  onClose: () => void;
}

function OSDActionDialogContent({
  clusterId,
  osd,
  action,
  onClose,
}: OSDActionDialogContentProps) {
  const osdAction = useCephOSDAction();
  const settle = useSaveOutcome();
  const preflight = useCephOSDPreflight(clusterId, osd.id, action);

  const copy = actionCopy[action];
  const osdName = osd.name || `osd.${String(osd.id)}`;
  const assessment = preflight.data;
  const critical = assessment?.severity === "critical";
  // Ceph's own answer gates stop and restart: until the operator says they
  // understand, only the override path is offered. A refusal at click time (the
  // state changed after the pre-flight) opens the same path.
  const [understood, setUnderstood] = useState(false);
  const [refusedByServer, setRefusedByServer] = useState(false);
  const needsOverride = cephObjects(assessment?.ceph_safety) || refusedByServer;

  function handleConfirm(overrideCephSafety: boolean) {
    settle(
      osdAction.mutateAsync({
        clusterId,
        osdId: osd.id,
        action,
        overrideCephSafety,
      }),
      {
        action: copy.title.replace("%s", osdName),
        // Said without the API hint: nothing is open to answer with a prompt.
        lateFailure: (err) =>
          err instanceof ApiClientError &&
          CEPH_SAFETY_REFUSALS.has(err.body.error)
            ? `${copy.title.replace("%s", osdName)} was refused, and nothing was changed: ${refusalText(err)} Do it again and tick the box to go ahead anyway.`
            : undefined,
        onSuccess: onClose,
        onError: (err) => {
          // Kept once seen: the retry clears the mutation's error, and the
          // override must stay on offer while it is in flight.
          if (
            err instanceof ApiClientError &&
            CEPH_SAFETY_REFUSALS.has(err.body.error)
          ) {
            setRefusedByServer(true);
          }
        }, // the message is shown below from the mutation's state
      },
    );
  }

  function handleOpenChange(next: boolean) {
    if (!next && !osdAction.isPending) {
      osdAction.reset();
      onClose();
    }
  }

  return (
    <Dialog open onOpenChange={handleOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{copy.title.replace("%s", osdName)}</DialogTitle>
          <DialogDescription>{copy.description}</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          {preflight.isLoading && <Skeleton className="h-28 w-full" />}

          {preflight.isError && (
            <div className="rounded-[8px] bg-amber-500/10 px-3.5 py-3 text-sm">
              <div className="flex items-center gap-2 font-medium text-amber-700 dark:text-amber-400">
                <AlertTriangle className="h-4 w-4" />
                Safety check unavailable
              </div>
              <p className="mt-1 text-muted-foreground">
                Could not read the cluster&apos;s current redundancy state, so
                the impact of this action is unknown. {preflight.error.message}
              </p>
            </div>
          )}

          {assessment?.ceph_safety && !refusedByServer && (
            <CephSafetyNotice safety={assessment.ceph_safety} />
          )}

          {assessment && <PreflightSummary assessment={assessment} />}

          {osdAction.isError && (
            <p className="text-sm text-destructive">
              {refusalText(osdAction.error)}
            </p>
          )}

          {needsOverride && (
            <label className="flex items-start gap-2 text-sm">
              <Checkbox
                checked={understood}
                onCheckedChange={(next) => {
                  setUnderstood(next === true);
                }}
                disabled={osdAction.isPending}
                className="mt-0.5"
              />
              <span>
                I understand Ceph does not confirm this is safe, and want to{" "}
                {copy.verb.toLowerCase()} it anyway.
              </span>
            </label>
          )}
        </div>

        <DialogFooter>
          <Button
            variant="outline"
            onClick={onClose}
            disabled={osdAction.isPending}
          >
            Cancel
          </Button>
          <Button
            variant={
              (assessment?.disruptive ?? true) ? "destructive" : "default"
            }
            onClick={() => {
              handleConfirm(false);
            }}
            disabled={osdAction.isPending || needsOverride}
          >
            {osdAction.isPending && !needsOverride
              ? "Working..."
              : critical && !needsOverride
                ? `${copy.verb} anyway`
                : copy.verb}
          </Button>
          {needsOverride && (
            <Button
              variant="destructive"
              onClick={() => {
                handleConfirm(true);
              }}
              disabled={osdAction.isPending || !understood}
            >
              {osdAction.isPending ? "Working..." : `${copy.verb} anyway`}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function CephSafetyNotice({ safety }: { safety: CephSafetyReport }) {
  if (!safety.asked) return null;
  if (safety.error !== undefined) {
    return (
      <div className="rounded-[8px] bg-amber-500/10 px-3.5 py-3 text-sm">
        <div className="flex items-center gap-2 font-medium text-amber-700 dark:text-amber-400">
          <AlertTriangle className="h-4 w-4" />
          Ceph could not be asked
        </div>
        <p className="mt-1 text-muted-foreground">{safety.error}</p>
      </div>
    );
  }
  if (!safety.safe) {
    return (
      <div className="rounded-[8px] bg-destructive/10 px-3.5 py-3 text-sm">
        <div className="flex items-center gap-2 font-medium text-destructive">
          <ShieldAlert className="h-4 w-4" />
          Ceph says this is not safe
        </div>
        <p className="mt-1 text-muted-foreground">
          {safety.status ?? "Ceph reports it is not safe."}
        </p>
      </div>
    );
  }
  return (
    <p className="text-sm text-muted-foreground">
      Ceph reports it is safe to stop this OSD.
    </p>
  );
}

function PreflightSummary({ assessment }: { assessment: CephOSDPreflight }) {
  const critical = assessment.severity === "critical";
  const warning = assessment.severity === "warning";

  return (
    <div className="space-y-3">
      <div className="panel grid grid-cols-2 gap-3 rounded-[8px] px-3.5 py-3 text-sm">
        <Projection
          label="Hosts serving data"
          before={assessment.hosts_serving}
          after={assessment.hosts_serving_after}
        />
        <Projection
          label="OSDs up and in"
          before={assessment.osds_serving}
          after={assessment.osds_serving_after}
          total={assessment.osds_total}
        />
        {assessment.pools.length > 0 && (
          <div className="col-span-2 border-t pt-2.5">
            <div className="text-xs text-muted-foreground">Pool redundancy</div>
            <div className="mt-1 space-y-0.5">
              {assessment.pools.map((pool) => (
                <div
                  key={pool.pool_name}
                  className="flex justify-between gap-3 font-mono text-[12.5px]"
                >
                  <span>{pool.pool_name}</span>
                  <span className="text-muted-foreground">
                    size {pool.size} / min_size {pool.min_size}
                  </span>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>

      {assessment.warnings.length > 0 && (
        <div
          className={cn(
            "rounded-[8px] px-3.5 py-3 text-sm",
            critical ? "bg-destructive/10" : "bg-amber-500/10",
          )}
        >
          <div
            className={cn(
              "flex items-center gap-2 font-medium",
              critical
                ? "text-destructive"
                : "text-amber-700 dark:text-amber-400",
            )}
          >
            {critical ? (
              <ShieldAlert className="h-4 w-4" />
            ) : (
              <AlertTriangle className="h-4 w-4" />
            )}
            {critical
              ? "This can stall guest I/O"
              : "Redundancy will be reduced"}
          </div>
          <ul className="mt-2 list-disc space-y-1 pl-5 text-muted-foreground">
            {assessment.warnings.map((text) => (
              <li key={text}>{text}</li>
            ))}
          </ul>
          {(critical || warning) && (
            <p className="mt-2 text-xs text-muted-foreground">
              Assumes Ceph&apos;s default host-level failure domain. Clusters
              using an OSD-level or rack-level domain may differ.
            </p>
          )}
        </div>
      )}
    </div>
  );
}

function Projection({
  label,
  before,
  after,
  total,
}: {
  label: string;
  before: number;
  after: number;
  total?: number;
}) {
  const drops = after < before;

  return (
    <div>
      <div className="text-xs text-muted-foreground">{label}</div>
      <div className="mt-0.5 font-mono">
        <span>{before}</span>
        <span className="mx-1 text-muted-foreground">&rarr;</span>
        <span
          className={cn(
            drops && "font-semibold text-amber-700 dark:text-amber-400",
          )}
        >
          {after}
        </span>
        {total !== undefined && (
          <span className="ml-1 text-xs text-muted-foreground">of {total}</span>
        )}
      </div>
    </div>
  );
}
