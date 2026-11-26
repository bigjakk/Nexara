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
import { Switch } from "@/components/ui/switch";
import { usePermissions } from "@/hooks/usePermissions";
import {
  useGuestFirewallOptions,
  useSetGuestFirewallOptions,
  type GuestFirewallOptionsUpdate,
} from "@/features/networks/api/firewall-extra-queries";
import { LOG_LEVELS } from "@/features/networks/lib/firewall-rules";
import type { ResourceKind } from "../types/vm";

/** The guest flags with the value Proxmox's GUI shows while one is unset
 *  (FirewallOptions.js, fwtype vm). */
const FLAGS = [
  { key: "dhcp", fallback: true },
  { key: "ndp", fallback: true },
  { key: "radv", fallback: false },
  { key: "macfilter", fallback: true },
  { key: "ipfilter", fallback: false },
] as const;

const POLICIES = ["ACCEPT", "REJECT", "DROP"] as const;

/** The selects, with what Proxmox shows while one is unset. */
const CHOICES: readonly {
  key: "policy_in" | "policy_out" | "log_level_in" | "log_level_out";
  values: readonly string[];
  fallback: string;
}[] = [
  { key: "policy_in", values: POLICIES, fallback: "DROP" },
  { key: "policy_out", values: POLICIES, fallback: "ACCEPT" },
  { key: "log_level_in", values: LOG_LEVELS, fallback: "nolog" },
  { key: "log_level_out", values: LOG_LEVELS, fallback: "nolog" },
];

interface GuestFirewallOptionsCardProps {
  clusterId: string;
  /** The guest's Proxmox VMID. */
  vmid: string;
  /** Whether the cluster firewall is on; undefined while unread. */
  clusterEnabled: boolean | undefined;
  kind: ResourceKind;
}

/**
 * A guest's firewall options, each saved as it changes with the digest it was
 * read with. Turning the firewall on or off asks first.
 */
export function GuestFirewallOptionsCard({
  clusterId,
  vmid,
  clusterEnabled,
  kind,
}: GuestFirewallOptionsCardProps) {
  const { t } = useTranslation("networks");
  const id = useId();
  const optionsQuery = useGuestFirewallOptions(clusterId, vmid);
  const opts = optionsQuery.data;
  const set = useSetGuestFirewallOptions(clusterId, vmid);
  const canEdit = usePermissions().canManage("network");
  // Open while turning the firewall on (true) or off (false) waits on its
  // confirmation.
  const [confirmEnable, setConfirmEnable] = useState<boolean | null>(null);
  // Open while turning IP filter on waits on its confirmation: with no
  // ipfilter-net<N> set a VM's device keeps only its link-local IPv6.
  const [confirmIPFilter, setConfirmIPFilter] = useState<true | null>(null);

  if (!opts) {
    return (
      <Panel title={t("guestFirewall.options")}>
        <QueryStateNotice
          query={optionsQuery}
          subject={t("guestFirewall.optionsSubject")}
          empty={t("guestFirewall.noOptions")}
          skeletonClassName="h-20 w-full"
        />
      </Panel>
    );
  }

  /** One option, with the digest the card read. */
  const save = (fill: (u: GuestFirewallOptionsUpdate) => void) => {
    const update: GuestFirewallOptionsUpdate = { digest: opts.digest ?? "" };
    fill(update);
    set.mutate(update);
  };
  const enabled = opts.enable === true;
  const policyIn = opts.policy_in ?? "DROP";
  const disabled = !canEdit || set.isPending;

  return (
    <Panel
      title={t("guestFirewall.options")}
      aside={canEdit ? t("firewallOptionsCard.eachChangeIsSavedAs") : undefined}
      className="max-w-4xl"
    >
      <div className="divide-y">
        <SettingRow
          label={t("guestFirewall.firewall")}
          description={t("guestFirewall.firewallHint")}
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
        {FLAGS.map((flag) => (
          <SettingRow
            key={flag.key}
            label={t(`guestFirewall.${flag.key}`)}
            description={
              flag.key === "ipfilter"
                ? t("guestFirewall.ipfilterHint")
                : undefined
            }
            htmlFor={`${id}-${flag.key}`}
          >
            <Switch
              id={`${id}-${flag.key}`}
              checked={opts[flag.key] ?? flag.fallback}
              disabled={disabled}
              onCheckedChange={(on) => {
                if (flag.key === "ipfilter" && on) {
                  setConfirmIPFilter(true);
                  return;
                }
                save((u) => {
                  u[flag.key] = on ? 1 : 0;
                });
              }}
            />
          </SettingRow>
        ))}
        {CHOICES.map((choice) => (
          <SettingRow
            key={choice.key}
            label={t(`guestFirewall.${choice.key}`)}
            htmlFor={`${id}-${choice.key}`}
          >
            <Select
              value={opts[choice.key] ?? choice.fallback}
              onValueChange={(v) => {
                save((u) => {
                  u[choice.key] = v;
                });
              }}
              disabled={disabled}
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
          on ? t("guestFirewall.turnOnTitle") : t("guestFirewall.turnOffTitle")
        }
        description={(on) =>
          on ? (
            <>
              <span className="block">
                {policyIn === "DROP"
                  ? t("guestFirewall.dropsInbound")
                  : policyIn === "REJECT"
                    ? t("guestFirewall.rejectsInbound")
                    : t("guestFirewall.turnOnPlain")}
              </span>
              {clusterEnabled === false && (
                <span className="mt-2 block">
                  {t("guestFirewall.clusterOff")}
                </span>
              )}
            </>
          ) : (
            t("guestFirewall.turnOffDescription")
          )
        }
        confirmLabel={(on) =>
          on ? t("guestFirewall.turnOn") : t("guestFirewall.turnOff")
        }
        destructive={(on) => !on || policyIn !== "ACCEPT"}
      />
      <ConfirmDeleteDialog
        target={confirmIPFilter}
        onClose={() => {
          setConfirmIPFilter(null);
        }}
        onConfirm={() => {
          save((u) => {
            u.ipfilter = 1;
          });
        }}
        title={() => t("guestFirewall.ipfilterTitle")}
        description={() =>
          kind === "ct"
            ? t("guestFirewall.ipfilterContainer")
            : t("guestFirewall.ipfilterVM")
        }
        confirmLabel={t("guestFirewall.turnOn")}
      />
    </Panel>
  );
}
