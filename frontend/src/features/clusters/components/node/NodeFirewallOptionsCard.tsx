import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { SettingRow } from "@/components/page/Settings";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { usePermissions } from "@/hooks/usePermissions";
import { offersOnNode, PVE_FEATURES } from "@/lib/pve-version";
import { LOG_LEVELS } from "@/features/networks/lib/firewall-rules";
import { useCluster, useClusterNodes } from "../../api/cluster-queries";
import {
  useNodeFirewallOptions,
  useSetNodeFirewallOptions,
  type NodeFirewallOptionsUpdate,
} from "../../api/node-firewall-queries";

type FlagKey = "nosmurfs" | "tcpflags" | "ndp" | "nftables";
type NumberKey = "nf_conntrack_max" | "nf_conntrack_tcp_timeout_established";
type LevelKey =
  | "log_level_in"
  | "log_level_out"
  | "log_level_forward"
  | "tcp_flags_log_level"
  | "smurf_log_level";

/** The rows of Proxmox's node Options grid (FirewallOptions.js, fwtype node),
 *  each with what the grid shows while the option is unset. */
const FLAGS: readonly { key: FlagKey; fallback: boolean }[] = [
  { key: "nosmurfs", fallback: true },
  { key: "tcpflags", fallback: false },
  { key: "ndp", fallback: true },
  { key: "nftables", fallback: false },
];

const NUMBERS: readonly { key: NumberKey; min: number }[] = [
  { key: "nf_conntrack_max", min: 32768 },
  { key: "nf_conntrack_tcp_timeout_established", min: 7875 },
];

const LEVELS: readonly LevelKey[] = [
  "log_level_in",
  "log_level_out",
  "log_level_forward",
  "tcp_flags_log_level",
  "smurf_log_level",
];

interface NodeFirewallOptionsCardProps {
  clusterId: string;
  nodeName: string;
}

/** What a switch waits on: turning the node firewall on or off, or nftables. */
type Pending = { key: "enable" | "nftables"; on: boolean };

/**
 * A node's firewall options, each saved as it changes with the digest it was
 * read with. Turning the firewall or nftables on or off asks first.
 */
