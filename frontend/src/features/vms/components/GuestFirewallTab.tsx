import { useState } from "react";
import { useTranslation } from "react-i18next";
import { CircleAlert } from "lucide-react";
import { Panel } from "@/components/page/Panel";
import { Segmented } from "@/components/ui/segmented";
import { useFirewallOptions } from "@/features/networks/api/network-queries";
import { useGuestFirewallOptions } from "@/features/networks/api/firewall-extra-queries";
import { FirewallAliasesPanel } from "@/features/networks/components/FirewallAliasesPanel";
import { FirewallIPSetsPanel } from "@/features/networks/components/FirewallIPSetsPanel";
import { FirewallLogView } from "@/features/networks/components/FirewallLogView";
import { FirewallRulesGrid } from "@/features/networks/components/FirewallRulesGrid";
import { useContainerConfig, useVMConfig } from "../api/vm-queries";
import { parseNet } from "../lib/vm-config-parsers";
import { parseCTNet } from "../lib/ct-net";
import type { ResourceKind } from "../types/vm";
import { GuestFirewallOptionsCard } from "./GuestFirewallOptionsCard";

interface GuestFirewallTabProps {
  clusterId: string;
  /** Nexara's id of the guest, for its config. */
  vmId: string;
  /** The guest's Proxmox VMID, which the firewall routes take. */
  vmid: number;
  kind: ResourceKind;
}

/** The views of the tab, in Proxmox's order (Config.js: Firewall, Options, Alias, IPSet, Log). */
const VIEWS = ["rules", "options", "aliases", "ipsets", "log"] as const;
type View = (typeof VIEWS)[number];

/** What keeps a guest's rules from applying, as far as was read. */
type Gap = "cluster" | "guest" | "nic";

/**
 * Proxmox enforces a guest's rules only while the cluster firewall and the
 * guest's own are on, and only on a network device with firewall=1
 * (pve-firewall). Unread state names nothing.
 */
function firewallGaps(
  clusterEnable: number | undefined,
  guestEnable: boolean | undefined,
  config: Record<string, unknown> | undefined,
  kind: ResourceKind,
): Gap[] {
  const gaps: Gap[] = [];
  if (clusterEnable === 0) gaps.push("cluster");
  if (guestEnable === false) gaps.push("guest");
  if (config !== undefined) {
    const nics = Object.entries(config).filter(
      ([key, value]) => /^net\d+$/.test(key) && typeof value === "string",
    ) as [string, string][];
    const ticked = nics.some(([, value]) =>
      kind === "ct" ? parseCTNet(value).firewall : parseNet(value).firewall,
    );
    if (!ticked) gaps.push("nic");
  }
  return gaps;
}

export function GuestFirewallTab({
  clusterId,
  vmId,
  vmid,
  kind,
}: GuestFirewallTabProps) {
  const { t } = useTranslation("networks");
  const id = String(vmid);
  const [view, setView] = useState<View>("rules");
  const cluster = useFirewallOptions(clusterId).data;
  const guest = useGuestFirewallOptions(clusterId, id).data;
  const vmConfig = useVMConfig(kind === "vm" ? clusterId : "", vmId).data;
  const ctConfig = useContainerConfig(
    kind === "ct" ? clusterId : "",
    vmId,
  ).data;
  const gaps = firewallGaps(
    cluster === undefined ? undefined : (cluster.enable ?? 0),
    guest === undefined ? undefined : (guest.enable ?? false),
    kind === "ct" ? ctConfig : vmConfig,
    kind,
  );

  return (
    <div className="space-y-4">
      <Panel>
        <p className="text-sm text-muted-foreground">
          {t("guestFirewall.status")}
        </p>
        {gaps.map((gap) => (
          <p
            key={gap}
            className="mt-2 flex items-center gap-2 text-sm text-amber-700 dark:text-amber-400"
          >
            <CircleAlert className="h-4 w-4 shrink-0" />
            {t(`guestFirewall.gap.${gap}`)}
          </p>
        ))}
      </Panel>
      <Segmented
        aria-label={t("guestFirewall.views.label")}
        size="md"
        value={view}
        onValueChange={setView}
        options={VIEWS.map((v) => ({
          value: v,
          label: t(`guestFirewall.views.${v}`),
        }))}
      />
      {view === "rules" && (
        <FirewallRulesGrid
          target={{ ruleSet: kind, clusterId, id }}
          title={t("guestFirewall.rules")}
          subject={t("guestFirewall.rulesSubject")}
        />
      )}
      {view === "options" && (
        <GuestFirewallOptionsCard
          clusterId={clusterId}
          vmid={id}
          kind={kind}
          clusterEnabled={
            cluster === undefined ? undefined : (cluster.enable ?? 0) !== 0
          }
        />
      )}
      {view === "aliases" && (
        <FirewallAliasesPanel scope={{ clusterId, vmid: id }} />
      )}
      {view === "ipsets" && (
        <>
          <p className="text-sm text-muted-foreground">
            {t("guestFirewall.ipsetsHint")}
          </p>
          <FirewallIPSetsPanel scope={{ clusterId, vmid: id }} />
        </>
      )}
      {view === "log" && (
        <FirewallLogView clusterId={clusterId} vmid={id} scope="guest" />
      )}
    </div>
  );
}
