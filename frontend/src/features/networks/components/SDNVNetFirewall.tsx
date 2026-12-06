import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Segmented } from "@/components/ui/segmented";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { useSDNVNets } from "../api/network-queries";
import { FirewallRulesGrid } from "./FirewallRulesGrid";
import { VNetFirewallOptionsCard } from "./VNetFirewallOptionsCard";

const VIEWS = ["rules", "options"] as const;
type View = (typeof VIEWS)[number];

/**
 * The SDN's VNet firewall (pve-manager sdn/FirewallPanel.js): a VNet picked
 * from the applied ones (`?running=1`: Proxmox checks the firewall against the
 * running configuration), its rules and its options.
 */
export function SDNVNetFirewall({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("networks");
  const vnets = useSDNVNets(clusterId, "running");
  const [picked, setPicked] = useState("");
  const [view, setView] = useState<View>("rules");
  const names = (vnets.data ?? []).map((v) => v.vnet);
  const vnet = names.includes(picked) ? picked : (names[0] ?? "");

  if (vnets.data === undefined || names.length === 0) {
    return (
      <div className="px-[18px] pb-1">
        <QueryStateNotice
          query={vnets}
          subject={t("vnetFirewall.vnetsSubject")}
          empty={t("vnetFirewall.none")}
          skeletonClassName="h-10 w-full"
        />
      </div>
    );
  }
  return (
    <div className="space-y-4 px-[18px] pb-3">
      <div className="flex flex-wrap items-center gap-3">
        <Select value={vnet} onValueChange={setPicked}>
          <SelectTrigger
            aria-label={t("vnetFirewall.vnet")}
            className="sm:w-56"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {names.map((name) => (
              <SelectItem key={name} value={name}>
                {name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Segmented
          aria-label={t("vnetFirewall.view")}
          value={view}
          onValueChange={setView}
          options={VIEWS.map((v) => ({
            value: v,
            label: t(`vnetFirewall.views.${v}`),
          }))}
        />
      </div>
      {view === "rules" ? (
        <FirewallRulesGrid
          // A rule list is one VNet's: another VNet starts its own grid.
          key={vnet}
          target={{ ruleSet: "vnet", clusterId, id: vnet }}
          title={t("vnetFirewall.rules")}
          subject={t("vnetFirewall.rulesSubject")}
        />
      ) : (
        <VNetFirewallOptionsCard key={vnet} clusterId={clusterId} vnet={vnet} />
      )}
    </div>
  );
}
