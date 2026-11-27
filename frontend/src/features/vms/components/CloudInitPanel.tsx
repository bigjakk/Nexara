import { useEffect, useState } from "react";
import { Disc, Save } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { EmptyState } from "@/components/EmptyState";
import {
  SettingRow,
  SettingsFooter,
  SettingsSection,
} from "@/components/page/Settings";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import { useVMConfig, useSetVMConfig } from "../api/vm-queries";
import { isStaleDigest, pveBoolean } from "../lib/vm-config-parsers";
import type { VMConfig } from "../types/vm";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePermissions } from "@/hooks/usePermissions";
import {
  isPVEAtLeast,
  isPVEVersionKnown,
  PVE_FEATURES,
} from "@/lib/pve-version";
import { useTranslation } from "react-i18next";

interface CloudInitPanelProps {
  clusterId: string;
  vmId: string;
}

/** A config value as text, "" when the key is not set. */
function stored(config: VMConfig, key: string): string {
  const value = config[key];
  return typeof value === "string" || typeof value === "number"
    ? String(value)
    : "";
}

/** The VM's NICs in order: Proxmox's tab has an IP Config line for each. */
function nicKeys(config: VMConfig): string[] {
  return Object.keys(config)
    .filter((key) => /^net\d+$/.test(key))
    .sort((a, b) => Number(a.slice(3)) - Number(b.slice(3)));
}

