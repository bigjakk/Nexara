import { useTranslation } from "react-i18next";

import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { SettingRow } from "@/components/page/Settings";
import {
  DNSDialog,
  EditFromRead,
  TimezoneDialog,
} from "@/features/clusters/components/node/NodeSettingsDialogs";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";
import { PBSNetworkPanel } from "./PBSNetworkPanel";
import { dnsChange } from "./lib/dns";
import {
  usePBSDNS,
  usePBSTime,
  useSetPBSTimezone,
  useUpdatePBSDNS,
} from "./api/system-queries";

/**
 * Network/Time: the server's time zone and clock, its DNS settings and its network interfaces, stacked as PBS's tab has them.
 */
export function PBSNetworkTimeTab({ pbsId }: { pbsId: string }) {
  return (
    <div className="space-y-5">
      <TimePanel pbsId={pbsId} />
      <DNSPanel pbsId={pbsId} />
      <PBSNetworkPanel pbsId={pbsId} />
    </div>
  );
}

function TimePanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-system");
  const can = usePBSServerCan(pbsId);
  const query = usePBSTime(pbsId);
  const save = useSetPBSTimezone(pbsId);
  return (
    <Panel title={t("time.title")}>
      {query.data === undefined ? (
        <QueryStateNotice
          query={query}
          subject={t("time.subject")}
          empty={null}
        />
      ) : (
        <div className="divide-y">
          <SettingRow label={t("time.timezone")}>
            <span>{query.data.timezone}</span>
            {can.server("manage", "pbs") && (
              <EditFromRead
                label={t("time.edit")}
                subject={t("time.subject")}
                query={query}
                saving={save.isPending}
                dialog={({ opened, close, fallbackFocus }) => (
                  <TimezoneDialog
                    nodeName={t("server")}
                    opened={opened}
                    save={save}
                    onClose={close}
                    fallbackFocus={fallbackFocus}
                  />
                )}
              />
            )}
          </SettingRow>
          <SettingRow label={t("time.serverTime")}>
            {/* localtime is epoch seconds shifted to the zone, so it is read as UTC. */}
            <span>
              {new Date(query.data.localtime * 1000)
                .toISOString()
                .slice(0, 19)
                .replace("T", " ")}
            </span>
          </SettingRow>
        </div>
      )}
    </Panel>
  );
}

function DNSPanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-system");
  const can = usePBSServerCan(pbsId);
  const query = usePBSDNS(pbsId);
  const update = useUpdatePBSDNS(pbsId);
  if (query.data === undefined && isPBSRefusal(query.error)) {
    return <PBSPrivilegeNotice error={query.error} />;
  }
  const cfg = query.data?.config;
  return (
    <Panel title={t("dns.title")}>
      {cfg === undefined ? (
        <QueryStateNotice
          query={query}
          subject={t("dns.subject")}
          empty={null}
        />
      ) : (
        <div className="divide-y">
          <SettingRow label={t("dns.search")}>
            <span>{cfg.search ?? ""}</span>
            {can.server("manage", "pbs") && (
              <EditFromRead
                label={t("dns.edit")}
                subject={t("dns.subject")}
                query={query}
                saving={update.isPending}
                dialog={({ opened, close, fallbackFocus }) => (
                  <DNSDialog
                    nodeName={t("server")}
                    opened={{
                      search: opened.config.search ?? "",
                      dns1: opened.config.dns1 ?? "",
                      dns2: opened.config.dns2 ?? "",
                      dns3: opened.config.dns3 ?? "",
                    }}
                    save={{
                      isPending: update.isPending,
                      mutate: (vars, options) => {
                        update.mutate(dnsChange(opened, vars), options);
                      },
                    }}
                    onClose={close}
                    fallbackFocus={fallbackFocus}
                  />
                )}
              />
            )}
          </SettingRow>
          {(["dns1", "dns2", "dns3"] as const).map((key, i) => (
            <SettingRow key={key} label={t("dns.server", { n: i + 1 })}>
              <span>{cfg[key] ?? ""}</span>
            </SettingRow>
          ))}
        </div>
      )}
    </Panel>
  );
}
