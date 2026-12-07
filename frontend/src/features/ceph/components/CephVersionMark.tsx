import { CircleArrowUp } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { VersionLag } from "../lib/ceph-services";

/**
 * A daemon's version, marked when it is behind the newest installed: restart
 * it when its host already has the newer version, else upgrade the host first
 * (Proxmox's OSD and Services views).
 */
export function CephVersionMark({
  version,
  lag,
  daemon = "osd",
}: {
  version: string | undefined;
  lag: VersionLag | undefined;
  /** The hint names the OSD, or no daemon type. */
  daemon?: "osd" | "other";
}) {
  const { t } = useTranslation("ceph");
  if (version === undefined) return "—";
  if (lag === undefined) return version;
  const hint = t(
    `${daemon === "osd" ? "osdVersion" : "daemonVersion"}${lag === "restart" ? "Restart" : "Upgrade"}`,
  );
  return (
    <span
      className="inline-flex items-center gap-1.5 text-amber-700 dark:text-amber-400"
      title={hint}
    >
      <CircleArrowUp aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
      {version}
      <span className="sr-only">{hint}</span>
    </span>
  );
}
