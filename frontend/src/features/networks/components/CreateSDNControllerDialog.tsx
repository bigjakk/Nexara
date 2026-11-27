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
import { describeError } from "@/lib/api-error";
import { PVE_FEATURES } from "@/lib/pve-version";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import {
  isStaleSDNSave,
  useCreateSDNController,
  useSDNController,
  useUpdateSDNController,
} from "../api/network-queries";
import { sdnOffers, sdnUpdateBody, type SDNValue } from "../lib/sdn-edit";
import type {
  CreateSDNControllerRequest,
  SDNController,
  UpdateSDNControllerRequest,
} from "../types/network";
import { SDNNodePicker } from "./SDNNodePicker";
import { SDNStaleNotice } from "./SDNStaleNotice";

interface CreateSDNControllerDialogProps {
  clusterId: string;
  /** The controller's row: Edit reads it afresh and fills from that read. */
  initialData?: SDNController;
  /** With initialData: show the controller without letting it change, for a
   *  role without manage:network. */
  readOnly?: boolean;
  /** The row is deleted but not applied: there is nothing left to open. */
  disabled?: boolean;
}

const CONTROLLER_TYPES = ["evpn", "bgp", "isis"] as const;

/** A controller as the form holds it, every field as typed. */
interface ControllerDraft {
  controller: string;
  type: string;
  node: string;
  asn: string;
  peers: string;
  ebgp: boolean;
  loopback: string;
  ebgpMultihop: string;
  multipath: boolean;
  routeMapIn: string;
  routeMapOut: string;
  fabric: string;
  peerGroupName: string;
  nodes: string;
  bgpMode: string;
  isisDomain: string;
  isisNet: string;
  isisIfaces: string;
}

type TextKey = {
  [K in keyof ControllerDraft]: ControllerDraft[K] extends string ? K : never;
}[keyof ControllerDraft];

const text = (n: number | undefined): string => (n ? String(n) : "");

function controllerDraft(c: SDNController | undefined): ControllerDraft {
  return {
    controller: c?.controller ?? "",
    type: c?.type ?? "evpn",
    node: c?.node ?? "",
    // Proxmox's BGP and EVPN editors start a new controller at ASN 65000.
    asn: c === undefined ? "65000" : text(c.asn),
    peers: c?.peers ?? "",
    ebgp: Boolean(c?.ebgp),
    loopback: c?.loopback ?? "",
    ebgpMultihop: text(c?.["ebgp-multihop"]),
    multipath: Boolean(c?.["bgp-multipath-as-path-relax"]),
    routeMapIn: c?.["route-map-in"] ?? "",
    routeMapOut: c?.["route-map-out"] ?? "",
    fabric: c?.fabric ?? "",
    peerGroupName: c?.["peer-group-name"] ?? "",
    nodes: c?.nodes ?? "",
    bgpMode: c?.["bgp-mode"] ?? "",
    isisDomain: c?.["isis-domain"] ?? "",
    isisNet: c?.["isis-net"] ?? "",
    isisIfaces: c?.["isis-ifaces"] ?? "",
  };
}

interface ControllerOffers {
  routeMaps: boolean;
  fabric: boolean;
  /** EVPN's bgp-mode, peer-group-name, nodes and ebgp-multihop. */
  evpnAdvanced: boolean;
}

const flag = (on: boolean): number => (on ? 1 : 0);

/** The keys a controller of the draft's type takes (pve-network
 *  Controllers/*Plugin.pm options), as the update compares and the create
 *  sends them. */
function controllerValues(
  d: ControllerDraft,
  offers: ControllerOffers,
): Record<string, SDNValue> {
  const v: Record<string, SDNValue> = {};
  const routeMaps = () => {
    if (!offers.routeMaps) return;
    v["route-map-in"] = d.routeMapIn;
    v["route-map-out"] = d.routeMapOut;
  };
  switch (d.type) {
    case "bgp":
      v["node"] = d.node;
      v["asn"] = Number(d.asn);
      v["peers"] = d.peers;
      v["ebgp"] = flag(d.ebgp);
      v["loopback"] = d.loopback;
      v["ebgp-multihop"] = Number(d.ebgpMultihop);
      v["bgp-multipath-as-path-relax"] = flag(d.multipath);
      routeMaps();
      break;
    case "evpn":
      v["asn"] = Number(d.asn);
      v["peers"] = d.peers;
      if (offers.fabric) v["fabric"] = d.fabric;
      routeMaps();
      if (offers.evpnAdvanced) {
        v["peer-group-name"] = d.peerGroupName;
        v["nodes"] = d.nodes;
        v["bgp-mode"] = d.bgpMode;
        v["ebgp-multihop"] = Number(d.ebgpMultihop);
      }
      break;
    case "isis":
      v["node"] = d.node;
      v["isis-domain"] = d.isisDomain;
      v["isis-net"] = d.isisNet;
      v["isis-ifaces"] = d.isisIfaces;
      v["loopback"] = d.loopback;
      break;
  }
  return v;
}

