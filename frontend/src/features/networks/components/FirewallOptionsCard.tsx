import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Badge } from "@/components/ui/badge";
import { Panel } from "@/components/page/Panel";
import { SettingRow } from "@/components/page/Settings";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { usePermissions } from "@/hooks/usePermissions";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  isPVEAtLeast,
  isPVEVersionKnown,
  PVE_FEATURES,
} from "@/lib/pve-version";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import {
  useFirewallOptions,
  useSaveFirewallOptions,
  useSetFirewallOptions,
} from "../api/network-queries";
import {
  LOG_RATE_UNITS,
  MAX_LOG_BURST,
  logRatelimitProblem,
  parseLogRatelimit,
  printLogRatelimit,
  type LogRateUnit,
} from "../lib/firewall-options";
import type { FirewallOptions, FirewallOptionsUpdate } from "../types/network";

interface FirewallOptionsCardProps {
  clusterId: string;
}

type OptionsChange = Omit<FirewallOptionsUpdate, "digest">;

const POLICIES = ["ACCEPT", "DROP", "REJECT"] as const;
/** A forward policy cannot REJECT (pve-firewall $cluster_option_properties). */
const FORWARD_POLICIES = ["ACCEPT", "DROP"] as const;

/**
 * The cluster firewall's options, as Proxmox's datacenter Options grid
 * (FirewallOptions.js, fwtype dc). Each change is saved as it is made, with the
 * digest of the read on screen; the log rate limit has its own editor.
 */
