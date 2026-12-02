import { useId, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  BOND_HASH_POLICIES,
  LINUX_BOND_MODES,
  supportsBondPrimary,
  supportsHashPolicy,
} from "@/features/networks/components/interface-fields";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { useSavePBSInterface, type PBSInterface } from "./api/system-queries";
import {
  cidrWithDynamicMethod,
  draftOf,
  interfaceBody,
  type InterfaceDraft,
} from "./lib/interface-body";

/** The draft's fields that are text. */
type TextField = {
  [K in keyof InterfaceDraft]: InterfaceDraft[K] extends string ? K : never;
}[keyof InterfaceDraft];

const NONE = "__none__";

/**
 * Creates (type given, no interface) or edits (interface given) one bridge,
 * bond or VLAN, as PBS's Create and Edit windows do. Mounted for one open and
 * seeded once. Only a changed option is sent; the change is staged on the
 * server until the configuration is applied.
 */
export function PBSInterfaceDialog({
  pbsId,
  type,
  iface,
  digest,
  onClose,
}: {
  pbsId: string;
  type: string;
  iface: PBSInterface | null;
  digest: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-system");
  const version = usePBSVersion(pbsId);
  const save = useSavePBSInterface(pbsId);
  const was = iface === null ? null : draftOf(iface, type);
  const [d, setD] = useState<InterfaceDraft>(draftOf(iface, type));
  const uid = useId();
  const id = (n: string) => `${uid}-${n}`;
  const set = <K extends keyof InterfaceDraft>(k: K, v: InterfaceDraft[K]) => {
    setD((prev) => ({ ...prev, [k]: v }));
  };
  const autoOffered = pbsOffers(version, PBS_FEATURES.NETWORK_AUTO_METHOD);
  // PBS refuses auto for IPv4 (check_v4_method); only the IPv6 method has it.
  const methodsFor = (key: "method" | "method6") => [
    "dhcp",
    ...(key === "method6" && autoOffered ? ["auto"] : []),
  ];
  const body = interfaceBody(d, was);
  const nothing = iface !== null && Object.keys(body).length === 0;
  const invalid =
    (iface === null && d.name.trim() === "") ||
    (d.type === "vlan" &&
      iface === null &&
      d.vlanDevice === "" &&
      d.vlanId === "" &&
      !/\.\d+$|^vlan\d+$/.test(d.name));

  const submit = () => {
    const payload =
      iface === null
        ? { body: { ...body, iface: d.name.trim(), type: d.type } }
        : { name: iface.name, body: { ...body, digest } };
    save.mutate(payload, { onSuccess: onClose });
  };

  const text = (
    key: TextField,
    label: string,
    placeholder?: string,
    disabled = false,
  ) => (
    <div className="space-y-1.5">
      <Label htmlFor={id(key)}>{label}</Label>
      <Input
        id={id(key)}
        value={d[key]}
        placeholder={placeholder}
        disabled={disabled || save.isPending}
        onChange={(e) => {
          set(key, e.target.value);
        }}
      />
    </div>
  );
  const method = (key: "method" | "method6", label: string) => (
    <div className="space-y-1.5">
      <Label htmlFor={id(key)}>{label}</Label>
      <Select
        value={d[key] === "" ? NONE : d[key]}
        onValueChange={(v) => {
          set(key, v === NONE ? "" : v);
        }}
      >
        <SelectTrigger id={id(key)}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={NONE}>{t("iface.methodStatic")}</SelectItem>
          {methodsFor(key).map((m) => (
            <SelectItem key={m} value={m}>
              {m}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  );

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !save.isPending) onClose();
      }}
    >
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {iface === null
              ? t("iface.createTitle", { type: t(`iface.types.${d.type}`) })
              : t("iface.editTitle", { name: iface.name })}
          </DialogTitle>
        </DialogHeader>
        <div className="grid gap-4 sm:grid-cols-2">
          {text("name", t("iface.name"), undefined, iface !== null)}
          <div className="flex items-end gap-2 pb-1.5">
            <Switch
              id={id("autostart")}
              checked={d.autostart}
              onCheckedChange={(v) => {
                set("autostart", v);
              }}
            />
            <Label htmlFor={id("autostart")}>{t("iface.autostart")}</Label>
          </div>
          {text("cidr", t("iface.cidr"), "192.0.2.10/24")}
          {text("gateway", t("iface.gateway"))}
          {text("cidr6", t("iface.cidr6"))}
          {text("gateway6", t("iface.gateway6"))}
          {method("method", t("iface.method"))}
          {method("method6", t("iface.method6"))}
          {d.type === "bridge" && (
            <>
              {text("bridgePorts", t("iface.ports"))}
              <div className="flex items-end gap-2 pb-1.5">
                <Switch
                  id={id("vlanAware")}
                  checked={d.vlanAware}
                  onCheckedChange={(v) => {
                    set("vlanAware", v);
                  }}
                />
                <Label htmlFor={id("vlanAware")}>{t("iface.vlanAware")}</Label>
              </div>
            </>
          )}
          {d.type === "bond" && (
            <>
              {text("slaves", t("iface.slaves"))}
              <div className="space-y-1.5">
                <Label htmlFor={id("bondMode")}>{t("iface.mode")}</Label>
                <Select
                  value={d.bondMode}
                  onValueChange={(v) => {
                    set("bondMode", v);
                  }}
                >
                  <SelectTrigger id={id("bondMode")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {LINUX_BOND_MODES.map((m) => (
                      <SelectItem key={m} value={m}>
                        {m}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              {supportsHashPolicy(d.bondMode) && (
                <div className="space-y-1.5">
                  <Label htmlFor={id("hashPolicy")}>
                    {t("iface.hashPolicy")}
                  </Label>
                  <Select
                    value={d.hashPolicy === "" ? NONE : d.hashPolicy}
                    onValueChange={(v) => {
                      set("hashPolicy", v === NONE ? "" : v);
                    }}
                  >
                    <SelectTrigger id={id("hashPolicy")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={NONE}>
                        {t("iface.hashDefault")}
                      </SelectItem>
                      {BOND_HASH_POLICIES.map((m) => (
                        <SelectItem key={m} value={m}>
                          {m}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              )}
              {supportsBondPrimary(d.bondMode) &&
                text("primary", t("iface.primary"))}
            </>
          )}
          {d.type === "vlan" && (
            <>
              {text("vlanDevice", t("iface.vlanDevice"))}
              {text("vlanId", t("iface.vlanId"))}
            </>
          )}
          {text("mtu", t("iface.mtu"), "1500")}
          {text("comments", t("iface.comment"))}
        </div>
        {cidrWithDynamicMethod(d) && (
          <p className="text-sm text-amber-700 dark:text-amber-400">
            {t("iface.cidrWithDynamic")}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={save.isPending}>
            {t("iface.cancel")}
          </Button>
          <Button
            onClick={submit}
            disabled={invalid || nothing || save.isPending}
          >
            {save.isPending ? t("iface.saving") : t("iface.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
