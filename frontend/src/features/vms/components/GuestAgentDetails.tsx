import { useTranslation } from "react-i18next";
import { DetailField } from "@/components/DetailField";
import { DefGrid } from "@/components/page/Panel";
import { formatBytes } from "@/lib/format";
import { useGuestAgentRead } from "../api/guest-agent-queries";

/** How many filesystems and users the card lists before it says how many more. */
const LIST_LIMIT = 4;

/**
 * The rest of what a running guest agent reports: filesystems, logged-in
 * users, time zone and freeze status (get-fsinfo, get-users, get-timezone,
 * fsfreeze-status). Each is its own read, and an agent that blocks one loses
 * that row only, as the hostname does.
 */
export function GuestAgentDetails({
  clusterId,
  vmId,
}: {
  clusterId: string;
  vmId: string;
}) {
  const { t } = useTranslation("vms");
  const fs = useGuestAgentRead(clusterId, vmId, "get-fsinfo", true).data
    ?.result;
  const users = useGuestAgentRead(clusterId, vmId, "get-users", true).data
    ?.result;
  const zone = useGuestAgentRead(clusterId, vmId, "get-timezone", true).data
    ?.result;
  const freeze = useGuestAgentRead(clusterId, vmId, "fsfreeze-status", true)
    .data?.result;

  // A refusing agent answers 200 with an object where the list should be
  // ({error: {...}}), so what is not the expected shape is no row.
  const mounted = (Array.isArray(fs) ? fs : []).filter(
    (f) => f.mountpoint !== "",
  );
  const loggedIn = [
    ...new Set((Array.isArray(users) ? users : []).map((u) => u.user)),
  ];
  const zoneName = typeof zone?.zone === "string" ? zone.zone : undefined;
  const frozen =
    freeze === "frozen" || freeze === "thawed" ? freeze : undefined;
  if (
    mounted.length === 0 &&
    loggedIn.length === 0 &&
    zoneName === undefined &&
    frozen === undefined
  ) {
    return null;
  }
  const more = (total: number) =>
    total > LIST_LIMIT
      ? t("guestAgent.andMore", { count: total - LIST_LIMIT })
      : "";

  return (
    <div className="space-y-3">
      <DefGrid>
        {zoneName !== undefined && (
          <DetailField label={t("guestAgent.timeZone")}>{zoneName}</DetailField>
        )}
        {frozen !== undefined && (
          <DetailField label={t("guestAgent.filesystemState")}>
            {frozen === "frozen"
              ? t("guestAgent.frozen")
              : t("guestAgent.thawed")}
          </DetailField>
        )}
        {loggedIn.length > 0 && (
          <DetailField label={t("guestAgent.users")}>
            {loggedIn.slice(0, LIST_LIMIT).join(", ")}
            {more(loggedIn.length) && ` ${more(loggedIn.length)}`}
          </DetailField>
        )}
      </DefGrid>
      {mounted.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[22rem] text-left text-sm">
            <caption className="pb-1.5 text-left font-semibold">
              {t("guestAgent.filesystems")}
            </caption>
            <tbody>
              {mounted.slice(0, LIST_LIMIT).map((f) => (
                <tr key={f.mountpoint} className="border-b last:border-0">
                  <td className="py-1.5 pr-4 font-mono text-[12.5px]">
                    {f.mountpoint}
                  </td>
                  <td className="py-1.5 pr-4 text-muted-foreground">
                    {f.type}
                  </td>
                  <td className="py-1.5">
                    {f["total-bytes"] !== undefined &&
                    f["used-bytes"] !== undefined
                      ? t("guestAgent.usedOf", {
                          used: formatBytes(f["used-bytes"]),
                          total: formatBytes(f["total-bytes"]),
                        })
                      : "—"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {more(mounted.length) && (
            <p className="pt-1 text-xs text-muted-foreground">
              {more(mounted.length)}
            </p>
          )}
        </div>
      )}
    </div>
  );
}
