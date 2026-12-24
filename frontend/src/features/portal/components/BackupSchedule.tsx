import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Panel } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { formatDateTime } from "@/lib/format";
import type { PortalBackupSchedule, PortalMachineDetail } from "@/types/api";
import {
  usePortalBackupSchedule,
  usePortalBackupScheduleSave,
} from "../api/portal-backups";
import {
  browserOffsetMinutes,
  localToUtc,
  utcToLocal,
} from "../lib/backup-schedule";

const selectClass =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs transition-colors focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring disabled:opacity-50";
const WEEKDAYS = [0, 1, 2, 3, 4, 5, 6] as const;
const HOURS = Array.from({ length: 24 }, (_, h) => h);
const clock = (minutes: number) =>
  `${String(Math.floor(minutes / 60)).padStart(2, "0")}:${String(minutes % 60).padStart(2, "0")}`;
const KINDS = ["off", "daily", "weekly"] as const;

/** The machine's schedule: chosen in the browser's time zone, kept in UTC. */
export function BackupSchedule({
  machine,
  canEdit,
  readOnly,
  available,
}: {
  machine: PortalMachineDetail;
  /** backup.create; without it the schedule is shown and not changed. */
  canEdit: boolean;
  /** The machine can be looked at but not changed (suspended, in review, unavailable, restoring). */
  readOnly: boolean;
  /** Backups are offered for the machine; while they are not, a schedule left on can only be turned off. */
  available: boolean;
}) {
  const { t } = useTranslation("portal");
  const query = usePortalBackupSchedule(machine.id);
  if (query.data === undefined) return null;
  // A schedule that does not run is shown only to someone who can turn it off.
  if (!available && (query.data.schedule === "off" || !canEdit)) return null;
  // Keyed on the saved schedule, so the form restarts from it after a save.
  return (
    <ScheduleForm
      key={`${query.data.schedule}-${String(query.data.weekday)}-${String(query.data.hour)}`}
      id={machine.id}
      saved={query.data}
      canEdit={canEdit}
      readOnly={readOnly}
      offOnly={!available}
      title={t("backups.schedule.title")}
    />
  );
}

function ScheduleForm({
  id,
  saved,
  canEdit,
  readOnly,
  offOnly,
  title,
}: {
  id: string;
  saved: PortalBackupSchedule;
  canEdit: boolean;
  readOnly: boolean;
  offOnly: boolean;
  title: string;
}) {
  const { t } = useTranslation("portal");
  const save = usePortalBackupScheduleSave(id);
  const offset = browserOffsetMinutes();
  // The times offered are the 24 UTC hours at the machine's minute, each named by its local time, so
  // a half-hour zone loses nothing and the hour that is saved is the one that is sent again.
  const localOf = (utcHour: number) =>
    utcToLocal({ weekday: 0, minutes: utcHour * 60 + saved.minute }, offset)
      .minutes;
  const local = utcToLocal(
    { weekday: saved.weekday, minutes: saved.hour * 60 + saved.minute },
    offset,
  );
  const [kind, setKind] = useState(saved.schedule);
  const [weekday, setWeekday] = useState(local.weekday);
  const [hour, setHour] = useState(saved.hour);
  const dirty =
    kind !== saved.schedule ||
    (kind !== "off" &&
      (hour !== saved.hour ||
        (kind === "weekly" && weekday !== local.weekday)));

  return (
    <Panel
      title={title}
      aside={
        saved.next_at === null
          ? undefined
          : t("backups.schedule.next", { time: formatDateTime(saved.next_at) })
      }
    >
      <div className="flex flex-wrap items-end gap-x-4 gap-y-3">
        <div className="w-36 space-y-1.5">
          <Label htmlFor="portal-schedule-kind">
            {t("backups.schedule.repeat")}
          </Label>
          <select
            id="portal-schedule-kind"
            className={selectClass}
            disabled={!canEdit}
            value={kind}
            onChange={(e) => {
              setKind(e.target.value as PortalBackupSchedule["schedule"]);
            }}
          >
            {KINDS.filter(
              (k) => !offOnly || k === "off" || k === saved.schedule,
            ).map((k) => (
              <option key={k} value={k}>
                {t(`backups.schedule.kind.${k}`)}
              </option>
            ))}
          </select>
        </div>
        {kind === "weekly" && (
          <div className="w-40 space-y-1.5">
            <Label htmlFor="portal-schedule-weekday">
              {t("backups.schedule.weekday")}
            </Label>
            <select
              id="portal-schedule-weekday"
              className={selectClass}
              disabled={!canEdit || offOnly}
              value={weekday}
              onChange={(e) => {
                setWeekday(Number(e.target.value));
              }}
            >
              {WEEKDAYS.map((d) => (
                <option key={d} value={d}>
                  {t(`backups.schedule.days.${String(d)}`)}
                </option>
              ))}
            </select>
          </div>
        )}
        {kind !== "off" && (
          <div className="w-28 space-y-1.5">
            <Label htmlFor="portal-schedule-hour">
              {t("backups.schedule.hour")}
            </Label>
            <select
              id="portal-schedule-hour"
              className={selectClass}
              disabled={!canEdit || offOnly}
              value={hour}
              onChange={(e) => {
                setHour(Number(e.target.value));
              }}
            >
              {[...HOURS]
                .sort((a, b) => localOf(a) - localOf(b))
                .map((h) => (
                  <option key={h} value={h}>
                    {clock(localOf(h))}
                  </option>
                ))}
            </select>
          </div>
        )}
        {canEdit && (
          <Button
            size="sm"
            disabled={!dirty || readOnly || save.isPending}
            onClick={() => {
              const utc = localToUtc(
                { weekday, minutes: localOf(hour) },
                offset,
              );
              save.mutate({
                schedule: kind,
                weekday: kind === "weekly" ? utc.weekday : 0,
                hour: kind === "off" ? 0 : hour,
              });
            }}
          >
            {t("backups.schedule.save")}
          </Button>
        )}
      </div>
      <p className="pt-2 text-xs text-muted-foreground">
        {t(offOnly ? "backups.schedule.offOnly" : "backups.schedule.note")}
      </p>
    </Panel>
  );
}
