import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Loader2 } from "lucide-react";

import { Panel } from "@/components/page/Panel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime } from "@/lib/format";
import type { PortalActivityEvent } from "@/types/api";
import { usePortalActivity } from "../api/portal-activity";

const OUTCOME_TONE = {
  ok: "secondary",
  failed: "destructive",
  running: "outline",
} as const;

function actorLabel(e: PortalActivityEvent, t: TFunction<"portal">): string {
  // The system makes the scheduled backups and rotates the oldest one away.
  if (
    e.actor === "system" &&
    (e.action === "backup.create" ||
      e.action === "backup.skip" ||
      e.action === "backup.delete")
  ) {
    return t(
      e.action === "backup.delete"
        ? "activity.automatic"
        : "activity.scheduled",
    );
  }
  switch (e.actor) {
    case "you":
      return t("activity.you");
    case "member":
      return e.actor_email ?? t("activity.provider");
    case "provider":
      return t("activity.provider");
    case "system":
      return t("activity.system");
  }
}

/** The sentence of an event, and whether its subject is already in it. */
function eventLine(
  e: PortalActivityEvent,
  t: TFunction<"portal">,
): { text: string; subjectIn: boolean } {
  if (e.subject !== null) {
    const time = formatDateTime(e.subject);
    switch (e.action) {
      case "backup.restore":
        return {
          text: t("activity.backupRestoredAt", { time }),
          subjectIn: true,
        };
      case "backup.delete":
        return {
          text: t("activity.backupDeletedAt", { time }),
          subjectIn: true,
        };
      case "backup.skip":
        return {
          text: t("activity.backupSkippedAt", { time }),
          subjectIn: true,
        };
    }
  }
  return { text: t(`activity.actions.${e.action}`), subjectIn: false };
}

/** What happened on the machine, newest first. */
export function ActivityTab({ machineId }: { machineId: string }) {
  const { t } = useTranslation("portal");
  const query = usePortalActivity(machineId);

  if (query.isPending) return <Skeleton className="h-32 w-full" />;
  if (query.data === undefined) {
    return (
      <p role="alert" className="text-sm text-muted-foreground">
        {t("activity.loadFailed")}
      </p>
    );
  }
  const events = query.data.pages.flatMap((p) => p.items);

  return (
    <Panel title={t("activity.title")}>
      {events.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("activity.empty")}</p>
      ) : (
        <ul className="divide-y">
          {events.map((e, i) => (
            <li
              key={`${e.time}-${String(i)}`}
              className="flex flex-wrap items-start justify-between gap-x-4 gap-y-1 py-3"
            >
              <div className="min-w-0 space-y-0.5">
                <p className="break-words text-sm">
                  {eventLine(e, t).text}
                  {!eventLine(e, t).subjectIn && e.subject !== null && (
                    <>
                      {" "}
                      <span className="break-all font-mono text-xs">
                        {e.subject}
                      </span>
                    </>
                  )}
                </p>
                <p className="text-xs text-muted-foreground">
                  {formatDateTime(e.time)} · {actorLabel(e, t)}
                </p>
              </div>
              <Badge variant={OUTCOME_TONE[e.outcome]}>
                {t(`activity.outcome.${e.outcome}`)}
              </Badge>
            </li>
          ))}
        </ul>
      )}
      {query.hasNextPage && (
        <div className="space-y-2 pt-3">
          {query.isFetchNextPageError && (
            <p role="status" className="text-sm text-muted-foreground">
              {t("activity.moreFailed")}
            </p>
          )}
          <Button
            variant="outline"
            size="sm"
            disabled={query.isFetchingNextPage}
            onClick={() => {
              void query.fetchNextPage();
            }}
          >
            {query.isFetchingNextPage && (
              <Loader2 className="h-4 w-4 animate-spin" />
            )}
            {t("activity.more")}
          </Button>
        </div>
      )}
    </Panel>
  );
}
