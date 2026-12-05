import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";

/**
 * A manager's or metadata server's state as Proxmox lists it: the quiet dot
 * for a daemon Ceph sees (active, standby, up:*), red for stopped, muted for
 * unknown (Ceph cannot be read for it).
 */
export function CephDaemonState({ state }: { state: string | undefined }) {
  const { t } = useTranslation("ceph");
  const stopped = state === "stopped";
  const unknown = state === undefined || state === "" || state === "unknown";
  const label = stopped
    ? t("services.stateStopped")
    : unknown
      ? t("services.stateUnknown")
      : state === "active"
        ? t("services.mgrActive")
        : state === "standby"
          ? t("services.mgrStandby")
          : state;
  return (
    <span
      className={cn(
        "inline-flex items-center gap-2 whitespace-nowrap",
        stopped && "font-semibold text-red-700 dark:text-red-400",
        unknown && "text-muted-foreground",
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "h-2 w-2 shrink-0 rounded-full",
          stopped
            ? "bg-red-500"
            : unknown
              ? "bg-muted-foreground/40"
              : "bg-emerald-500",
        )}
      />
      {label}
    </span>
  );
}