export function FirewallOptionsCard({ clusterId }: FirewallOptionsCardProps) {
  const optionsQuery = useFirewallOptions(clusterId);
  const opts = optionsQuery.data;
  const setOpts = useSetFirewallOptions(clusterId);
  const pveVersion = useCluster(clusterId).data?.pve_version ?? "";
  const { t } = useTranslation("networks");
  // Open while turning the cluster firewall off waits on its confirmation.
  const [confirmDisable, setConfirmDisable] = useState<true | null>(null);
  const [editingRate, setEditingRate] = useState(false);
  // The options route takes manage:network on the cluster; without it the
  // card shows the settings read-only.
  const canEdit = usePermissions().canManage("network");

  // An unread enable is false for a read that failed as readily as for a
  // firewall that is off, and this badge is a statement about the cluster's
  // security posture. Say nothing rather than say "Disabled" about a setting
  // nobody managed to read — and withhold the controls, which would otherwise
  // offer to toggle from a state that was guessed.
  if (!opts) {
    return (
      <Panel title={t("firewallOptionsCard.options")}>
        <QueryStateNotice
          query={optionsQuery}
          subject={t("firewallOptionsCard.theClusterFirewallOptions")}
          empty={t("firewallOptionsCard.proxmoxReturnedNoFirewallOptions")}
          skeletonClassName="h-20 w-full"
        />
      </Panel>
    );
  }

  const save = (change: OptionsChange) => {
    setOpts.mutate({ ...change, digest: opts.digest ?? "" });
  };
  // Above 1, enable is the anti-lockout timestamp: on, for its 60 seconds.
  const isEnabled = (opts.enable ?? 0) >= 1;
  const disabled = !canEdit || setOpts.isPending;
  // As the rule editor's forward direction: where the release has it (8.3),
  // where it is already set, or while the release is unknown.
  const forward =
    opts.policy_forward !== undefined ||
    !isPVEVersionKnown(pveVersion) ||
    isPVEAtLeast(pveVersion, PVE_FEATURES.FIREWALL_FORWARD);
  // Each with what Proxmox's grid shows while it is unset.
  const policies: {
    key: "policy_in" | "policy_out" | "policy_forward";
    label: string;
    description: string;
    values: readonly string[];
    fallback: string;
  }[] = [
    {
      key: "policy_in",
      label: t("firewallOptionsCard.inboundPolicy"),
      description: t("firewallOptionsCard.whatHappensToIncomingTraffic"),
      values: POLICIES,
      fallback: "DROP",
    },
    {
      key: "policy_out",
      label: t("firewallOptionsCard.outboundPolicy"),
      description: t("firewallOptionsCard.whatHappensToOutgoingTraffic"),
      values: POLICIES,
      fallback: "ACCEPT",
    },
  ];
  if (forward) {
    policies.push({
      key: "policy_forward",
      label: t("firewallOptionsCard.forwardPolicy"),
      description: t("firewallOptionsCard.whatHappensToForwardedTraffic"),
      values: FORWARD_POLICIES,
      fallback: "ACCEPT",
    });
  }

  return (
    <Panel
      title={t("firewallOptionsCard.options")}
      aside={canEdit ? t("firewallOptionsCard.eachChangeIsSavedAs") : undefined}
      className="max-w-4xl"
    >
      <div className="divide-y">
        <SettingRow
          label={t("firewallOptionsCard.clusterFirewall")}
          description={t("firewallOptionsCard.whileItIsOffNo")}
        >
          <Badge variant={isEnabled ? "healthy" : "secondary"}>
            {isEnabled
              ? t("firewallOptionsCard.enabled")
              : t("firewallOptionsCard.disabled")}
          </Badge>
          {/* Turning it off stops every rule being enforced, at once: it asks
              first. Turning it on does not. */}
          {canEdit && (
            <Button
              variant="outline"
              size="sm"
              className={
                isEnabled
                  ? "border-destructive/50 text-destructive hover:bg-destructive/10 hover:text-destructive"
                  : undefined
              }
              onClick={() => {
                if (isEnabled) setConfirmDisable(true);
                else save({ enable: 1 });
              }}
              disabled={setOpts.isPending}
            >
              {isEnabled
                ? t("disableFirewall")
                : t("firewallOptionsCard.enableFirewall")}
            </Button>
          )}
          <ConfirmDeleteDialog
            target={confirmDisable}
            onClose={() => {
              setConfirmDisable(null);
            }}
            onConfirm={() => {
              save({ enable: 0 });
            }}
            title={() => t("disableClusterFirewallTitle")}
            description={() => t("disableClusterFirewallDesc")}
            confirmLabel={t("disableFirewall")}
          />
        </SettingRow>
        <SettingRow
          label="ebtables"
          description={t("firewallOptionsCard.ebtablesHint")}
          htmlFor="firewall-ebtables"
        >
          <Switch
            id="firewall-ebtables"
            checked={opts.ebtables ?? true}
            disabled={disabled}
            onCheckedChange={(on) => {
              save({ ebtables: on ? 1 : 0 });
            }}
          />
        </SettingRow>
        <SettingRow
          label={t("firewallOptionsCard.logRateLimit")}
          description={t("firewallOptionsCard.logRateLimitHint")}
        >
          <span className="font-mono text-[12.5px]">
            {opts.log_ratelimit ?? t("firewallOptionsCard.logRateLimitDefault")}
          </span>
          {canEdit && (
            <Button
              variant="outline"
              size="sm"
              aria-label={t("firewallOptionsCard.editLogRateLimit")}
              disabled={setOpts.isPending}
              onClick={() => {
                setEditingRate(true);
              }}
            >
              {t("common:edit")}
            </Button>
          )}
        </SettingRow>
        {policies.map((policy) => (
          <SettingRow
            key={policy.key}
            label={policy.label}
            description={policy.description}
            htmlFor={`firewall-${policy.key.replace("_", "-")}`}
          >
            <Select
              value={opts[policy.key] ?? policy.fallback}
              onValueChange={(val) => {
                const change: OptionsChange = {};
                change[policy.key] = val;
                save(change);
              }}
              disabled={disabled}
            >
              <SelectTrigger
                id={`firewall-${policy.key.replace("_", "-")}`}
                className="sm:w-44"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {policy.values.map((value) => (
                  <SelectItem key={value} value={value}>
                    {value}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </SettingRow>
        ))}
      </div>
      <LogRatelimitDialog
        clusterId={clusterId}
        open={editingRate}
        onClose={() => {
          setEditingRate(false);
        }}
      />
    </Panel>
  );
}

/** Proxmox's log rate limit editor (FirewallLograteEdit.js). */
function LogRatelimitDialog({
  clusterId,
  open,
  onClose,
}: {
  clusterId: string;
  open: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation("networks");
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) onClose();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("firewallOptionsCard.logRateLimit")}</DialogTitle>
        </DialogHeader>
        <LogRatelimitEditor clusterId={clusterId} onClose={onClose} />
      </DialogContent>
    </Dialog>
  );
}

/** Reads the options afresh as it opens, and edits from that read. */
function LogRatelimitEditor({
  clusterId,
  onClose,
}: {
  clusterId: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("networks");
  const query = useFirewallOptions(clusterId, true);
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <>
        <p className="text-sm text-destructive">
          {t("firewallOptionsCard.readFailed")}
        </p>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={() => {
              void query.refetch();
            }}
          >
            {t("common:refresh")}
          </Button>
        </DialogFooter>
      </>
    ) : (
      <Skeleton className="h-32" />
    );
  }
  return (
    <LogRatelimitForm
      key={generation}
      clusterId={clusterId}
      opened={opened}
      reload={reload}
      onClose={onClose}
    />
  );
}

