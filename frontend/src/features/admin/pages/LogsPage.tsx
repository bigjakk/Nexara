import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Download, Loader2 } from "lucide-react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page/PageHeader";
import {
  SettingRow,
  SettingsFooter,
  SettingsSection,
} from "@/components/page/Settings";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { formatBytes, formatExactDateTime } from "@/lib/format";
import {
  SUPPORT_RANGES,
  useDownloadSupportBundle,
  useSetVerboseLogging,
  useSupportLogs,
  VERBOSE_DURATIONS,
  type SupportLogs,
  type SupportRange,
  type VerboseDuration,
} from "../api/support-queries";
import { AdminNav } from "../components/AdminNav";

/** Nexara's own logs, handed out in a support bundle. */
export function LogsPage() {
  const { t } = useTranslation("admin");
  const logs = useSupportLogs();
  const bundle = useDownloadSupportBundle();
  const [range, setRange] = useState<SupportRange>("24h");
  const [accessLog, setAccessLog] = useState(false);

  // Where the retention is set, and what it is: nobody should have to look it up.
  const summary = (): string => {
    const seconds = logs.data?.retention_seconds ?? 0;
    if (logs.data?.kept !== true) return t("logsPage.summary");
    if (seconds === 0) return t("logsPage.summaryAll");
    const days = Math.round(seconds / 86400);
    return days >= 2
      ? t("logsPage.summaryDays", { count: days })
      : t("logsPage.summaryHours", { count: Math.round(seconds / 3600) });
  };

  // How far back a log goes, so nobody asks for a week the files do not hold.
  const reach = (which: "server_log" | "access_log"): string => {
    const log = t(`logsPage.${which}`);
    const data: SupportLogs | undefined = logs.data;
    if (data === undefined) {
      return logs.isError ? t("logsPage.reachUnknown", { log }) : "";
    }
    if (!data.kept) return t("logsPage.reachOff");
    const { since, size_bytes, problem } = data[which];
    if (problem !== "") return t("logsPage.reachProblem", { log, problem });
    if (since === null) return t("logsPage.reachNothing", { log });
    return t("logsPage.reach", {
      log,
      date: formatExactDateTime(since),
      size: formatBytes(size_bytes),
    });
  };

  return (
    <div>
      <AdminNav />
      <div className="max-w-3xl space-y-5">
        <PageHeader
          help="logs"
          title={t("logsPage.title")}
          summary={summary()}
        />
        <SettingsSection
          title={t("logsPage.bundle")}
          description={t("logsPage.about")}
        >
          <SettingRow
            label={t("logsPage.range")}
            description={
              logs.data?.nearly_full === true
                ? `${reach("server_log")} ${t("logsPage.nearlyFull")}`
                : reach("server_log")
            }
            htmlFor="support-range"
          >
            <Select
              value={range}
              onValueChange={(v) => {
                setRange(v as SupportRange);
              }}
            >
              <SelectTrigger id="support-range" className="w-full sm:w-64">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {SUPPORT_RANGES.map((r) => (
                  <SelectItem key={r} value={r}>
                    {t(`logsPage.ranges.${r}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </SettingRow>
          <SettingRow
            label={t("logsPage.includeAccess")}
            description={`${t("logsPage.accessHint")} ${reach("access_log")}`}
            htmlFor="support-access"
          >
            <Switch
              id="support-access"
              checked={accessLog}
              onCheckedChange={setAccessLog}
            />
          </SettingRow>
          <SettingsFooter>
            <p className="min-w-0 flex-1 basis-64 text-[13px] text-muted-foreground">
              {t("logsPage.warning")}
            </p>
            <Button
              disabled={bundle.isPending}
              onClick={() => {
                bundle.mutate(
                  { range, accessLog },
                  {
                    onSuccess: (how) => {
                      // The browser shows nothing until Nexara has checked its
                      // connections, which one that hangs makes 8 seconds.
                      if (how === "ticket") toast.info(t("logsPage.starting"));
                    },
                  },
                );
              }}
            >
              {bundle.isPending ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Download className="h-4 w-4" />
              )}
              {t("logsPage.download")}
            </Button>
          </SettingsFooter>
        </SettingsSection>
        {logs.data !== undefined && <VerboseLogging logs={logs.data} />}
      </div>
    </div>
  );
}

/** Logs everything for a while, without a restart. */
function VerboseLogging({ logs }: { logs: SupportLogs }) {
  const { t } = useTranslation("admin");
  const set = useSetVerboseLogging();
  const [duration, setDuration] = useState<VerboseDuration>("15m");
  const until = logs.verbose_until;

  const row = () => {
    if (until === null && logs.level === "debug") {
      return (
        <SettingRow label={t("logsPage.verboseAlways")}>{null}</SettingRow>
      );
    }
    if (until !== null) {
      return (
        <SettingRow
          label={t("logsPage.verboseUntil", {
            date: formatExactDateTime(until),
          })}
          description={t("logsPage.verboseReplicas")}
        >
          <Button
            variant="outline"
            disabled={set.isPending}
            onClick={() => {
              set.mutate(null);
            }}
          >
            {set.isPending && <Loader2 className="h-4 w-4 animate-spin" />}
            {t("logsPage.verboseOff")}
          </Button>
        </SettingRow>
      );
    }
    return (
      <SettingRow label={t("logsPage.verboseFor")} htmlFor="verbose-duration">
        <Select
          value={duration}
          onValueChange={(v) => {
            setDuration(v as VerboseDuration);
          }}
        >
          <SelectTrigger id="verbose-duration" className="w-full sm:w-40">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {VERBOSE_DURATIONS.map((d) => (
              <SelectItem key={d} value={d}>
                {t(`logsPage.verboseDurations.${d}`)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button
          disabled={set.isPending}
          onClick={() => {
            set.mutate(duration);
          }}
        >
          {set.isPending && <Loader2 className="h-4 w-4 animate-spin" />}
          {t("logsPage.verboseOn")}
        </Button>
      </SettingRow>
    );
  };

  return (
    <SettingsSection
      title={t("logsPage.verbose")}
      description={t("logsPage.verboseAbout")}
    >
      {row()}
    </SettingsSection>
  );
}
