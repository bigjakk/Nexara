import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Eye, Pencil, Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import {
  CheckField,
  Field,
  FieldGrid,
  FormSection,
  NativeSelect,
} from "@/components/page/Field";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  everyNodeAtLeast,
  isPVEVersionKnown,
  PVE_FEATURES,
  PVE_NODE_FEATURES,
  releaseMayHave,
} from "@/lib/pve-version";
import {
  useCluster,
  useClusterNodes,
} from "@/features/clusters/api/cluster-queries";
import {
  isStaleSDNSave,
  useCreateSDNZone,
  useSDNControllers,
  useSDNDNSPlugins,
  useSDNIPAMs,
  useSDNZone,
  useUpdateSDNZone,
} from "../api/network-queries";
import { sdnOffers, sdnUpdateBody, type SDNValue } from "../lib/sdn-edit";
import type {
  CreateSDNZoneRequest,
  SDNZone,
  UpdateSDNZoneRequest,
} from "../types/network";
import { SDNNodePicker, SDNPicker } from "./SDNNodePicker";
import { SDNStaleNotice } from "./SDNStaleNotice";
import { SDNStaticRouteDialog } from "./SDNStaticRouteDialog";
import { parseRoute, printRoute } from "../lib/sdn-routes";

interface CreateSDNZoneDialogProps {
  clusterId: string;
  /** The zone's row: Edit reads the zone afresh and fills from that read. */
  initialData?: SDNZone;
  /** With initialData: show the zone without letting it change, for a role
   *  without manage:network. */
  readOnly?: boolean;
  /** The row is deleted but not applied: there is nothing left to open. */
  disabled?: boolean;
}

const ZONE_TYPES = ["simple", "vlan", "qinq", "vxlan", "evpn"] as const;

/** A zone as the form holds it, every field as typed. */
interface ZoneDraft {
  zone: string;
  type: string;
  mtu: string;
  nodes: string;
  ipam: string;
  dns: string;
  reversedns: string;
  dnszone: string;
  dhcp: boolean;
  bridge: string;
  tag: string;
  vlanProtocol: string;
  peers: string;
  fabric: string;
  controller: string;
  vrfVxlan: string;
  mac: string;
  exitnodes: string;
  exitnodesPrimary: string;
  exitnodesLocalRouting: boolean;
  advertiseSubnets: boolean;
  disableArp: boolean;
  rtImport: string;
  secondaryControllers: string;
  dedicatedVrf: boolean;
  /** Static routes, one property string each. */
  routes: string[];
}

/** The draft's text fields and its ticks. */
type TextKey = {
  [K in keyof ZoneDraft]: ZoneDraft[K] extends string ? K : never;
}[keyof ZoneDraft];
type FlagKey = {
  [K in keyof ZoneDraft]: ZoneDraft[K] extends boolean ? K : never;
}[keyof ZoneDraft];

const text = (n: number | undefined): string => (n ? String(n) : "");

/** The names a list read offers a picker; undefined when it failed. */
function namesOf<T>(
  q: { isError: boolean; data: T[] | undefined },
  pick: (x: T) => string,
): string[] | undefined {
  return q.isError ? undefined : (q.data ?? []).map(pick);
}

