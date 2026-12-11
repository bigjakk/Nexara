import { useCallback, useEffect, useRef } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useWebSocketStore } from "@/stores/websocket-store";
import { usePermissions } from "@/hooks/usePermissions";
import { useTaskLogStore } from "@/stores/task-log-store";
import { upidWorkerType } from "@/features/history/lib/history";
import type { NexaraEvent } from "@/types/ws";

const DEBOUNCE_MS = 300;

/**
 * A History is re-read at most once per this window: every audit entry or task
 * event of the cluster marks each of its Histories stale, a re-read costs what
 * the object's history costs, and the server finishes a superseded read anyway.
 * The first event after a quiet spell re-reads at once; the rest of its burst
 * wait for the window to end, and are one re-read, which opens the next window.
 */
export const HISTORY_THROTTLE_MS = 5_000;

/**
 * The Proxmox workers that rewrite a guest's config (fork_worker names in
 * qemu-server src/PVE/API2/Qemu.pm and pve-container src/PVE/API2/LXC.pm,
 * LXC/Snapshot.pm): a disk or volume move, a resize, a snapshot rollback and
 * an async config update. Only these re-read the guest editors on finishing,
 * because a config re-read drops what an editor has staged.
 */
const CONFIG_CHANGING_TASKS = new Set([
  "qmmove",
  "move_volume",
  "resize",
  "qmrollback",
  "vzrollback",
  "qmconfig",
]);

/**
 * The workers of a node's disk creates and destroys (pve-storage
 * API2/Disks/*.pm fork_worker). The API call returns once the worker is
 * forked, so the node's disks are read again when the task ends.
 */
const DISK_TASKS = new Set([
  "zfscreate",
  "zfsremove",
  "lvmcreate",
  "lvmremove",
  "lvmthincreate",
  "lvmthinremove",
  "dircreate",
  "dirremove",
]);

/**
 * The Ceph workers that create or destroy a monitor, manager, metadata server
 * or file system: the lists on the Ceph tab change when one ends, however
 * long it ran (task_mapping.go files the same names).
 */
const CEPH_LIFECYCLE_TASKS = new Set([
  "cephcreatemon",
  "cephdestroymon",
  "cephcreatemgr",
  "cephdestroymgr",
  "cephcreatemds",
  "cephdestroymds",
  "cephfscreate",
  "cephdestroyfs",
]);

/** An open throttle window: when it ends, and whether an event came in it. */
interface ThrottleWindow {
  timer: ReturnType<typeof setTimeout>;
  pending: boolean;
}

/**
 * Subscribes to WS event channels and invalidates TanStack Query caches
 * when backend state changes. Replaces aggressive polling with push-driven
 * updates while keeping long-interval polling as a safety fallback.
 */
