import { Link, Navigate, useNavigate, useParams } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { ArrowLeft } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Panel } from "@/components/page/Panel";
import { PageHeader } from "@/components/page/PageHeader";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ApiClientError } from "@/lib/api-client";
import { useIsMobile } from "@/hooks/useIsMobile";
import { formatBytes, formatUptime } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { PortalMachineDetail } from "@/types/api";
import { usePortalAddresses } from "../api/portal-queries";
import { ActivityTab } from "../components/ActivityTab";
import { BackupsTab } from "../components/BackupsTab";
import { LeaveMachine } from "../components/LeaveMachine";
import { PeopleTab } from "../components/PeopleTab";
import { PortalConsole } from "../components/PortalConsole";
import { RestoreBanner } from "../components/RestoreBanner";
import { ResetPassword } from "../components/ResetPassword";
import { SnapshotsTab } from "../components/SnapshotsTab";
import { PowerControls } from "../components/PowerControls";
import { CpuHistory, UsageBars, UsageRates } from "../components/UsageBars";
import {
  heldForProvider,
  readOnlyReason,
  restoreIsOpen,
  stateOf,
} from "../lib/machine-state";
import { availableTabs, type MachineTab } from "../lib/tabs";
import { osKey } from "../lib/os-label";
import { offeredActions } from "../lib/power";
import { usePowerWatch } from "../lib/use-power-watch";

function Addresses({
  machineId,
  kind,
}: {
  machineId: string;
  kind: "vm" | "container";
}) {
  const { t } = useTranslation("portal");
  const q = usePortalAddresses(machineId, true);
  if (q.isPending) {
    return (
      <p className="text-sm text-muted-foreground">{t("addresses.loading")}</p>
    );
  }
  // Only a VM has a guest agent to install.
  const hint =
    !q.isError &&
    !q.data.available &&
    q.data.reason === "agent_not_running" &&
    kind === "vm";
  if (q.isError || !q.data.available) {
    return (
      <p className="text-sm text-muted-foreground">
        {hint ? t("addresses.none") : t("addresses.unavailable")}
      </p>
    );
  }
  const rows = q.data.addresses;
  if (rows.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">{t("addresses.empty")}</p>
    );
  }
  return (
    <ul className="space-y-1.5 text-sm">
      {rows.map((a) => (
        <li key={a.name} className="flex flex-wrap gap-x-3">
          <span className="w-16 shrink-0 text-muted-foreground">{a.name}</span>
          <span className="min-w-0 break-all font-mono text-xs leading-5">
            {[...a.ipv4, ...a.ipv6].join(", ")}
          </span>
        </li>
      ))}
    </ul>
  );
}