export function NodeFirewallOptionsCard({
  clusterId,
  nodeName,
}: NodeFirewallOptionsCardProps) {
  const { t } = useTranslation("networks");
  const id = useId();
  const optionsQuery = useNodeFirewallOptions(clusterId, nodeName);
  const opts = optionsQuery.data;
  const set = useSetNodeFirewallOptions(clusterId, nodeName);
  const canEdit = usePermissions().canManage("network");
  const release = useCluster(clusterId).data?.pve_version ?? "";
  const nodeVersion =
    useClusterNodes(clusterId).data?.find((n) => n.name === nodeName)
      ?.pve_version ?? "";
  const [confirm, setConfirm] = useState<Pending | null>(null);

  if (!opts) {
    return (
      <Panel title={t("nodeFirewall.options")}>
        <QueryStateNotice
          query={optionsQuery}
          subject={t("nodeFirewall.optionsSubject")}
          empty={t("nodeFirewall.noOptions")}
          skeletonClassName="h-20 w-full"
        />
      </Panel>
    );
  }

  /** One change, with the digest the card read. */
  const save = (fill: (u: NodeFirewallOptionsUpdate) => void) => {
    const update: NodeFirewallOptionsUpdate = { digest: opts.digest ?? "" };
    fill(update);
    set.mutate(update);
  };
  const enabled = opts.enable !== false;
  const disabled = !canEdit || set.isPending;
  // As the rule editor's forward direction: where the release has it, or where
  // it is already set.
  const offers = (feature: string, present: boolean) =>
    present || offersOnNode(release, nodeVersion, feature);

  return (
    <Panel
      title={t("nodeFirewall.options")}
      aside={canEdit ? t("firewallOptionsCard.eachChangeIsSavedAs") : undefined}
      className="max-w-4xl"
    >
      <div className="divide-y">
        <SettingRow
          label={t("nodeFirewall.firewall")}
          description={t("nodeFirewall.firewallHint")}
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
                setConfirm({ key: "enable", on: !enabled });
              }}
            >
              {enabled ? t("guestFirewall.turnOff") : t("guestFirewall.turnOn")}
            </Button>
          )}
        </SettingRow>
        {FLAGS.filter(
          (flag) =>
            flag.key !== "nftables" ||
            offers(PVE_FEATURES.FIREWALL_NFTABLES, opts.nftables !== undefined),
        ).map((flag) => (
          <SettingRow
            key={flag.key}
            label={t(`nodeFirewall.${flag.key}`)}
            description={
              flag.key === "nftables" ? t("nodeFirewall.nftablesHint") : undefined
            }
            htmlFor={`${id}-${flag.key}`}
          >
            <Switch
              id={`${id}-${flag.key}`}
              checked={opts[flag.key] ?? flag.fallback}
              disabled={disabled}
              onCheckedChange={(on) => {
                if (flag.key === "nftables") {
                  setConfirm({ key: "nftables", on });
                  return;
                }
                save((u) => {
                  u[flag.key] = on ? 1 : 0;
                });
              }}
            />
          </SettingRow>
        ))}
        {NUMBERS.map((num) => (
          <NumberRow
            key={`${num.key}:${String(opts[num.key] ?? "")}`}
            id={`${id}-${num.key}`}
            label={t(`nodeFirewall.${num.key}`)}
            min={num.min}
            value={opts[num.key]}
            disabled={disabled}
            onCommit={(value) => {
              save((u) => {
                if (value === undefined) u.delete = [num.key];
                else u[num.key] = value;
              });
            }}
          />
        ))}
        {LEVELS.filter(
          (key) =>
            key !== "log_level_forward" ||
            offers(
              PVE_FEATURES.FIREWALL_FORWARD,
              opts.log_level_forward !== undefined,
            ),
        ).map((key) => (
          <SettingRow
            key={key}
            label={t(`nodeFirewall.${key}`)}
            htmlFor={`${id}-${key}`}
          >
            <Select
              value={opts[key] ?? "nolog"}
              onValueChange={(v) => {
                save((u) => {
                  u[key] = v;
                });
              }}
              disabled={disabled}
            >
              <SelectTrigger id={`${id}-${key}`} className="sm:w-44">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {LOG_LEVELS.map((v) => (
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
        target={confirm}
        onClose={() => {
          setConfirm(null);
        }}
        onConfirm={({ key, on }) => {
          save((u) => {
            u[key] = on ? 1 : 0;
          });
        }}
        title={({ key, on }) =>
          t(`nodeFirewall.confirm.${key}.${on ? "onTitle" : "offTitle"}`)
        }
        description={({ key, on }) =>
          t(`nodeFirewall.confirm.${key}.${on ? "on" : "off"}`)
        }
        confirmLabel={({ on }) =>
          on ? t("guestFirewall.turnOn") : t("guestFirewall.turnOff")
        }
        destructive={({ key, on }) => key === "enable" && !on}
      />
    </Panel>
  );
}

/** A whole-number option with a minimum, committed when the field is left;
 *  emptied, it is reset to Proxmox's default. */
function NumberRow({
  id,
  label,
  min,
  value,
  disabled,
  onCommit,
}: {
  id: string;
  label: string;
  min: number;
  value: number | undefined;
  disabled: boolean;
  onCommit: (value: number | undefined) => void;
}) {
  const { t } = useTranslation("networks");
  const [draft, setDraft] = useState(value === undefined ? "" : String(value));
  const parsed = draft.trim() === "" ? undefined : Number(draft);
  const invalid =
    parsed !== undefined && (!Number.isInteger(parsed) || parsed < min);
  const commit = () => {
    if (invalid || parsed === value) return;
    onCommit(parsed);
  };
  return (
    <SettingRow
      label={label}
      description={invalid ? t("nodeFirewall.atLeast", { min }) : undefined}
      htmlFor={id}
    >
      <Input
        id={id}
        inputMode="numeric"
        className="sm:w-44"
        placeholder={t("nodeFirewall.default")}
        value={draft}
        disabled={disabled}
        aria-invalid={invalid}
        onChange={(e) => {
          setDraft(e.target.value);
        }}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === "Enter") commit();
        }}
      />
    </SettingRow>
  );
}