export function useEventInvalidation(clusterIds: string[]): void {
  const queryClient = useQueryClient();
  const { hasPermission } = usePermissions();
  const canViewAudit = hasPermission("view", "audit");
  const subscribe = useWebSocketStore((s) => s.subscribe);
  const unsubscribe = useWebSocketStore((s) => s.unsubscribe);

  // Accumulate query keys to invalidate, then flush after debounce.
  // Prefix keys match hierarchically (TanStack default); exact keys match
  // only the literal key — used where a prefix would fan out too far.
  const pendingPrefixKeys = useRef<Set<string>>(new Set());
  const pendingExactKeys = useRef<Set<string>>(new Set());
  // Clusters whose cached guest configs (["clusters", cid, "vms" or
  // "containers", id, "config"]) are to be re-read. A task event names the
  // guest by UPID, not by the id those keys hold, so it is each of them.
  const pendingConfigClusters = useRef<Set<string>>(new Set());
  // A PBS task event names the task, not its server, so it is every server's
  // task list that is stale.
  const pendingPBSTasks = useRef(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  // Each History key's open throttle window.
  const historyWindows = useRef(new Map<string, ThrottleWindow>());

  const flush = useCallback(() => {
    const prefixKeys = Array.from(pendingPrefixKeys.current);
    const exactKeys = Array.from(pendingExactKeys.current);
    const configClusters = new Set(pendingConfigClusters.current);
    pendingPrefixKeys.current.clear();
    pendingExactKeys.current.clear();
    pendingConfigClusters.current.clear();
    const pbsTasks = pendingPBSTasks.current;
    pendingPBSTasks.current = false;
    timerRef.current = null;

    if (pbsTasks) {
      void queryClient.invalidateQueries({
        predicate: ({ queryKey: k }) =>
          k[0] === "pbs-servers" && k[2] === "tasks",
      });
    }

    if (configClusters.size > 0) {
      void queryClient.invalidateQueries({
        predicate: ({ queryKey: k }) =>
          k.length === 5 &&
          k[0] === "clusters" &&
          configClusters.has(k[1] as string) &&
          (k[2] === "vms" || k[2] === "containers") &&
          k[4] === "config",
      });
    }

    for (const serialized of prefixKeys) {
      const key = JSON.parse(serialized) as string[];
      void queryClient.invalidateQueries({ queryKey: key });
    }
    for (const serialized of exactKeys) {
      const key = JSON.parse(serialized) as string[];
      void queryClient.invalidateQueries({ queryKey: key, exact: true });
    }
  }, [queryClient]);

  const armFlush = useCallback(() => {
    if (timerRef.current === null) {
      timerRef.current = setTimeout(flush, DEBOUNCE_MS);
    }
  }, [flush]);

  const scheduleInvalidation = useCallback(
    (...queryKeys: string[][]) => {
      for (const key of queryKeys) {
        pendingPrefixKeys.current.add(JSON.stringify(key));
      }
      armFlush();
    },
    [armFlush],
  );

  const scheduleHistoryInvalidation = useCallback(
    (key: string[]) => {
      const serialized = JSON.stringify(key);
      const windows = historyWindows.current;
      const open = windows.get(serialized);
      if (open) {
        open.pending = true;
        return;
      }
      const reread = () => {
        void queryClient.invalidateQueries({ queryKey: key });
      };
      const close = () => {
        const window = windows.get(serialized);
        if (!window?.pending) {
          windows.delete(serialized);
          return;
        }
        window.pending = false;
        reread();
        window.timer = setTimeout(close, HISTORY_THROTTLE_MS);
      };
      reread();
      windows.set(serialized, {
        timer: setTimeout(close, HISTORY_THROTTLE_MS),
        pending: false,
      });
    },
    [queryClient],
  );

  const scheduleExactInvalidation = useCallback(
    (...queryKeys: string[][]) => {
      for (const key of queryKeys) {
        pendingExactKeys.current.add(JSON.stringify(key));
      }
      armFlush();
    },
    [armFlush],
  );

  const handleEvent = useCallback(
    (payload: unknown) => {
      const event = payload as Partial<NexaraEvent>;
      if (!event.kind) return;

      const cid = event.cluster_id;

      switch (event.kind) {
        case "task_created":
        case "task_update":
          scheduleInvalidation(["recent-activity"], ["tasks"]);
          if (event.resource_type === "pbs_task") {
            pendingPBSTasks.current = true;
            armFlush();
          }
          // That cluster's schedule list (useScheduledTasks). An open
          // Schedules tab then sees a scheduled run once Proxmox has started
          // its task — the scheduler publishes task_created after recording
          // that task; a claim, or a run that fails before it reaches
          // Proxmox, publishes nothing — and re-reads when a task ends.
          // task_update comes from the collector marking the task finished,
          // which is BEFORE the scheduler's reconcile settles the schedule
          // row, so this read can still find the run "dispatched": the
          // settle itself arrives as schedule_change, below. Scoped to the
          // event's cluster; an event without one (a hand-made task update)
          // names no schedule list.
          // Every History of the cluster (useHistory) shows the task and how
          // it ended. Scoped to the event's cluster: a History is per object,
          // and an event names its cluster but not always its object.
          if (cid) {
            scheduleInvalidation(["clusters", cid, "schedules"]);
            scheduleHistoryInvalidation(["history", cid]);
          }
          if (
            event.kind === "task_update" &&
            cid &&
            event.resource_id &&
            CEPH_LIFECYCLE_TASKS.has(upidWorkerType(event.resource_id))
          ) {
            scheduleInvalidation(["clusters", cid, "ceph"]);
          }
          // A finished task that rewrote a guest's config (a disk move, say)
          // re-reads the guest editors and the storage list, which the task
          // progress dialog does itself when it is showing that task; this
          // covers it closed. task_update is sent once the task has ended.
          if (
            event.kind === "task_update" &&
            cid &&
            event.resource_id &&
            CONFIG_CHANGING_TASKS.has(upidWorkerType(event.resource_id))
          ) {
            const shown = useTaskLogStore.getState().focusedTask;
            if (shown?.upid !== event.resource_id || shown.clusterId !== cid) {
              pendingConfigClusters.current.add(cid);
              scheduleInvalidation(["clusters", cid, "storage"]);
            }
          }
          if (
            event.kind === "task_update" &&
            cid &&
            event.resource_id &&
            DISK_TASKS.has(upidWorkerType(event.resource_id))
          ) {
            const node = event.resource_id.split(":")[1] ?? "";
            scheduleInvalidation(["clusters", cid, "nodes", node, "disks"]);
          }
          break;

        case "audit_entry":
          scheduleInvalidation(["audit-log"], ["recent-activity"]);
          // A change with no task (a config edit, an HA resource) reaches a
          // History only as its audit entry.
          if (cid) {
            scheduleHistoryInvalidation(["history", cid]);
          }
          // A global kind's History (a PBS server's, a firewall template's)
          // reads every cluster, and rows that name none: any entry may be
          // one of its own. Its rows are all audit rows, so not on a task.
          scheduleHistoryInvalidation(["history", "global"]);
          break;

        case "vm_state_change":
          if (cid) {
            scheduleInvalidation(
              ["clusters", cid, "vms"],
              ["clusters", cid, "containers"],
            );
          }
          break;

        case "inventory_change":
          if (cid) {
            // Exact-match the clusters list and this cluster's detail row;
            // scoped prefixes for the affected collections. A bare
            // ["clusters"] prefix here used to refetch every cluster-scoped
            // query in the whole app on any VM change anywhere.
            scheduleExactInvalidation(["clusters"], ["clusters", cid]);
            scheduleInvalidation(
              ["clusters", cid, "nodes"],
              ["clusters", cid, "vms"],
              ["clusters", cid, "vmids"],
              ["clusters", cid, "containers"],
              ["clusters", cid, "storage"],
              ["clusters", cid, "vm-folders"],
              ["clusters", cid, "pools"],
              ["clusters", cid, "ha"],
              ["clusters", cid, "backup-jobs"],
            );
          }
          break;

        case "migration_update":
          scheduleInvalidation(["migrations"], ["recent-activity"]);
          if (cid) {
            scheduleInvalidation(["clusters", cid, "vms"]);
          }
          break;

        case "drs_action":
          scheduleInvalidation(["drs"], ["recent-activity"]);
          if (cid) {
            scheduleInvalidation(["clusters", cid, "vms"]);
          }
          break;

        case "ups_change":
          // A UPS changed state or reachability, or the NUT server list
          // moved. Readings that merely drift send nothing; the Power page
          // polls for those.
          scheduleInvalidation(
            ["nut-servers"],
            ["ups-devices"],
            ["ups-device"],
            ["ups-events"],
          );
          // A UPS's History lists its power events, which reach it only so.
          scheduleHistoryInvalidation(["history", "global"]);
          break;
        case "pbs_change":
          scheduleInvalidation(
            ["pbs-servers"],
            ["pbs-snapshots"],
            ["backup-coverage"],
            ["audit-log"],
            ["recent-activity"],
          );
          break;

        case "backup_archive_change":
          // The collector's listing of a cluster's backup storages changed
          // what it holds: a backup written, pruned or deleted, or a storage
          // that became readable or unreadable.
          scheduleInvalidation(
            ["backup-archives"],
            ["backup-storages"],
            ["backup-coverage"],
          );
          break;

        case "schedule_change":
          // The scheduler settled a run from its Proxmox task. The run's own
          // task_update came earlier, before the row changed, so this is
          // what shows the tab Success or Failed instead of Running. Nothing
          // else changes with it.
          if (cid) {
            scheduleInvalidation(["clusters", cid, "schedules"]);
          }
          break;

        case "snapshot_change":
          scheduleInvalidation(["guest-snapshots"]);
          // A per-guest resync names the guest; refresh its detail-tab
          // queries too. Never prefix-invalidate ["clusters", cid] here —
          // see the inventory_change note above.
          if (
            cid &&
            event.resource_id &&
            (event.resource_type === "vm" ||
              event.resource_type === "container")
          ) {
            scheduleInvalidation(
              ["clusters", cid, "vms", event.resource_id, "snapshots"],
              ["clusters", cid, "containers", event.resource_id, "snapshots"],
            );
          }
          break;

        case "cve_scan":
          if (cid) {
            scheduleInvalidation(["cve-scans", cid], ["security-posture", cid]);
          }
          break;

        case "alert_fired":
        case "alert_state_change":
          scheduleInvalidation(["alerts"], ["alert-rules"], ["alert-summary"]);
          if (cid) {
            scheduleInvalidation(
              ["cluster-alerts", cid],
              ["cluster-alert-count", cid],
            );
          }
          break;

        case "rolling_update":
          if (cid) {
            scheduleInvalidation(
              ["rolling-update-jobs", cid],
              ["rolling-update-job"],
              ["rolling-update-nodes"],
            );
          }
          break;

        case "ha_change":
          if (cid) {
            scheduleInvalidation(["clusters", cid, "ha"]);
          }
          break;

        case "access_change":
          if (cid) {
            scheduleInvalidation(["clusters", cid, "access"]);
          }
          break;

        case "pool_change":
          if (cid) {
            scheduleInvalidation(["clusters", cid, "pools"]);
          }
          break;

        case "replication_change":
          if (cid) {
            scheduleInvalidation(["clusters", cid, "replication"]);
          }
          break;

        case "acme_change":
          if (cid) {
            scheduleInvalidation(["clusters", cid, "acme"]);
          }
          break;

        // These four were published and never heard, so their pages showed a
        // change only at their next poll.
        case "report_generated":
          scheduleInvalidation(["report-runs"]);
          break;

        case "apt_repo_change":
          // resource_id is the node whose repositories changed.
          if (cid && event.resource_id) {
            scheduleInvalidation([
              "clusters",
              cid,
              "nodes",
              event.resource_id,
              "apt-repositories",
            ]);
          }
          break;

        case "vm_import":
          if (cid) {
            scheduleInvalidation(["clusters", cid, "vm-imports"]);
          }
          break;

        case "veeam_change":
          scheduleInvalidation(["veeam-servers"], ["veeam-guest-protection"]);
          break;
      }
    },
    [
      scheduleInvalidation,
      scheduleExactInvalidation,
      scheduleHistoryInvalidation,
      armFlush,
    ],
  );

  useEffect(() => {
    const channels: string[] = ["system:events"];
    for (const cid of clusterIds) {
      channels.push(`cluster:${cid}:events`);
    }

    // Audit rooms are gated on view:audit server-side (globally for
    // system:audit, per-cluster for cluster:<id>:audit). Subscribing without
    // the grant is harmless — the store ignores the rejection — but it costs
    // an RBAC lookup and a "forbidden" log line on every connect and
    // reconnect, for every such user. Ask only when we can be served.
    if (canViewAudit) {
      channels.push("system:audit");
      for (const cid of clusterIds) {
        channels.push(`cluster:${cid}:audit`);
      }
    }

    for (const ch of channels) {
      subscribe(ch, handleEvent);
    }

    const windows = historyWindows.current;
    return () => {
      for (const ch of channels) {
        unsubscribe(ch, handleEvent);
      }
      if (timerRef.current !== null) {
        clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      for (const window of windows.values()) {
        clearTimeout(window.timer);
      }
      windows.clear();
    };
  }, [clusterIds, canViewAudit, subscribe, unsubscribe, handleEvent]);
}