function zoneDraft(z: SDNZone | undefined): ZoneDraft {
  return {
    zone: z?.zone ?? "",
    type: z?.type ?? "simple",
    mtu: text(z?.mtu),
    nodes: z?.nodes ?? "",
    // Proxmox's editor presets the built-in IPAM on a new zone (zones/Base.js).
    ipam: z === undefined ? "pve" : (z.ipam ?? ""),
    dns: z?.dns ?? "",
    reversedns: z?.reversedns ?? "",
    dnszone: z?.dnszone ?? "",
    dhcp: Boolean(z?.dhcp),
    bridge: z?.bridge ?? "",
    tag: text(z?.tag),
    vlanProtocol: z?.["vlan-protocol"] ?? "802.1q",
    peers: z?.peers ?? "",
    fabric: z?.fabric ?? "",
    controller: z?.controller ?? "",
    vrfVxlan: text(z?.["vrf-vxlan"]),
    mac: z?.mac ?? "",
    exitnodes: z?.exitnodes ?? "",
    exitnodesPrimary: z?.["exitnodes-primary"] ?? "",
    exitnodesLocalRouting: Boolean(z?.["exitnodes-local-routing"]),
    advertiseSubnets: Boolean(z?.["advertise-subnets"]),
    disableArp: Boolean(z?.["disable-arp-nd-suppression"]),
    rtImport: z?.["rt-import"] ?? "",
    secondaryControllers: (z?.["secondary-controllers"] ?? []).join(","),
    dedicatedVrf: Boolean(z?.["dedicated-vrf"]),
    routes: z?.route ?? [],
  };
}

/** The settings a field set offers beyond its type's: by version or value. */
interface ZoneOffers {
  dhcp: boolean;
  fabric: boolean;
  secondaryControllers: boolean;
  /** The dedicated VRF and its static routes: every node must have them. */
  vrf: boolean;
}

const flag = (on: boolean): number => (on ? 1 : 0);
const list = (s: string): string[] =>
  s
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean);

/** The keys a zone of the draft's type takes (pve-network Zones/*Plugin.pm
 *  options), as the update compares and the create sends them. */
function zoneValues(
  d: ZoneDraft,
  offers: ZoneOffers,
): Record<string, SDNValue> {
  const v: Record<string, SDNValue> = {
    mtu: Number(d.mtu),
    nodes: d.nodes,
    ipam: d.ipam,
    dns: d.dns,
    reversedns: d.reversedns,
    dnszone: d.dnszone,
  };
  switch (d.type) {
    case "simple":
      if (offers.dhcp) v["dhcp"] = d.dhcp ? "dnsmasq" : "";
      if (offers.vrf) {
        v["dedicated-vrf"] = flag(d.dedicatedVrf);
        v["route"] = d.routes;
      }
      break;
    case "vlan":
      v["bridge"] = d.bridge;
      break;
    case "qinq":
      v["bridge"] = d.bridge;
      v["tag"] = Number(d.tag);
      v["vlan-protocol"] = d.vlanProtocol;
      break;
    case "vxlan":
      v["peers"] = d.peers;
      if (offers.fabric) v["fabric"] = d.fabric;
      break;
    case "evpn":
      v["controller"] = d.controller;
      v["vrf-vxlan"] = Number(d.vrfVxlan);
      v["mac"] = d.mac;
      v["exitnodes"] = d.exitnodes;
      v["exitnodes-primary"] = d.exitnodesPrimary;
      v["exitnodes-local-routing"] = flag(d.exitnodesLocalRouting);
      v["advertise-subnets"] = flag(d.advertiseSubnets);
      v["disable-arp-nd-suppression"] = flag(d.disableArp);
      v["rt-import"] = d.rtImport;
      if (offers.secondaryControllers) {
        v["secondary-controllers"] = list(d.secondaryControllers);
      }
      break;
  }
  return v;
}

/** The fields Proxmox's editor of the draft's type requires, still empty. */
function zoneMissing(d: ZoneDraft, creating: boolean): (keyof ZoneDraft)[] {
  const missing: (keyof ZoneDraft)[] = [];
  // An edit keeps the zone's own IPAM, none included: Proxmox refuses to change
  // it once the zone has a subnet, so an edit never presets or demands one.
  if (creating && !d.ipam) missing.push("ipam");
  if ((d.type === "vlan" || d.type === "qinq") && !d.bridge) {
    missing.push("bridge");
  }
  if (d.type === "qinq" && !d.tag) missing.push("tag");
  if (d.type === "evpn" && !d.controller) missing.push("controller");
  if (d.type === "evpn" && !d.vrfVxlan) missing.push("vrfVxlan");
  return missing;
}