function LogRatelimitForm({
  clusterId,
  opened,
  reload,
  onClose,
}: {
  clusterId: string;
  opened: FirewallOptions;
  reload: () => Promise<boolean>;
  onClose: () => void;
}) {
  const { t } = useTranslation("networks");
  const id = useId();
  const initial = parseLogRatelimit(opened.log_ratelimit);
  const [enable, setEnable] = useState(initial.enable);
  const [rate, setRate] = useState(String(initial.rate));
  const [unit, setUnit] = useState<LogRateUnit>(initial.unit);
  const [burst, setBurst] = useState(
    initial.burst === null ? "" : String(initial.burst),
  );
  const [error, setError] = useState("");
  const [stale, setStale] = useState(false);
  const [reloading, setReloading] = useState(false);
  const save = useSaveFirewallOptions(clusterId);
  const settle = useSaveOutcome();
  const limit = {
    enable,
    rate: Number(rate),
    unit,
    burst: burst.trim() === "" ? null : Number(burst),
  };
  const problem = logRatelimitProblem(limit);
  const pending = save.isPending || reloading;

  const submit = (change: OptionsChange) => {
    setError("");
    settle(save.mutateAsync({ ...change, digest: opened.digest ?? "" }), {
      action: t("firewallOptionsCard.saveLogRateLimitAction"),
      onSuccess: onClose,
      onError: (e) => {
        if (e instanceof ApiClientError && e.status === 409) setStale(true);
        else setError(describeError(e) || t("firewallOptionsCard.saveFailed"));
      },
    });
  };
  const onReload = () => {
    setError("");
    setReloading(true);
    void reload().then((ok) => {
      setReloading(false);
      if (!ok) setError(t("firewallOptionsCard.readFailed"));
    });
  };

  return (
    <>
      <div className="space-y-4">
        <div className="flex items-center gap-2">
          <Checkbox
            id={`${id}-enable`}
            checked={enable}
            onCheckedChange={(v) => {
              setEnable(v === true);
            }}
          />
          <Label htmlFor={`${id}-enable`}>
            {t("firewallOptionsCard.enable")}
          </Label>
        </div>
        <div className="space-y-2">
          <Label htmlFor={`${id}-rate`}>
            {t("firewallOptionsCard.logRateLimit")}
          </Label>
          <div className="flex items-center gap-2">
            <Input
              id={`${id}-rate`}
              type="number"
              min={1}
              className="w-28"
              value={rate}
              onChange={(e) => {
                setRate(e.target.value);
              }}
            />
            <span aria-hidden="true">/</span>
            <Select
              value={unit}
              onValueChange={(v) => {
                setUnit(v as LogRateUnit);
              }}
            >
              <SelectTrigger
                aria-label={t("firewallOptionsCard.rateUnit")}
                className="w-32"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {LOG_RATE_UNITS.map((u) => (
                  <SelectItem key={u} value={u}>
                    {u}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
        <div className="space-y-2">
          <Label htmlFor={`${id}-burst`}>
            {t("firewallOptionsCard.logBurstLimit")}
          </Label>
          <Input
            id={`${id}-burst`}
            type="number"
            min={0}
            max={MAX_LOG_BURST}
            className="w-28"
            value={burst}
            onChange={(e) => {
              setBurst(e.target.value);
            }}
          />
        </div>
        {problem !== null && (
          <p className="text-sm text-destructive">
            {problem === "rate"
              ? t("firewallOptionsCard.rateProblem")
              : t("firewallOptionsCard.burstProblem", { max: MAX_LOG_BURST })}
          </p>
        )}
      </div>
      {stale && (
        <p role="alert" className="text-sm text-destructive">
          {t("firewallOptionsCard.stale")}{" "}
          <Button
            variant="link"
            size="sm"
            className="h-auto p-0"
            disabled={pending}
            onClick={onReload}
          >
            {t("firewallOptionsCard.reload")}
          </Button>
        </p>
      )}
      {error !== "" && <p className="text-sm text-destructive">{error}</p>}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t("common:cancel")}
        </Button>
        {opened.log_ratelimit !== undefined && (
          <Button
            variant="outline"
            disabled={pending || stale}
            onClick={() => {
              submit({ delete: ["log_ratelimit"] });
            }}
          >
            {t("firewallOptionsCard.resetToDefault")}
          </Button>
        )}
        <Button
          disabled={pending || stale || problem !== null}
          onClick={() => {
            submit({ log_ratelimit: printLogRatelimit(limit) });
          }}
        >
          {t("common:save")}
        </Button>
      </DialogFooter>
    </>
  );
}