/** `beside`: in the narrow column next to the console, two columns at most. */
function Details({
  machine,
  beside,
}: {
  machine: PortalMachineDetail;
  beside: boolean;
}) {
  const { t } = useTranslation("portal");
  const rows: [string, string][] = [];
  if (machine.cpu_count !== undefined)
    rows.push([t("details.cpus"), String(machine.cpu_count)]);
  if (machine.memory_bytes !== undefined)
    rows.push([t("details.memory"), formatBytes(machine.memory_bytes)]);
  if (machine.disk_bytes !== undefined)
    rows.push([t("details.disk"), formatBytes(machine.disk_bytes)]);
  if (machine.uptime_seconds !== undefined && machine.state === "running")
    rows.push([t("details.uptime"), formatUptime(machine.uptime_seconds)]);
  const os = osKey(machine.os);
  if (os !== "") rows.push([t("details.os"), t(`os.${os}`)]);
  if (rows.length === 0) return null;
  return (
    <Panel title={t("details.title")}>
      <dl
        className={cn(
          "grid grid-cols-2 gap-x-6 gap-y-2 text-sm sm:grid-cols-3",
          beside && "lg:grid-cols-2",
        )}
      >
        {rows.map(([k, v]) => (
          <div key={k}>
            <dt className="text-xs text-muted-foreground">{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
    </Panel>
  );
}

/** One machine: its header and tabs, and under them the tab's page. */
export function PortalMachinePage({ tab = "overview" }: { tab?: MachineTab }) {
  const { t } = useTranslation("portal");
  const { machineId = "" } = useParams();
  const navigate = useNavigate();
  const { query, status, start, settled } = usePowerWatch(machineId);
  // A phone keeps one column with a Power panel; a computer puts power in the
  // header and the console beside the rest of the overview.
  const isMobile = useIsMobile();

  if (query.isPending) return <Skeleton className="h-40 w-full" />;
  // A failed background poll keeps the last answer (and an open console).
  // A 404 on a poll means access was removed or the machine detached: it is
  // gone, so the last data is not kept.
  const gone =
    query.error instanceof ApiClientError && query.error.status === 404;
  if (query.data === undefined || gone) {
    return (
      <div className="space-y-3">
        <BackLink />
        <p role="alert" className="text-sm text-muted-foreground">
          {query.error instanceof ApiClientError && query.error.status === 404
            ? t("notAvailable")
            : t("machineFailed")}
        </p>
      </div>
    );
  }

  const m = query.data;
  const refreshFailed = query.isError;
  const state = stateOf(m);
  const reason = readOnlyReason(m);
  // Power waits while staff hold the machine; the console does not.
  const held = heldForProvider(m.restore);
  const noPower = reason !== null || held;
  // A container held after a restore reads as unavailable though it may be there: say what holds it.
  const notice =
    held && (reason === null || reason === "unavailable")
      ? m.restore?.provider_told === true
        ? "held"
        : "heldUntold"
      : reason;
  const running = m.state === "running";
  const tabs = availableTabs(m);
  // A tab the caller may not open (a link, or a permission taken away) is the overview.
  if (!tabs.includes(tab)) {
    return <Navigate to={`/portal/machines/${machineId}`} replace />;
  }
  const mayUseConsole =
    reason === null && m.permissions.includes("control.console");
  const showPower = status !== "idle" || offeredActions(m, noPower).length > 0;
  const power = (layout: "row" | "split") => (
    <PowerControls
      machine={m}
      readOnly={noPower}
      status={status}
      onRequested={start}
      layout={layout}
    />
  );

  return (
    <div className="space-y-5">
      <BackLink />
      <PageHeader
        title={m.name.trim() === "" ? t("unnamed") : m.name}
        summary={t(`kind.${m.kind}`)}
        actions={
          <>
            <Badge variant={state.tone}>{t(`state.${state.key}`)}</Badge>
            {!isMobile && showPower && power("split")}
          </>
        }
      />
      {refreshFailed && (
        <p role="status" className="text-sm text-muted-foreground">
          {t("refreshFailed")}
        </p>
      )}
      {/* A machine its restore removed says so on every tab. */}
      {m.gone != null && <RestoreBanner restore={m.gone} />}
      {m.gone == null && notice !== null && (
        <p role="status" className="text-sm text-muted-foreground">
          {t(`notice.${notice}`)}
        </p>
      )}
      <Tabs
        value={tab}
        onValueChange={(next) => {
          void navigate(
            next === "overview"
              ? `/portal/machines/${machineId}`
              : `/portal/machines/${machineId}/${next}`,
          );
        }}
      >
        {tabs.length > 1 && (
          <TabsList aria-label={t("tabs.label")}>
            {tabs.map((id) => (
              <TabsTrigger key={id} value={id}>
                {t(`tabs.${id}`)}
              </TabsTrigger>
            ))}
          </TabsList>
        )}
        {/* Mounted on every tab, hidden off the overview, so the console
            stays connected while the person looks at another tab. */}
        <TabsContent value="overview" forceMount hidden={tab !== "overview"}>
          {tab === "overview" && m.gone == null && (
            <div className="mb-5 empty:hidden">
              <RestoreBanner restore={m.restore} />
            </div>
          )}
          {/* Two columns on a wide screen: the console, and beside it what
              the machine is doing. One column otherwise, the console first. */}
          <div
            className={cn(
              "grid gap-5",
              mayUseConsole &&
                "lg:grid-cols-[minmax(0,1fr)_20rem] lg:items-start",
            )}
          >
            {(mayUseConsole || isMobile) && (
              <div className="min-w-0 space-y-5 empty:hidden">
                {mayUseConsole && (
                  <Panel title={t("console.title")}>
                    <PortalConsole
                      machineId={m.id}
                      name={m.name}
                      running={running}
                      wake={settled}
                      active={tab === "overview"}
                    />
                  </Panel>
                )}
                {isMobile && tab === "overview" && showPower && (
                  <Panel title={t("power.title")}>{power("row")}</Panel>
                )}
              </div>
            )}
            {tab === "overview" && (
              <div className="min-w-0 space-y-5">
                {m.available && (
                  <Panel title={t("usage.title")}>
                    <div className="space-y-4">
                      <UsageBars usage={m.usage} />
                      <CpuHistory history={m.history} />
                      {m.usage !== null && <UsageRates usage={m.usage} />}
                    </div>
                  </Panel>
                )}
                <Details machine={m} beside={mayUseConsole} />
                {m.available && running && (
                  <Panel title={t("addresses.title")}>
                    <Addresses machineId={m.id} kind={m.kind} />
                  </Panel>
                )}
                {!m.is_owner && <LeaveMachine machineId={m.id} />}
              </div>
            )}
          </div>
        </TabsContent>
        <TabsContent value="snapshots">
          <SnapshotsTab machine={m} />
        </TabsContent>
        <TabsContent value="backups">
          <BackupsTab machine={m} />
        </TabsContent>
        <TabsContent value="people">
          <PeopleTab machine={m} />
        </TabsContent>
        <TabsContent value="activity">
          <ActivityTab machineId={m.id} />
        </TabsContent>
        <TabsContent value="settings">
          <ResetPassword
            machineId={m.id}
            state={m.state}
            disabled={restoreIsOpen(m.restore)}
          />
        </TabsContent>
      </Tabs>
    </div>
  );
}

function BackLink() {
  const { t } = useTranslation("portal");
  return (
    <Link
      to="/portal"
      className="inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
    >
      <ArrowLeft className="h-3.5 w-3.5" />
      {t("back")}
    </Link>
  );
}
