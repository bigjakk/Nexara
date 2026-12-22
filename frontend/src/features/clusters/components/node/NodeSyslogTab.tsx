import { useState, type ReactNode } from "react";
import { Loader2 } from "lucide-react";

import { LogPager } from "@/components/page/LogPager";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { PBS_FEATURES, pbsOffers } from "@/features/backup/lib/pbs-version";
import type { HostRef } from "@/lib/host-ref";
import {
  isNodePVEAtLeast,
  isPVEVersionKnown,
  nodePVEVersion,
  PVE_NODE_FEATURES,
} from "@/lib/pve-version";
import { useNodeSyslog } from "../../api/cluster-queries";
import { serviceUnit } from "../../lib/journal";
import { JournalView } from "./JournalView";

// Sent to the API as relative offsets (`24h`), which it resolves server-side.
//
// These used to be rendered into a `YYYY-MM-DD` date computed from the
// BROWSER's clock, and the node reads that string in its OWN timezone — so on
// any node behind the browser, the "Today" preset asked journalctl for a window
// starting in the future and got back its literal "-- No entries --", which
// reads as a node with no logs. A relative offset carries no wall-clock date,
// so there is no timezone to disagree about.
//
// "Today" is gone with it: it was the preset that tripped the bug, and it
// duplicated "Last 24h" anyway. "Last 1h" is the genuinely shorter window it
// never provided.
const SYSLOG_TIMESPANS = [
  { value: "1", label: "1h", ariaLabel: "Last hour" },
  { value: "24", label: "24h", ariaLabel: "Last 24 hours" },
  { value: "72", label: "3d", ariaLabel: "Last 3 days" },
  { value: "168", label: "7d", ariaLabel: "Last week" },
] as const;

type SyslogTimespan = (typeof SYSLOG_TIMESPANS)[number]["value"];

const SYSLOG_PAGE_SIZE = 500;

/**
 * A host's system log: Proxmox's journal view, which brought its filters with
 * pve-manager 9.2.4 and PBS 4.2.3 (and on a host whose version is not known
 * yet); an older one keeps the syslog reader. With `service`, one service's
 * log. `version` is the node's own pve-manager version, as the node list
 * carries it, or the PBS server's full version.
 */
export function SyslogTab({
  host,
  version,
  service,
  notice,
}: {
  host: HostRef;
  version: string;
  service?: string | undefined;
  /** Replaces the failure notice for a read PBS refused, when it has something to say. */
  notice?: ((error: unknown) => ReactNode) | undefined;
}) {
  const journal =
    host.kind === "pve-node"
      ? !isPVEVersionKnown(nodePVEVersion(version)) ||
        isNodePVEAtLeast(version, PVE_NODE_FEATURES.JOURNAL_FILTERS)
      : pbsOffers(version, PBS_FEATURES.JOURNAL_FILTERS);
  return journal ? (
    <JournalView
      host={host}
      unit={service === undefined ? undefined : serviceUnit(service)}
      notice={notice}
    />
  ) : (
    <SyslogReader host={host} service={service} notice={notice} />
  );
}

function SyslogReader({
  host,
  service,
  notice,
}: {
  host: HostRef;
  notice?: ((error: unknown) => ReactNode) | undefined;
  /** A fixed service filter, which the reader then does not offer to change. */
  service?: string | undefined;
}) {
  const [serviceFilter, setServiceFilter] = useState(service ?? "");
  const [timespanHours, setTimespanHours] = useState<SyslogTimespan>("24");
  // The first line wanted, 0-based; null is the newest page, the last
  // SYSLOG_PAGE_SIZE lines whatever the total. A step back that stops short of
  // the page after it asks for fewer lines, so none is shown twice.
  const [{ start, limit }, setPage] = useState<{
    start: number | null;
    limit: number;
  }>({ start: null, limit: SYSLOG_PAGE_SIZE });
  const since = `${timespanHours}h`;

  const syslogQuery = useNodeSyslog(host, {
    limit,
    start: start ?? undefined,
    service: serviceFilter || undefined,
    since,
  });
  const { data, isFetching } = syslogQuery;
  const entries = data?.items;
  const total = data?.total ?? 0;
  // The range and the steps come from the line numbers the server sent: the
  // newest page holds the last lines, so it does not start on a page boundary.
  const firstN = entries?.[0]?.n ?? 1;
  const lastN = entries?.[entries.length - 1]?.n ?? 0;

  const goTo = (offset: number) => {
    setPage({
      start: offset + SYSLOG_PAGE_SIZE >= total ? null : Math.max(0, offset),
      limit: SYSLOG_PAGE_SIZE,
    });
  };
  const goPrevious = () => {
    const offset = Math.max(0, firstN - 1 - SYSLOG_PAGE_SIZE);
    setPage({ start: offset, limit: firstN - 1 - offset });
  };

  // Reset to the newest page when the timespan changes
  const handleTimespanChange = (hours: SyslogTimespan) => {
    setTimespanHours(hours);
    setPage({ start: null, limit: SYSLOG_PAGE_SIZE });
  };

  return (
    <Panel
      flush
      title="System log"
      aside={
        isFetching ? (
          <span className="flex items-center gap-1.5">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            Loading logs…
          </span>
        ) : total > 0 ? (
          `${total.toLocaleString()} ${total === 1 ? "entry" : "entries"}`
        ) : undefined
      }
      actions={
        <>
          <Segmented
            aria-label="Time span"
            value={timespanHours}
            onValueChange={handleTimespanChange}
            options={SYSLOG_TIMESPANS}
          />
          {service === undefined && (
            <Input
              aria-label="Filter by service"
              className="h-8 w-44"
              placeholder="Filter by service…"
              value={serviceFilter}
              onChange={(e) => {
                setServiceFilter(e.target.value);
                setPage({ start: null, limit: SYSLOG_PAGE_SIZE });
              }}
            />
          )}
        </>
      }
    >
      {!entries || entries.length === 0 ? (
        <div className="px-[18px] pb-1">
          {notice?.(syslogQuery.error) ?? (
            <QueryStateNotice
              query={syslogQuery}
              subject={
                host.kind === "pve-node"
                  ? "this node's syslog"
                  : "this server's syslog"
              }
              empty="No syslog entries found."
              skeletonClassName="h-64 w-full"
            />
          )}
        </div>
      ) : (
        <>
          <div className="max-h-[600px] overflow-auto border-y bg-foreground/[0.03] px-[18px] py-3">
            <pre className="text-xs leading-relaxed">
              {entries.map((entry) => (
                <div key={entry.n} className="hover:bg-foreground/[0.06]">
                  {entry.t}
                </div>
              ))}
            </pre>
          </div>
          {total > SYSLOG_PAGE_SIZE && (
            <LogPager
              text={`${firstN.toLocaleString()}–${lastN.toLocaleString()} of ${total.toLocaleString()} entries`}
              labels={{
                oldest: "Oldest lines",
                previous: "Previous page",
                next: "Next page",
                newest: "Newest lines",
              }}
              canPrevious={firstN > 1}
              canNext={lastN < total}
              canNewest={start !== null}
              busy={isFetching}
              onOldest={() => {
                goTo(0);
              }}
              onPrevious={goPrevious}
              onNext={() => {
                goTo(lastN);
              }}
              onNewest={() => {
                setPage({ start: null, limit: SYSLOG_PAGE_SIZE });
              }}
            />
          )}
        </>
      )}
    </Panel>
  );
}