/** The stored keys as the tab shows them: decoded, or as stored if they do not decode. */
function decodedKeys(raw: string): string {
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

/** ciupgrade, whose default is on ($confdesc_cloudinit, src/PVE/QemuServer.pm). */
function upgradesPackages(config: VMConfig): boolean {
  const value = stored(config, "ciupgrade");
  return value === "" || pveBoolean(value);
}

/** What the tab edits, drawn from the read it opened with. */
interface CloudInitDraft {
  ciuser: string;
  /** A new password; empty keeps the stored one. */
  cipassword: string;
  removePassword: boolean;
  searchdomain: string;
  nameserver: string;
  /** Decoded, one key per line. */
  sshkeys: string;
  /** By NIC key: net1's is ipconfig1. */
  ipconfig: Record<string, string>;
  ciupgrade: boolean;
}

function draftOf(config: VMConfig): CloudInitDraft {
  return {
    ciuser: stored(config, "ciuser"),
    cipassword: "",
    removePassword: false,
    searchdomain: stored(config, "searchdomain"),
    nameserver: stored(config, "nameserver"),
    sshkeys: decodedKeys(stored(config, "sshkeys")),
    ipconfig: Object.fromEntries(
      nicKeys(config).map((nic) => [
        nic,
        stored(config, `ipconfig${nic.slice(3)}`),
      ]),
    ),
    ciupgrade: upgradesPackages(config),
  };
}

/**
 * What Save sends, as Proxmox's Cloud-Init editors do: the keys that moved,
 * an emptied one in delete (deleteEmpty), and the digest of the read the tab
 * opened with. Nothing when nothing moved.
 */
function cloudInitFields(
  config: VMConfig,
  draft: CloudInitDraft,
  offersUpgrade: boolean,
): Record<string, string> {
  const fields: Record<string, string> = {};
  const deletes: string[] = [];
  const text = (key: string, value: string, sent = value) => {
    if (value === stored(config, key)) return;
    if (sent === "") deletes.push(key);
    else fields[key] = sent;
  };
  text("ciuser", draft.ciuser);
  text("searchdomain", draft.searchdomain);
  // Joined as lxc/DNS.js joins them: cloud-init splits the list on spaces only.
  text(
    "nameserver",
    draft.nameserver,
    draft.nameserver
      .split(/[ ,;]+/)
      .filter((s) => s !== "")
      .join(" "),
  );
  for (const nic of nicKeys(config)) {
    text(`ipconfig${nic.slice(3)}`, draft.ipconfig[nic] ?? "");
  }
  if (draft.cipassword !== "") fields["cipassword"] = draft.cipassword;
  else if (draft.removePassword) deletes.push("cipassword");
  // Proxmox takes the keys urlencoded, as its own GUI sends them.
  if (draft.sshkeys !== decodedKeys(stored(config, "sshkeys"))) {
    if (draft.sshkeys === "") deletes.push("sshkeys");
    else fields["sshkeys"] = encodeURIComponent(draft.sshkeys);
  }
  // Off is written; on again is the default, so it is deleted.
  if (offersUpgrade && draft.ciupgrade !== upgradesPackages(config)) {
    if (draft.ciupgrade) deletes.push("ciupgrade");
    else fields["ciupgrade"] = "0";
  }
  if (deletes.length > 0) fields["delete"] = deletes.join(",");
  const digest = stored(config, "digest");
  if (Object.keys(fields).length > 0 && digest) fields["digest"] = digest;
  return fields;
}

export function CloudInitPanel({ clusterId, vmId }: CloudInitPanelProps) {
  const { t } = useTranslation("vms");
  const query = useVMConfig(clusterId, vmId);
  // The config is cached for minutes, so the tab reads it again as it opens:
  // that read is the one it shows and whose digest its Save sends.
  const { refetch } = query;
  useEffect(() => {
    if (clusterId && vmId) void refetch({ cancelRefetch: false });
  }, [refetch, clusterId, vmId]);
  const { opened, generation, reload } = usePinnedRead(query);
  const setConfigMutation = useSetVMConfig();
  const settle = useSaveOutcome();
  // The config route takes manage:vm; without it the fields only show.
  const readOnly = !usePermissions().hasPermission("manage", "vm");
  // A token may set ciupgrade from qemu-server 8.0.7, first released in 8.1.
  const { data: cluster } = useCluster(clusterId);
  const release = cluster?.pve_version ?? "";
  const offersUpgrade =
    !isPVEVersionKnown(release) ||
    isPVEAtLeast(release, PVE_FEATURES.CLOUDINIT_UPGRADE);

  if (opened === null) {
    if (query.isError && !query.isFetching) {
      return (
        <EmptyState
          icon={Disc}
          title={t("cloudInitPanel.readFailed")}
          description={query.error.message}
          action={
            <Button
              variant="outline"
              onClick={() => {
                void refetch();
              }}
            >
              {t("common:refresh")}
            </Button>
          }
        />
      );
    }
    return <Skeleton className="h-72 w-full max-w-3xl" />;
  }

  const hasCloudInit = Object.entries(opened).some(
    ([key, val]) =>
      typeof val === "string" &&
      val.includes("cloudinit") &&
      /^(ide|scsi|sata|virtio)\d+$/.test(key),
  );
  if (!hasCloudInit) {
    return (
      <EmptyState
        icon={Disc}
        title={t("cloudInitPanel.noCloudInitDrive")}
        description={t("cloudInitPanel.noCloudInitDriveDetected")}
      />
    );
  }

  return (
    <CloudInitForm
      key={generation}
      config={opened}
      readOnly={readOnly}
      offersUpgrade={offersUpgrade}
      saving={setConfigMutation.isPending}
      error={setConfigMutation.isError ? setConfigMutation.error.message : ""}
      saved={setConfigMutation.isSuccess}
      onReload={() => {
        setConfigMutation.reset();
        void reload();
      }}
      onSave={(fields) => {
        settle(setConfigMutation.mutateAsync({ clusterId, vmId, fields }), {
          action: t("cloudInitPanel.savingTheCloudInitSettings"),
          // On to the config as saved, whose digest the next Save sends.
          onSuccess: () => {
            void reload();
          },
          onError: () => undefined, // shown in the form from the mutation's state
        });
      }}
    />
  );
}

/** The fields, keyed by the read they start from: a reload starts them over. */
function CloudInitForm({
  config,
  readOnly,
  offersUpgrade,
  saving,
  error,
  saved,
  onReload,
  onSave,
}: {
  config: VMConfig;
  readOnly: boolean;
  offersUpgrade: boolean;
  saving: boolean;
  /** The last Save's failure, "" for none. */
  error: string;
  saved: boolean;
  onReload: () => void;
  onSave: (fields: Record<string, string>) => void;
}) {
  const { t } = useTranslation("vms");
  const [draft, setDraft] = useState(() => draftOf(config));
  const set = (change: Partial<CloudInitDraft>) => {
    setDraft((d) => ({ ...d, ...change }));
  };
  const passwordSet = stored(config, "cipassword") !== "";

  return (
    <SettingsSection
      title={t("cloudInitPanel.cloudInit")}
      description={t("cloudInitPanel.whatTheGuestIsGiven")}
      className="max-w-3xl"
    >
      <SettingRow
        label={t("cloudInitPanel.user")}
        description={t("cloudInitPanel.theAccountCloudInitSets")}
        htmlFor="ci-user"
      >
        <Input
          id="ci-user"
          disabled={readOnly}
          value={draft.ciuser}
          onChange={(e) => {
            set({ ciuser: e.target.value });
          }}
          placeholder={t("cloudInitPanel.userDefault")}
        />
      </SettingRow>
      <SettingRow
        label={t("cloudInitPanel.password")}
        description={
          draft.removePassword
            ? t("cloudInitPanel.passwordRemovedOnSave")
            : t("cloudInitPanel.proxmoxStoresOnlyAHash")
        }
        htmlFor="ci-password"
      >
        <Input
          id="ci-password"
          disabled={readOnly || draft.removePassword}
          type="password"
          value={draft.cipassword}
          onChange={(e) => {
            set({ cipassword: e.target.value });
          }}
          placeholder={
            passwordSet
              ? t("cloudInitPanel.leaveBlankToKeepCurrent")
              : t("cloudInitPanel.passwordNone")
          }
        />
        {passwordSet && !readOnly && (
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              set({ removePassword: !draft.removePassword, cipassword: "" });
            }}
          >
            {draft.removePassword
              ? t("cloudInitPanel.undo")
              : t("cloudInitPanel.removePassword")}
          </Button>
        )}
      </SettingRow>
      <SettingRow
        label={t("cloudInitPanel.dnsDomain")}
        description={t("cloudInitPanel.emptyUsesTheHostS")}
        htmlFor="ci-searchdomain"
      >
        <Input
          id="ci-searchdomain"
          disabled={readOnly}
          value={draft.searchdomain}
          onChange={(e) => {
            set({ searchdomain: e.target.value });
          }}
          placeholder={t("cloudInitPanel.useHostSettings")}
        />
      </SettingRow>
      <SettingRow
        label={t("cloudInitPanel.dnsServers")}
        description={t("cloudInitPanel.emptyUsesTheHostS")}
        htmlFor="ci-nameserver"
      >
        <Input
          id="ci-nameserver"
          disabled={readOnly}
          value={draft.nameserver}
          onChange={(e) => {
            set({ nameserver: e.target.value });
          }}
          placeholder={t("cloudInitPanel.useHostSettings")}
        />
      </SettingRow>
      <SettingRow
        label={t("cloudInitPanel.sshPublicKeys")}
        description={t("cloudInitPanel.oneKeyPerLineThey")}
        htmlFor="ci-sshkeys"
        className="sm:grid-cols-1"
      >
        <textarea
          id="ci-sshkeys"
          disabled={readOnly}
          value={draft.sshkeys}
          onChange={(e) => {
            set({ sshkeys: e.target.value });
          }}
          placeholder="ssh-rsa AAAA... user@host"
          rows={4}
          className="flex w-full rounded-md border border-input bg-transparent px-3 py-2 font-mono text-[12.5px] placeholder:text-muted-foreground focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
        />
      </SettingRow>
      {offersUpgrade && (
        <SettingRow
          label={t("cloudInitPanel.upgradePackages")}
          description={t("cloudInitPanel.upgradePackagesHint")}
          htmlFor="ci-upgrade"
        >
          <Switch
            id="ci-upgrade"
            disabled={readOnly}
            checked={draft.ciupgrade}
            onCheckedChange={(on) => {
              set({ ciupgrade: on });
            }}
          />
        </SettingRow>
      )}
      {nicKeys(config).map((nic) => (
        <SettingRow
          key={nic}
          label={t("cloudInitPanel.ipConfigNet", { net: nic })}
          description={t("cloudInitPanel.theInterfaceSAddress")}
          htmlFor={`ci-ipconfig-${nic}`}
        >
          <Input
            id={`ci-ipconfig-${nic}`}
            disabled={readOnly}
            value={draft.ipconfig[nic] ?? ""}
            onChange={(e) => {
              set({ ipconfig: { ...draft.ipconfig, [nic]: e.target.value } });
            }}
            placeholder={t("cloudInitPanel.ipDhcpOrIp192")}
            className="font-mono"
          />
        </SettingRow>
      ))}

      {!readOnly && (
        <SettingsFooter>
          {error !== "" && (
            <p className="mr-auto text-sm text-destructive">
              {error}
              {isStaleDigest(error) && (
                <>
                  {` ${t("cloudInitPanel.reloadAndSaveAgain")} `}
                  <Button
                    variant="outline"
                    size="sm"
                    className="ml-1 h-7 px-2"
                    onClick={onReload}
                  >
                    {t("cloudInitPanel.reload")}
                  </Button>
                </>
              )}
            </p>
          )}
          {saved && (
            <p className="mr-auto text-sm text-muted-foreground">
              {t("cloudInitPanel.cloudInitConfigurationSaved")}
            </p>
          )}
          <Button
            className="gap-2"
            onClick={() => {
              const fields = cloudInitFields(config, draft, offersUpgrade);
              if (Object.keys(fields).length > 0) onSave(fields);
            }}
            disabled={saving}
          >
            <Save className="h-4 w-4" />
            {saving ? t("cloudInitPanel.saving") : t("cloudInitPanel.save")}
          </Button>
        </SettingsFooter>
      )}
    </SettingsSection>
  );
}
