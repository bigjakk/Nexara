import { useId, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import {
  ChevronLeft,
  ChevronRight,
  ChevronsLeft,
  ChevronsRight,
  Loader2,
} from "lucide-react";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Segmented } from "@/components/ui/segmented";
import { pad2 } from "@/lib/format";
import { useNodeFirewallLog } from "@/features/clusters/api/cluster-queries";
import {
  FIREWALL_LOG_PAGE,
  useFirewallLog,
  useGuestFirewallLog,
  type FirewallLogPage,
} from "../api/firewall-extra-queries";

/** A datetime-local value for an instant, in the browser's own time. */
function localInput(ms: number): string {
  const d = new Date(ms);
  return (
    `${String(d.getFullYear())}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}` +
    `T${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  );
}

/** A datetime-local value (it names no offset, so local time) in epoch seconds. */
function epochOf(value: string): number | undefined {
  const ms = Date.parse(value);
  return Number.isNaN(ms) ? undefined : Math.floor(ms / 1000);
}

type LogMode = "live" | "range";

/** What is read: the cluster's firewall log or a node's (both Proxmox's node
 *  log), or one guest's (the lines of its node's log that start with its VMID). */
type FirewallLogViewProps = {
  clusterId: string;
  /** Controls beside the view's own, as the cluster's node picker. */
  actions?: ReactNode;
} & (
  { scope: "cluster" | "node"; node: string } | { scope: "guest"; vmid: string }
);

/**
 * A node's firewall log as Proxmox's log view (proxmox-widget-toolkit
 * panel/LogView.js; node Firewall → Log): Live, the newest lines read again,
 * or the lines between Since and Until (three days back to now at first),
 * paged by Proxmox's total.
 */
export function FirewallLogView(props: FirewallLogViewProps) {
  const { clusterId, actions, scope } = props;
  const node = props.scope === "guest" ? "" : props.node;
  const vmid = props.scope === "guest" ? props.vmid : "";
  const { t } = useTranslation("networks");
  const id = useId();
  const [mode, setMode] = useState<LogMode>("live");
  const [since, setSince] = useState(() =>
    localInput(Date.now() - 3 * 86_400_000),
  );
  const [until, setUntil] = useState(() => localInput(Date.now()));
  // The offset of the page's first line; null is the newest page.
  const [start, setStart] = useState<number | null>(null);
  const sinceEpoch = epochOf(since);
  const untilEpoch = epochOf(until);
  const badRange =
    mode === "range" &&
    (sinceEpoch === undefined ||
      untilEpoch === undefined ||
      sinceEpoch > untilEpoch);
  const page: FirewallLogPage =
    mode === "live"
      ? { start }
      : { start, since: sinceEpoch, until: untilEpoch };
  const live = mode === "live" && start === null;
  const read = badRange ? "" : clusterId;
  const clusterLog = useFirewallLog(
    scope === "cluster" ? read : "",
    node,
    page,
    live,
  );
  const nodeLog = useNodeFirewallLog(
    scope === "node" ? read : "",
    node,
    page,
    live,
  );
  const guestLog = useGuestFirewallLog(
    scope === "guest" ? read : "",
    vmid,
    page,
    live,
  );
  const query =
    scope === "cluster" ? clusterLog : scope === "node" ? nodeLog : guestLog;
  const entries = badRange ? [] : (query.data?.items ?? []);
  const total = query.data?.total ?? 0;
  const first = entries[0]?.n;
  const last = entries[entries.length - 1]?.n;
  // Proxmox numbers the lines from 1 at the oldest, so the first line shown
  // is at offset first - 1.
  const shownFrom = first === undefined ? 0 : first - 1;
  const atOldest = shownFrom === 0;
  const atNewest = start === null || (last !== undefined && last >= total);
  const busy = query.isFetching;
  const goTo = (offset: number) => {
    setStart(offset + FIREWALL_LOG_PAGE >= total ? null : Math.max(0, offset));
  };

  return (
    <Panel
      flush
      title={t("firewallLogView.title")}
      aside={
        busy ? (
          <span className="flex items-center gap-1.5">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            {t("firewallLogView.loading")}
          </span>
        ) : total > 0 && !badRange ? (
          t("firewallLogView.lineCount", { count: total })
        ) : undefined
      }
      actions={
        <>
          {actions}
          <Segmented
            aria-label={t("firewallLogView.mode")}
            value={mode}
            onValueChange={(v) => {
              setMode(v);
              setStart(null);
            }}
            options={[
              { value: "live", label: t("firewallLogView.live") },
              { value: "range", label: t("firewallLogView.range") },
            ]}
          />
        </>
      }
    >
      {mode === "range" && (
        <div className="flex flex-wrap items-end gap-3 px-[18px] pb-3">
          <div className="space-y-1">
            <Label htmlFor={`${id}-since`}>{t("firewallLogView.since")}</Label>
            <Input
              id={`${id}-since`}
              type="datetime-local"
              className="h-8 w-56"
              value={since}
              onChange={(e) => {
                setSince(e.target.value);
                setStart(null);
              }}
            />
          </div>
          <div className="space-y-1">
            <Label htmlFor={`${id}-until`}>{t("firewallLogView.until")}</Label>
            <Input
              id={`${id}-until`}
              type="datetime-local"
              className="h-8 w-56"
              value={until}
              onChange={(e) => {
                setUntil(e.target.value);
                setStart(null);
              }}
            />
          </div>
          {badRange && (
            <p className="pb-1.5 text-sm text-destructive">
              {t("firewallLogView.sinceAfterUntil")}
            </p>
          )}
        </div>
      )}
      {badRange ? null : entries.length === 0 ? (
        <div className="px-[18px] pb-1">
          <QueryStateNotice
            query={query}
            subject={t("firewallLogView.subject")}
            empty={t("firewallLogView.empty")}
            skeletonClassName="h-32 w-full"
          />
        </div>
      ) : (
        <>
          <div className="max-h-[28rem] overflow-auto border-y bg-foreground/[0.03] px-[18px] py-3">
            <pre className="text-xs leading-relaxed">
              {entries.map((entry) => (
                <div
                  key={entry.n}
                  className="whitespace-pre-wrap [overflow-wrap:anywhere]"
                >
                  {entry.t}
                </div>
              ))}
            </pre>
          </div>
          {total > FIREWALL_LOG_PAGE && (
            <div className="flex flex-wrap items-center justify-between gap-2 px-[18px] pt-3">
              <span className="text-[12.5px] text-muted-foreground">
                {t("firewallLogView.pageLines", {
                  first: first ?? 0,
                  last: last ?? 0,
                  total,
                })}
              </span>
              <div className="flex items-center gap-1">
                <Button
                  aria-label={t("firewallLogView.oldest")}
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7"
                  disabled={atOldest || busy}
                  onClick={() => {
                    setStart(0);
                  }}
                >
                  <ChevronsLeft className="h-4 w-4" />
                </Button>
                <Button
                  aria-label={t("firewallLogView.previous")}
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7"
                  disabled={atOldest || busy}
                  onClick={() => {
                    setStart(Math.max(0, shownFrom - FIREWALL_LOG_PAGE));
                  }}
                >
                  <ChevronLeft className="h-4 w-4" />
                </Button>
                <Button
                  aria-label={t("firewallLogView.next")}
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7"
                  disabled={atNewest || busy}
                  onClick={() => {
                    goTo(shownFrom + FIREWALL_LOG_PAGE);
                  }}
                >
                  <ChevronRight className="h-4 w-4" />
                </Button>
                <Button
                  aria-label={t("firewallLogView.newest")}
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7"
                  disabled={start === null || busy}
                  onClick={() => {
                    setStart(null);
                  }}
                >
                  <ChevronsRight className="h-4 w-4" />
                </Button>
              </div>
            </div>
          )}
        </>
      )}
    </Panel>
  );
}