/**
 * Proxmox skips the existence check for the built-in pve IPAM (pve-network
 * Zones.pm api_validate_property_references), so "could not find ipam plugin
 * pve" can only mean the token lacks SDN.Use on /sdn/ipams/pve.
 */
const lacksPVEIPAMUse = (err: unknown): boolean =>
  err instanceof ApiClientError &&
  err.status === 400 &&
  /could not find ipam plugin pve\b/.test(err.message);

/** A create's body: what is set, every key of the type. */
function createBody(d: ZoneDraft, offers: ZoneOffers): CreateSDNZoneRequest {
  const body: Record<string, string | number | string[]> = {
    zone: d.zone,
    type: d.type,
  };
  for (const [key, value] of Object.entries(zoneValues(d, offers))) {
    if (value === undefined || value === "" || value === 0) continue;
    if (typeof value === "object") {
      if (value.length > 0) body[key] = [...value];
    } else if (!Number.isNaN(value)) {
      body[key] = value;
    }
  }
  return body as unknown as CreateSDNZoneRequest;
}

export function CreateSDNZoneDialog({
  clusterId,
  initialData,
  readOnly = false,
  disabled = false,
}: CreateSDNZoneDialogProps) {
  const { t } = useTranslation("networks");
  const [open, setOpen] = useState(false);
  const isEdit = initialData !== undefined;
  const close = () => {
    setOpen(false);
  };
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        {isEdit ? (
          <Button
            aria-label={`${readOnly ? "View" : "Edit"} Zone ${initialData.zone}`}
            variant="ghost"
            size="icon"
            className="h-8 w-8 text-muted-foreground"
            disabled={disabled}
          >
            {readOnly ? (
              <Eye className="h-4 w-4" />
            ) : (
              <Pencil className="h-4 w-4" />
            )}
          </Button>
        ) : (
          <Button size="sm">
            <Plus className="h-4 w-4" />
            {t("sdnZoneDialog.createButton")}
          </Button>
        )}
      </DialogTrigger>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {readOnly
              ? t("sdnZoneDialog.viewTitle")
              : isEdit
                ? t("sdnZoneDialog.editTitle")
                : t("sdnZoneDialog.createTitle")}
          </DialogTitle>
        </DialogHeader>
        {isEdit ? (
          <EditZone
            clusterId={clusterId}
            row={initialData}
            readOnly={readOnly}
            onClose={close}
          />
        ) : (
          <ZoneForm clusterId={clusterId} onClose={close} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function EditZone({
  clusterId,
  row,
  readOnly,
  onClose,
}: {
  clusterId: string;
  /** The zone as its list row has it. */
  row: SDNZone;
  readOnly: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation("networks");
  const query = useSDNZone(clusterId, row.zone);
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null && query.isError && !query.isFetching && readOnly) {
    // Proxmox answers this read only with SDN.Allocate (pve-network API2
    // Zones.pm read), which a read-only token such as PVEAuditor lacks; the
    // list it can read: show that row, which nothing here saves.
    return (
      <div className="space-y-4">
        <p role="alert" className="text-sm text-muted-foreground">
          {t("sdnEdit.readFellBack", { reason: describeError(query.error) })}
        </p>
        <ZoneForm
          clusterId={clusterId}
          opened={row}
          readOnly
          onClose={onClose}
        />
      </div>
    );
  }
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <>
        <p className="text-sm text-destructive">
          {t("sdnEdit.readFailed")} {describeError(query.error)}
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
      <Skeleton className="h-48" />
    );
  }
  return (
    <ZoneForm
      key={generation}
      clusterId={clusterId}
      opened={opened}
      readOnly={readOnly}
      reload={reload}
      onClose={onClose}
    />
  );
}

interface ZoneFormProps {
  clusterId: string;
  /** The zone as the edit read it; undefined for a new zone. */
  opened?: SDNZone;
  readOnly?: boolean;
  reload?: () => Promise<boolean>;
  onClose: () => void;
}

/** Proxmox's zone editors (www/manager6/sdn/zones/*Edit.js), one per type. */
function ZoneForm({
  clusterId,
  opened,
  readOnly = false,
  reload,
  onClose,
}: ZoneFormProps) {
  const { t } = useTranslation("networks");
  const creating = opened === undefined;
  const [draft, setDraft] = useState(() => zoneDraft(opened));
  const patch = (next: Partial<ZoneDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };
  const set = <K extends keyof ZoneDraft>(key: K, value: ZoneDraft[K]) => {
    setDraft((d) => ({ ...d, [key]: value }));
  };
  const [stale, setStale] = useState(false);
  const [reloading, setReloading] = useState(false);
  const [error, setError] = useState("");
  const create = useCreateSDNZone(clusterId);
  const update = useUpdateSDNZone(clusterId);
  const settle = useSaveOutcome();
  const { data: cluster } = useCluster(clusterId);
  const version = cluster?.pve_version ?? "";
  const ipams = useSDNIPAMs(clusterId);
  const dnsPlugins = useSDNDNSPlugins(clusterId);
  const controllers = useSDNControllers(draft.type === "evpn" ? clusterId : "");
  const ipamNames = namesOf(ipams, (i) => i.ipam);
  const dnsNames = namesOf(dnsPlugins, (d) => d.dns);
  const controllerNames = namesOf(controllers, (c) => c.controller);

  const nodes = useClusterNodes(clusterId);
  const offers: ZoneOffers = {
    vrf:
      nodes.isSuccess &&
      nodes.data.length > 0 &&
      (!isPVEVersionKnown(version) ||
        releaseMayHave(version, PVE_NODE_FEATURES.SDN_ZONE_VRF)) &&
      everyNodeAtLeast(
        nodes.data.map((n) => n.pve_version),
        PVE_NODE_FEATURES.SDN_ZONE_VRF,
      ),
    dhcp: sdnOffers(version, PVE_FEATURES.SDN_ZONE_DHCP, Boolean(opened?.dhcp)),
    fabric: sdnOffers(
      version,
      PVE_FEATURES.SDN_FABRIC,
      Boolean(opened?.fabric),
    ),
    secondaryControllers: sdnOffers(
      version,
      PVE_FEATURES.SDN_EVPN_ADVANCED,
      (opened?.["secondary-controllers"]?.length ?? 0) > 0,
    ),
  };
  const missing = zoneMissing(draft, creating);
  // Required on create, as Proxmox's editor has it; an edit only warns.
  const required = (field: keyof ZoneDraft) =>
    !creating && missing.includes(field)
      ? t("sdnZoneDialog.requiredWarning")
      : undefined;
  const pending = create.isPending || update.isPending || reloading;

  const onSave = () => {
    setError("");
    const onError = (err: unknown) => {
      if (isStaleSDNSave(err)) {
        setStale(true);
        return;
      }
      const said = describeError(err) || t("sdnEdit.saveFailed");
      setError(
        lacksPVEIPAMUse(err)
          ? `${said} ${t("sdnZoneDialog.ipamUseHint")}`
          : said,
      );
    };
    if (opened === undefined) {
      settle(create.mutateAsync(createBody(draft, offers)), {
        action: t("sdnZoneActions.creating", { zone: draft.zone }),
        onSuccess: onClose,
        onError,
      });
      return;
    }
    const body = sdnUpdateBody<UpdateSDNZoneRequest>(
      zoneValues(zoneDraft(opened), offers),
      zoneValues(draft, offers),
      {},
      version,
    );
    if (opened.digest) body.digest = opened.digest;
    settle(update.mutateAsync({ zone: opened.zone, params: body }), {
      action: t("sdnZoneActions.saving", { zone: opened.zone }),
      onSuccess: onClose,
      onError,
    });
  };

  const onReload = () => {
    if (reload === undefined) return;
    setError("");
    setReloading(true);
    void reload().then((ok) => {
      setReloading(false);
      if (ok) setStale(false);
      else setError(t("sdnEdit.readFailed"));
    });
  };

  const field = (id: keyof ZoneDraft) => `zone-${id}`;
  const textField = (
    id: TextKey,
    label: string,
    props: { placeholder?: string; type?: string; maxLength?: number } = {},
  ) => (
    <Field label={label} htmlFor={field(id)} warning={required(id)}>
      <Input
        id={field(id)}
        {...props}
        value={draft[id]}
        disabled={readOnly || (id === "zone" && !creating)}
        onChange={(e) => {
          set(id, e.target.value);
        }}
      />
    </Field>
  );
  const check = (id: FlagKey, label: string) => (
    <CheckField
      id={field(id)}
      label={label}
      checked={draft[id]}
      disabled={readOnly}
      onCheckedChange={(on) => {
        set(id, on);
      }}
    />
  );
  const routes = opened?.route ?? [];
  const [routeEdit, setRouteEdit] = useState<{
    index: number | null;
  } | null>(null);

  return (
    <div className="space-y-5">
      <fieldset disabled={readOnly} className="min-w-0 space-y-5">
        <FieldGrid>
          {textField("zone", t("sdnZoneDialog.id"), { maxLength: 8 })}
          <Field label={t("sdnZoneDialog.type")} htmlFor={field("type")}>
            <NativeSelect
              id={field("type")}
              value={draft.type}
              disabled={!creating || readOnly}
              data-disabled={!creating || readOnly ? "" : undefined}
              onChange={(e) => {
                patch({ type: e.target.value });
              }}
            >
              {(ZONE_TYPES as readonly string[]).includes(draft.type) ? null : (
                <option value={draft.type}>{draft.type}</option>
              )}
              {ZONE_TYPES.map((type) => (
                <option key={type} value={type}>
                  {t(`sdnZoneDialog.types.${type}`)}
                </option>
              ))}
            </NativeSelect>
          </Field>

          {(draft.type === "vlan" || draft.type === "qinq") &&
            textField("bridge", t("sdnZoneDialog.bridge"), {
              placeholder: "vmbr0",
              maxLength: 15,
            })}
          {draft.type === "qinq" && (
            <>
              {textField("tag", t("sdnZoneDialog.serviceVlan"), {
                type: "number",
              })}
              <Field
                label={t("sdnZoneDialog.serviceVlanProtocol")}
                htmlFor={field("vlanProtocol")}
              >
                <NativeSelect
                  id={field("vlanProtocol")}
                  value={draft.vlanProtocol}
                  disabled={readOnly}
                  data-disabled={readOnly ? "" : undefined}
                  onChange={(e) => {
                    patch({ vlanProtocol: e.target.value });
                  }}
                >
                  <option value="802.1q">802.1q</option>
                  <option value="802.1ad">802.1ad</option>
                </NativeSelect>
              </Field>
            </>
          )}
          {draft.type === "vxlan" && (
            <>
              {textField("peers", t("sdnZoneDialog.peers"), {
                placeholder: "192.0.2.10,192.0.2.11",
              })}
              {offers.fabric &&
                textField("fabric", t("sdnZoneDialog.fabric"), {
                  placeholder: t("sdnZoneDialog.fabricPlaceholder"),
                })}
            </>
          )}
          {draft.type === "evpn" && (
            <>
              <Field
                label={t("sdnZoneDialog.primaryController")}
                htmlFor={field("controller")}
                warning={required("controller")}
              >
                <SDNPicker
                  id={field("controller")}
                  options={controllerNames}
                  value={draft.controller}
                  required
                  emptyLabel={t("sdnPicker.choose")}
                  disabled={readOnly}
                  onChange={(controller) => {
                    patch({ controller });
                  }}
                />
              </Field>
              {textField("vrfVxlan", t("sdnZoneDialog.vrfVxlan"), {
                type: "number",
              })}
              {textField("mac", t("sdnZoneDialog.mac"), {
                placeholder: t("sdnZoneDialog.auto"),
              })}
              {textField("rtImport", t("sdnZoneDialog.rtImport"), {
                placeholder: "65000:100",
              })}
              <Field
                label={t("sdnZoneDialog.exitNodes")}
                htmlFor={field("exitnodes")}
                className="sm:col-span-2"
              >
                <SDNNodePicker
                  id={field("exitnodes")}
                  clusterId={clusterId}
                  label={t("sdnZoneDialog.exitNodes")}
                  multiple
                  emptyLabel={t("sdnPicker.none")}
                  value={draft.exitnodes}
                  disabled={readOnly}
                  onChange={(exitnodes) => {
                    patch({ exitnodes });
                  }}
                />
              </Field>
              <Field
                label={t("sdnZoneDialog.primaryExitNode")}
                htmlFor={field("exitnodesPrimary")}
              >
                <SDNNodePicker
                  id={field("exitnodesPrimary")}
                  clusterId={clusterId}
                  value={draft.exitnodesPrimary}
                  disabled={readOnly}
                  onChange={(exitnodesPrimary) => {
                    patch({ exitnodesPrimary });
                  }}
                />
              </Field>
            </>
          )}

          {textField("mtu", t("sdnZoneDialog.mtu"), {
            type: "number",
            placeholder: t("sdnZoneDialog.auto"),
          })}
          <Field
            label={t("sdnZoneDialog.ipam")}
            htmlFor={field("ipam")}
            warning={required("ipam")}
          >
            <SDNPicker
              id={field("ipam")}
              options={ipamNames}
              value={draft.ipam}
              required={creating}
              emptyLabel={t("sdnPicker.choose")}
              disabled={readOnly}
              onChange={(ipam) => {
                patch({ ipam });
              }}
            />
          </Field>
          <Field
            label={t("sdnZoneDialog.nodes")}
            htmlFor={field("nodes")}
            className="sm:col-span-2"
          >
            <SDNNodePicker
              id={field("nodes")}
              clusterId={clusterId}
              label={t("sdnZoneDialog.nodes")}
              multiple
              value={draft.nodes}
              disabled={readOnly}
              onChange={(nodes) => {
                patch({ nodes });
              }}
            />
          </Field>
        </FieldGrid>

        {draft.type === "evpn" && (
          <div className="space-y-3">
            {check(
              "exitnodesLocalRouting",
              t("sdnZoneDialog.exitLocalRouting"),
            )}
            {check("advertiseSubnets", t("sdnZoneDialog.advertiseSubnets"))}
            {check("disableArp", t("sdnZoneDialog.disableArp"))}
          </div>
        )}

        <FormSection title={t("sdnZoneDialog.advanced")}>
          <FieldGrid>
            <Field label={t("sdnZoneDialog.dns")} htmlFor={field("dns")}>
              <SDNPicker
                id={field("dns")}
                options={dnsNames}
                value={draft.dns}
                emptyLabel={t("sdnPicker.none")}
                disabled={readOnly}
                onChange={(dns) => {
                  patch({ dns });
                }}
              />
            </Field>
            <Field
              label={t("sdnZoneDialog.reverseDns")}
              htmlFor={field("reversedns")}
            >
              <SDNPicker
                id={field("reversedns")}
                options={dnsNames}
                value={draft.reversedns}
                emptyLabel={t("sdnPicker.none")}
                disabled={readOnly}
                onChange={(reversedns) => {
                  patch({ reversedns });
                }}
              />
            </Field>
            {textField("dnszone", t("sdnZoneDialog.dnsZone"), {
              placeholder: "example.com",
            })}
            {draft.type === "evpn" && offers.secondaryControllers && (
              <Field
                label={t("sdnZoneDialog.additionalControllers")}
                htmlFor={field("secondaryControllers")}
                className="sm:col-span-2"
              >
                <SDNPicker
                  id={field("secondaryControllers")}
                  label={t("sdnZoneDialog.additionalControllers")}
                  options={controllerNames?.filter(
                    (c) => c !== draft.controller,
                  )}
                  multiple
                  value={draft.secondaryControllers}
                  emptyLabel={t("sdnPicker.none")}
                  disabled={readOnly}
                  onChange={(secondaryControllers) => {
                    patch({ secondaryControllers });
                  }}
                />
              </Field>
            )}
          </FieldGrid>
          {draft.type === "simple" &&
            offers.dhcp &&
            check("dhcp", t("sdnZoneDialog.dhcp"))}
          {draft.type === "simple" && offers.vrf && (
            <>
              {check("dedicatedVrf", t("sdnZoneDialog.dedicatedVrf"))}
              <Field
                label={t("sdnZoneDialog.staticRoutes")}
                hint={
                  draft.dedicatedVrf
                    ? t("sdnZoneDialog.routesNeedModify")
                    : t("sdnZoneDialog.routesNeedVrf")
                }
              >
                <div className="space-y-2">
                  {draft.routes.length === 0 ? (
                    <p className="text-[12.5px] text-muted-foreground">
                      {t("sdnRoutes.none")}
                    </p>
                  ) : (
                    <ul className="space-y-1 text-sm">
                      {draft.routes.map((raw, i) => (
                        <li
                          key={`${raw}-${String(i)}`}
                          className="flex items-center gap-2"
                        >
                          <code className="min-w-0 flex-1 break-all text-[12.5px]">
                            {raw}
                          </code>
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={readOnly}
                            onClick={() => {
                              setRouteEdit({ index: i });
                            }}
                          >
                            {t("sdnRoutes.edit")}
                          </Button>
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={readOnly}
                            onClick={() => {
                              patch({
                                routes: draft.routes.filter((_, j) => j !== i),
                              });
                            }}
                          >
                            {t("sdnRoutes.remove")}
                          </Button>
                        </li>
                      ))}
                    </ul>
                  )}
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={readOnly || !draft.dedicatedVrf}
                    onClick={() => {
                      setRouteEdit({ index: null });
                    }}
                  >
                    {t("sdnRoutes.add")}
                  </Button>
                </div>
              </Field>
            </>
          )}
          {!offers.vrf &&
            (Boolean(opened?.["dedicated-vrf"]) || routes.length > 0) && (
              <p className="text-[12.5px] text-muted-foreground">
                {t("sdnZoneDialog.vrfReadOnly", {
                  vrf: opened?.["dedicated-vrf"]
                    ? t("common:yes")
                    : t("common:no"),
                  routes: routes.length > 0 ? routes.join("; ") : "-",
                })}
              </p>
            )}
        </FormSection>
      </fieldset>

      {routeEdit && (
        <SDNStaticRouteDialog
          route={
            routeEdit.index === null
              ? null
              : parseRoute(draft.routes[routeEdit.index] ?? "")
          }
          onClose={() => {
            setRouteEdit(null);
          }}
          onSave={(route) => {
            const at = routeEdit.index;
            patch({
              routes:
                at === null
                  ? [...draft.routes, printRoute(route)]
                  : draft.routes.map((raw, j) =>
                      j === at ? printRoute(route, raw) : raw,
                    ),
            });
            setRouteEdit(null);
          }}
        />
      )}

      <SDNStaleNotice stale={stale} pending={pending} onReload={onReload} />
      {error && <p className="text-sm text-destructive">{error}</p>}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {readOnly ? t("common:close") : t("common:cancel")}
        </Button>
        {!readOnly && (
          <Button
            disabled={
              pending ||
              stale ||
              (creating && (draft.zone === "" || missing.length > 0))
            }
            onClick={onSave}
          >
            {creating ? t("common:create") : t("common:save")}
          </Button>
        )}
      </DialogFooter>
    </div>
  );
}