/** The fields Proxmox's editor of the draft's type requires, still empty. */
function controllerMissing(d: ControllerDraft): TextKey[] {
  const required: Record<string, TextKey[]> = {
    bgp: ["node", "asn", "peers"],
    evpn: ["controller", "asn"],
    isis: ["node", "isisDomain", "isisNet", "isisIfaces"],
  };
  return (required[d.type] ?? []).filter((key) => d[key] === "");
}

/** A create's body: what is set; an empty route map is never sent (pve-manager
 *  9.1.13 stopped its own editor sending one, which failed the create). */
function createBody(
  d: ControllerDraft,
  offers: ControllerOffers,
): CreateSDNControllerRequest {
  const body: Record<string, string | number> = {
    controller: d.controller,
    type: d.type,
  };
  for (const [key, value] of Object.entries(controllerValues(d, offers))) {
    if (typeof value === "string" && value !== "") body[key] = value;
    if (typeof value === "number" && value !== 0 && !Number.isNaN(value)) {
      body[key] = value;
    }
  }
  return body as unknown as CreateSDNControllerRequest;
}

export function CreateSDNControllerDialog({
  clusterId,
  initialData,
  readOnly = false,
  disabled = false,
}: CreateSDNControllerDialogProps) {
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
            aria-label={`${readOnly ? "View" : "Edit"} Controller ${initialData.controller}`}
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
            {t("sdnControllerDialog.createButton")}
          </Button>
        )}
      </DialogTrigger>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {readOnly
              ? t("sdnControllerDialog.viewTitle")
              : isEdit
                ? t("sdnControllerDialog.editTitle")
                : t("sdnControllerDialog.createTitle")}
          </DialogTitle>
        </DialogHeader>
        {isEdit ? (
          <EditController
            clusterId={clusterId}
            row={initialData}
            readOnly={readOnly}
            onClose={close}
          />
        ) : (
          <ControllerForm clusterId={clusterId} onClose={close} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function EditController({
  clusterId,
  row,
  readOnly,
  onClose,
}: {
  clusterId: string;
  /** The controller as its list row has it. */
  row: SDNController;
  readOnly: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation("networks");
  const query = useSDNController(clusterId, row.controller);
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null && query.isError && !query.isFetching && readOnly) {
    // Proxmox answers this read only with SDN.Allocate (pve-network API2
    // Controllers.pm read), which a read-only token such as PVEAuditor lacks; the
    // list it can read: show that row, which nothing here saves.
    return (
      <div className="space-y-4">
        <p role="alert" className="text-sm text-muted-foreground">
          {t("sdnEdit.readFellBack", { reason: describeError(query.error) })}
        </p>
        <ControllerForm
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
    <ControllerForm
      key={generation}
      clusterId={clusterId}
      opened={opened}
      readOnly={readOnly}
      reload={reload}
      onClose={onClose}
    />
  );
}

interface ControllerFormProps {
  clusterId: string;
  opened?: SDNController;
  readOnly?: boolean;
  reload?: () => Promise<boolean>;
  onClose: () => void;
}

/** Proxmox's controller editors (www/manager6/sdn/controllers/*Edit.js). */
function ControllerForm({
  clusterId,
  opened,
  readOnly = false,
  reload,
  onClose,
}: ControllerFormProps) {
  const { t } = useTranslation("networks");
  const creating = opened === undefined;
  const [draft, setDraft] = useState(() => controllerDraft(opened));
  const set = <K extends keyof ControllerDraft>(
    key: K,
    value: ControllerDraft[K],
  ) => {
    setDraft((d) => ({ ...d, [key]: value }));
  };
  // A BGP or IS-IS controller is named after its node, as Proxmox names it,
  // until the ID is typed over.
  const [idTyped, setIdTyped] = useState(false);
  const [stale, setStale] = useState(false);
  const [reloading, setReloading] = useState(false);
  const [error, setError] = useState("");
  const create = useCreateSDNController(clusterId);
  const update = useUpdateSDNController(clusterId);
  const settle = useSaveOutcome();
  const { data: cluster } = useCluster(clusterId);
  const version = cluster?.pve_version ?? "";
  const offers: ControllerOffers = {
    routeMaps: sdnOffers(
      version,
      PVE_FEATURES.SDN_ROUTE_MAPS,
      Boolean(opened?.["route-map-in"] || opened?.["route-map-out"]),
    ),
    fabric: sdnOffers(
      version,
      PVE_FEATURES.SDN_FABRIC,
      Boolean(opened?.fabric),
    ),
    evpnAdvanced: sdnOffers(
      version,
      PVE_FEATURES.SDN_EVPN_ADVANCED,
      Boolean(
        opened?.["bgp-mode"] ||
        opened?.["peer-group-name"] ||
        opened?.nodes ||
        opened?.["ebgp-multihop"],
      ),
    ),
  };
  const missing = controllerMissing(draft);
  const warn = (key: TextKey) =>
    !creating && missing.includes(key)
      ? t("sdnZoneDialog.requiredWarning")
      : undefined;
  const pending = create.isPending || update.isPending || reloading;
  const namedByNode = draft.type === "bgp" || draft.type === "isis";

  const pickNode = (node: string) => {
    set("node", node);
    if (creating && namedByNode && !idTyped) {
      set("controller", node === "" ? "" : `${draft.type}${node}`);
    }
  };

  const onSave = () => {
    setError("");
    const onError = (err: unknown) => {
      if (isStaleSDNSave(err)) setStale(true);
      else setError(describeError(err) || t("sdnEdit.saveFailed"));
    };
    if (opened === undefined) {
      settle(create.mutateAsync(createBody(draft, offers)), {
        action: t("sdnControllerActions.creating", {
          controller: draft.controller,
        }),
        onSuccess: onClose,
        onError,
      });
      return;
    }
    const body = sdnUpdateBody<UpdateSDNControllerRequest>(
      controllerValues(controllerDraft(opened), offers),
      controllerValues(draft, offers),
      {},
      version,
    );
    if (opened.digest) body.digest = opened.digest;
    settle(
      update.mutateAsync({ controller: opened.controller, params: body }),
      {
        action: t("sdnControllerActions.saving", {
          controller: opened.controller,
        }),
        onSuccess: onClose,
        onError,
      },
    );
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

  const id = (key: keyof ControllerDraft) => `controller-${key}`;
  const textField = (
    key: TextKey,
    label: string,
    props: { placeholder?: string; type?: string; maxLength?: number } = {},
  ) => (
    <Field label={label} htmlFor={id(key)} warning={warn(key)}>
      <Input
        id={id(key)}
        {...props}
        value={draft[key]}
        disabled={readOnly}
        onChange={(e) => {
          set(key, e.target.value);
        }}
      />
    </Field>
  );
  const nodeField = (
    <Field
      label={t("sdnControllerDialog.node")}
      htmlFor={id("node")}
      warning={warn("node")}
    >
      <SDNNodePicker
        id={id("node")}
        clusterId={clusterId}
        value={draft.node}
        required
        emptyLabel={t("sdnPicker.choose")}
        disabled={readOnly}
        onChange={pickNode}
      />
    </Field>
  );
  const routeMapFields = offers.routeMaps && (
    <>
      {textField("routeMapIn", t("sdnControllerDialog.routeMapIn"))}
      {textField("routeMapOut", t("sdnControllerDialog.routeMapOut"))}
    </>
  );

  return (
    <div className="space-y-5">
      <fieldset disabled={readOnly} className="min-w-0 space-y-5">
        <FieldGrid>
          <Field
            label={t("sdnControllerDialog.id")}
            htmlFor={id("controller")}
            warning={warn("controller")}
          >
            <Input
              id={id("controller")}
              maxLength={64}
              value={draft.controller}
              disabled={readOnly || !creating}
              onChange={(e) => {
                setIdTyped(true);
                set("controller", e.target.value);
              }}
            />
          </Field>
          <Field label={t("sdnControllerDialog.type")} htmlFor={id("type")}>
            <NativeSelect
              id={id("type")}
              value={draft.type}
              disabled={readOnly || !creating}
              data-disabled={readOnly || !creating ? "" : undefined}
              onChange={(e) => {
                const type = e.target.value;
                setDraft((d) => ({
                  ...d,
                  type,
                  // An id Nexara named after the node follows the type.
                  ...(idTyped
                    ? {}
                    : {
                        controller:
                          (type === "bgp" || type === "isis") && d.node !== ""
                            ? `${type}${d.node}`
                            : "",
                      }),
                }));
              }}
            >
              {(CONTROLLER_TYPES as readonly string[]).includes(
                draft.type,
              ) ? null : (
                <option value={draft.type}>{draft.type}</option>
              )}
              {CONTROLLER_TYPES.map((type) => (
                <option key={type} value={type}>
                  {t(`sdnControllerDialog.types.${type}`)}
                </option>
              ))}
            </NativeSelect>
          </Field>
          {namedByNode && nodeField}
          {draft.type !== "isis" && textField("asn", "ASN", { type: "number" })}
          {draft.type !== "isis" &&
            textField("peers", t("sdnControllerDialog.peers"), {
              placeholder: "192.0.2.10,192.0.2.11",
            })}
          {draft.type === "evpn" &&
            offers.fabric &&
            textField("fabric", t("sdnZoneDialog.fabric"), {
              placeholder: t("sdnZoneDialog.fabricPlaceholder"),
            })}
          {draft.type === "isis" && (
            <>
              {textField("isisDomain", t("sdnControllerDialog.isisDomain"))}
              {textField("isisNet", t("sdnControllerDialog.isisNet"), {
                placeholder: "49.0001.0000.0000.0001.00",
              })}
              {textField("isisIfaces", t("sdnControllerDialog.isisIfaces"), {
                placeholder: "eno1,eno2",
              })}
            </>
          )}
        </FieldGrid>
        {draft.type === "bgp" && (
          <CheckField
            id={id("ebgp")}
            label="EBGP"
            checked={draft.ebgp}
            disabled={readOnly}
            onCheckedChange={(on) => {
              set("ebgp", on);
            }}
          />
        )}

        <FormSection title={t("sdnZoneDialog.advanced")}>
          <FieldGrid>
            {draft.type !== "evpn" &&
              textField("loopback", t("sdnControllerDialog.loopback"))}
            {(draft.type === "bgp" ||
              (draft.type === "evpn" && offers.evpnAdvanced)) &&
              textField("ebgpMultihop", t("sdnControllerDialog.ebgpMultihop"), {
                type: "number",
              })}
            {draft.type !== "isis" && routeMapFields}
            {draft.type === "evpn" && offers.evpnAdvanced && (
              <>
                {textField(
                  "peerGroupName",
                  t("sdnControllerDialog.peerGroupName"),
                  { placeholder: "VTEP" },
                )}
                <Field
                  label={t("sdnControllerDialog.bgpMode")}
                  htmlFor={id("bgpMode")}
                >
                  <NativeSelect
                    id={id("bgpMode")}
                    value={draft.bgpMode}
                    disabled={readOnly}
                    data-disabled={readOnly ? "" : undefined}
                    onChange={(e) => {
                      set("bgpMode", e.target.value);
                    }}
                  >
                    <option value="">
                      {t("sdnControllerDialog.automatic")}
                    </option>
                    {draft.bgpMode === "auto" && (
                      <option value="auto">auto</option>
                    )}
                    <option value="external">eBGP</option>
                    <option value="internal">iBGP</option>
                  </NativeSelect>
                </Field>
                <Field
                  label={t("sdnZoneDialog.nodes")}
                  htmlFor={id("nodes")}
                  className="sm:col-span-2"
                >
                  <SDNNodePicker
                    id={id("nodes")}
                    clusterId={clusterId}
                    label={t("sdnZoneDialog.nodes")}
                    multiple
                    value={draft.nodes}
                    disabled={readOnly}
                    onChange={(nodes) => {
                      set("nodes", nodes);
                    }}
                  />
                </Field>
              </>
            )}
          </FieldGrid>
          {draft.type === "bgp" && (
            <CheckField
              id={id("multipath")}
              label="bgp-multipath-as-path-relax"
              checked={draft.multipath}
              disabled={readOnly}
              onCheckedChange={(on) => {
                set("multipath", on);
              }}
            />
          )}
        </FormSection>
      </fieldset>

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
              (creating && (draft.controller === "" || missing.length > 0))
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
