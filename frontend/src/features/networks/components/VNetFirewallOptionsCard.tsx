import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { SettingRow } from "@/components/page/Settings";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { usePermissions } from "@/hooks/usePermissions";
import {
  useSetVNetFirewallOptions,
  useVNetFirewallOptions,
  type VNetFirewallOptionsUpdate,
} from "../api/vnet-firewall-queries";
import { LOG_LEVELS } from "../lib/firewall-rules";

/** The selects, with what Proxmox's grid shows while one is unset
 *  (FirewallOptions.js, fwtype vnet). */
const CHOICES = [
  { key: "policy_forward", values: ["ACCEPT", "DROP"], fallback: "ACCEPT" },
  { key: "log_level_forward", values: LOG_LEVELS, fallback: "nolog" },
] as const;

interface VNetFirewallOptionsCardProps {
  clusterId: string;
  vnet: string;
}

/**
 * A VNet firewall's options, each saved as it changes with the digest it was
 * read with. Turning the firewall on or off asks first.
 */
export function VNetFirewallOptionsCard({
  clusterId,
  vnet,
}: VNetFirewallOptionsCardProps) {
  const { t } = useTranslation("networks");
  const id = useId();
  const optionsQuery = useVNetFirewallOptions(clusterId, vnet);
  const opts = optionsQuery.data;
  const set = useSetVNetFirewallOptions(clusterId, vnet);
  const canEdit = usePermissions().canManage("network");
  // Open while turning the firewall on (true) or off (false) waits on its
  // confirmation.
  const [confirmEnable, setConfirmEnable] = useState<boolean | null>(null);

  if (!opts) {
    return (
      <Panel title={t("vnetFirewall.options")}>
        <QueryStateNotice
          query={optionsQuery}
          subject={t("vnetFirewall.optionsSubject")}
          empty={t("vnetFirewall.noOptions")}
          skeletonClassName="h-20 w-full"
        />
      </Panel>
    );
  }

  const save = (fill: (u: VNetFirewallOptionsUpdate) => void) => {
    const update: VNetFirewallOptionsUpdate = { digest: opts.digest ?? "" };
    fill(update);
    set.mutate(update);
  };
  const enabled = opts.enable === true;
  const policy = opts.policy_forward ?? "ACCEPT";

  return (
    <Panel
      title={t("vnetFirewall.options")}
      aside={canEdit ? t("firewallOptionsCard.eachChangeIsSavedAs") : undefined}
      className="max-w-4xl"
    >
      <div className="divide-y">
        <SettingRow
          label={t("vnetFirewall.firewall")}
          description={t("vnetFirewall.firewallHint")}
        >
          <Badge variant={enabled ? "healthy" : "secondary"}>
            {enabled
              ? t("firewallOptionsCard.enabled")
              : t("firewallOptionsCard.disabled")}
          </Badge>
          {canEdit && (
            <Button
              variant="outline"
              size="sm"
              disabled={set.isPending}
              onClick={() => {
                setConfirmEnable(!enabled);
              }}
            >
              {enabled ? t("guestFirewall.turnOff") : t("guestFirewall.turnOn")}
            </Button>
          )}
        </SettingRow>
        {CHOICES.map((choice) => (
          <SettingRow
            key={choice.key}
            label={t(`vnetFirewall.${choice.key}`)}
            htmlFor={`${id}-${choice.key}`}
          >
            <Select
              value={opts[choice.key] ?? choice.fallback}
              onValueChange={(v) => {
                save((u) => {
                  u[choice.key] = v;
                });
              }}
              disabled={!canEdit || set.isPending}
            >
              <SelectTrigger id={`${id}-${choice.key}`} className="sm:w-44">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {choice.values.map((v) => (
                  <SelectItem key={v} value={v}>
                    {v}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </SettingRow>
        ))}
      </div>
      <ConfirmDeleteDialog
        target={confirmEnable}
        onClose={() => {
          setConfirmEnable(null);
        }}
        onConfirm={(on) => {
          save((u) => {
            u.enable = on ? 1 : 0;
          });
        }}
        title={(on) =>
          on ? t("vnetFirewall.turnOnTitle") : t("vnetFirewall.turnOffTitle")
        }
        description={(on) =>
          on
            ? policy === "DROP"
              ? t("vnetFirewall.dropsForwarded")
              : t("vnetFirewall.turnOnPlain")
            : t("vnetFirewall.turnOffDescription")
        }
        confirmLabel={(on) =>
          on ? t("guestFirewall.turnOn") : t("guestFirewall.turnOff")
        }
        destructive={(on) => !on || policy !== "ACCEPT"}
      />
    </Panel>
  );
}
