import { useMemo, useState } from "react";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  QueryFailureNote,
  QueryStateNotice,
} from "@/components/QueryStateNotice";
import {
  useCreateNetworkInterface,
  useUpdateNetworkInterface,
  useNodeNetworkInterface,
  useNodeNetworkInterfaces,
  useSDNZones,
} from "../api/network-queries";
import { usePermissions } from "@/hooks/usePermissions";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import type {
  CreateNetworkInterfaceRequest,
  NetworkInterface,
  NetworkInterfaceConfig,
  NetworkInterfaceOptions,
  UpdateNetworkInterfaceRequest,
} from "../types/network";
import {
  BOND_HASH_POLICIES,
  bondModesFor,
  CREATABLE_INTERFACE_TYPES,
  clearedSettings,
  defaultBondMode,
  fieldsForType,
  forwardAfterVRFChange,
  forwardChoiceOf,
  interfaceTypeLabel,
  isValidVRF,
  nodeOffersVRF,
  supportsBondPrimary,
  supportsHashPolicy,
  VRF_MAX_LENGTH,
  vrfChoices,
  type ForwardChoice,
  type ForwardSuggestion,
} from "./interface-fields";
import { useTranslation } from "react-i18next";

/** Every control is a string while it's being typed; numbers are parsed on
 *  submit so a half-typed MTU doesn't collapse to 0. */
type FormKey = keyof NetworkInterfaceOptions;
type FormState = Partial<Record<FormKey, string>>;

interface InterfaceFormDialogProps {
  clusterId: string;
  nodeName: string;
  /** The node's pve-manager version: VRF and IPv4 forwarding need 9.2.34. */
  nodeVersion: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The interface to edit. Omit to create a new one. */
  existing?: NetworkInterface;
  /** With existing: show the interface without letting it change, for a role
   *  without manage:network. */
  readOnly?: boolean;
}

/** The form mounts with the dialog's content, so each opening starts from the
 *  interface's read (or the create defaults) and a cancelled edit never leaks
 *  into the next one. */
export function InterfaceFormDialog({
  clusterId,
  nodeName,
  nodeVersion,
  open,
  onOpenChange,
  existing,
  readOnly = false,
}: InterfaceFormDialogProps) {
  const close = () => {
    onOpenChange(false);
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-3xl">
        {existing ? (
          <EditInterface
            clusterId={clusterId}
            nodeName={nodeName}
            nodeVersion={nodeVersion}
            existing={existing}
            readOnly={readOnly}
            onClose={close}
          />
        ) : (
          <InterfaceForm
            clusterId={clusterId}
            nodeName={nodeName}
            nodeVersion={nodeVersion}
            readOnly={false}
            onClose={close}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function editTitle(type: string, iface: string, readOnly: boolean): string {
  return `${readOnly ? "View" : "Edit"} ${interfaceTypeLabel(type)}: ${iface}`;
}

/** An edit opens from the interface's own read, as Proxmox's editor loads it:
 *  fresh, pinned once it lands, and with vrf-readonly, which the list lacks. */
function EditInterface({
  clusterId,
  nodeName,
  nodeVersion,
  existing,
  readOnly,
  onClose,
}: {
  clusterId: string;
  nodeName: string;
  nodeVersion: string;
  existing: NetworkInterface;
  readOnly: boolean;
  onClose: () => void;
}) {
  const query = useNodeNetworkInterface(clusterId, nodeName, existing.iface);
  const { opened } = usePinnedRead(query);
  if (opened !== null) {
    return (
      <InterfaceForm
        clusterId={clusterId}
        nodeName={nodeName}
        nodeVersion={nodeVersion}
        opened={opened}
        readOnly={readOnly}
        onClose={onClose}
      />
    );
  }
  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {editTitle(existing.type, existing.iface, readOnly)}
        </DialogTitle>
      </DialogHeader>
      {query.isError && !query.isFetching ? (
        <QueryStateNotice
          query={query}
          subject={`the settings of ${existing.iface}`}
          empty={null}
        />
      ) : (
        <Skeleton className="h-40 w-full" />
      )}
      <div className="flex justify-end">
        <Button variant="outline" onClick={onClose}>
          {readOnly ? "Close" : "Cancel"}
        </Button>
      </div>
    </>
  );
}

interface InterfaceFormProps {
  clusterId: string;
  nodeName: string;
  nodeVersion: string;
  /** The interface's own read; left out, the form creates one. */
  opened?: NetworkInterfaceConfig;
  readOnly: boolean;
  onClose: () => void;
}

function InterfaceForm({
  clusterId,
  nodeName,
  nodeVersion,
  opened,
  readOnly,
  onClose,
}: InterfaceFormProps) {
  const { t } = useTranslation("networks");
  const isEdit = opened !== undefined;
  const openedVRF = opened?.vrf ?? "";

  const [iface, setIface] = useState(opened?.iface ?? "");
  const [type, setType] = useState(opened?.type ?? "bridge");
  // "bridge" has no bond mode; changeType seeds one when the type changes.
  const [form, setForm] = useState<FormState>(() =>
    opened ? toFormState(opened) : {},
  );
  const [autostart, setAutostart] = useState(
    opened ? opened.autostart === 1 : true,
  );
  const [vlanAware, setVlanAware] = useState(opened?.bridge_vlan_aware === 1);
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [forward, setForward] = useState<ForwardSuggestion>(() => ({
    forward: forwardChoiceOf(opened?.["ip-forward"]),
    suggested: false,
  }));
  const [forwardChosen, setForwardChosen] = useState(false);

  const create = useCreateNetworkInterface(clusterId, nodeName);
  // Mounted only while the dialog is open, so the default `shown` is right.
  const settle = useSaveOutcome();
  const update = useUpdateNetworkInterface(clusterId, nodeName);
  const mutation = isEdit ? update : create;

  // Populate the OVS bridge picker from the node's existing bridges, the way
  // Proxmox's BridgeSelector does.
  const nodeInterfacesQuery = useNodeNetworkInterfaces(clusterId, nodeName);
  const ovsBridges = useMemo(
    () =>
      (nodeInterfacesQuery.data ?? [])
        .filter((i) => i.type === "OVSBridge")
        .map((i) => i.iface),
    [nodeInterfacesQuery.data],
  );

  // One field set decides what is shown, sent and cleared: VRF and forwarding
  // only on a node that takes them, so a hidden one is never deleted.
  const vrfOffered = nodeOffersVRF(nodeVersion);
  const fields = fieldsForType(type, vrfOffered);
  const showVRF = fields.vrf;
  const showForward = fields.ipForward;
  // What is typed; trimmed, it is what is checked and sent.
  const vrfInput = form.vrf ?? "";
  // Proxmox's picker lists the applied zones with a dedicated VRF
  // (SDNZoneSelector.js); typed values are kept. Without view:network the
  // zones cannot be read and the field stays plain text.
  const canViewNetwork = usePermissions().canView("network");
  const zones = useSDNZones(
    showVRF && canViewNetwork ? clusterId : "",
    "running",
  );
  const vrfOptions = vrfChoices(zones.data ?? [], nodeName);
  const vrf = vrfInput.trim();
  const vrfBad = showVRF && vrf !== "" && !isValidVRF(vrf);
  // Proxmox's load: an SDN fabric's interface takes no VRF, and one it has
  // stays clearable, which the fabric needs.
  const vrfReadonly = opened?.["vrf-readonly"] === 1;
  // Only a VRF the operator picks shows the hint: an interface already in a
  // VRF may well hold that VRF's gateway (NetworkEdit.js watchVrfGateway).
  const vrfGatewayHint =
    showVRF &&
    fields.ip &&
    vrf !== "" &&
    vrf !== openedVRF &&
    ((form.gateway ?? "") !== "" || (form.gateway6 ?? "") !== "");
  const bondMode = form.bond_mode;
  const errorMessage =
    mutation.error instanceof Error ? mutation.error.message : "";

  const set = (key: FormKey) => (value: string) => {
    setForm((prev) => ({ ...prev, [key]: value }));
  };

  const changeVRF = (next: string) => {
    setForm((prev) => ({ ...prev, vrf: next }));
    setForward((prev) =>
      forwardAfterVRFChange(prev, forwardChosen, next.trim(), openedVRF),
    );
  };

  // Linux and OVS bonds share the bond_mode key but accept disjoint enums, so
  // a mode carried across a type change would submit a value the new type
  // rejects. Reset it to the type's own default, as Proxmox preselects.
  const changeType = (next: string) => {
    setType(next);
    setForm((prev) => {
      if (!fieldsForType(next).bondMode) return prev;
      const current = prev.bond_mode;
      if (current !== undefined && bondModesFor(next).includes(current)) {
        return prev;
      }
      return { ...prev, bond_mode: defaultBondMode(next) };
    });
  };

  // Proxmox marks these allowBlank:false; without the guard the request goes
  // out incomplete and comes back as a 500 rather than a form error. A VRF
  // Proxmox's pattern refuses is held back the same way.
  const missingRequired =
    iface.trim() === "" ||
    (fields.ovsBridge && (form.ovs_bridge ?? "") === "") ||
    (fields.bondMode && (form.bond_mode ?? "") === "") ||
    vrfBad;

  const handleSubmit = () => {
    const options = toOptions(form, fields, {
      // The OVS-attached types show no autostart checkbox, but the parameter
      // is always sent — so on edit the interface's own value has to be
      // carried through, or saving an unrelated field would drop its auto
      // line. On create those types default to off, as Proxmox leaves them.
      autostart: fields.autostart || isEdit ? autostart : false,
      vlanAware,
      forward: forward.forward,
    });

    if (isEdit) {
      const req: UpdateNetworkInterfaceRequest = { type, ...options };
      // An emptied VRF and Default forwarding go into delete from here.
      const cleared = clearedSettings(opened, options, type, vrfOffered);
      if (cleared.length > 0) req.delete = cleared;
      settle(update.mutateAsync({ iface: opened.iface, params: req }), {
        action: t("interfaceFormActions.saving", { iface: opened.iface }),
        onSuccess: onClose,
        onError: () => undefined, // shown below from the mutation's state
      });
      return;
    }

    const req: CreateNetworkInterfaceRequest = { iface, type, ...options };
    settle(create.mutateAsync(req), {
      action: t("interfaceFormActions.creating", { iface }),
      onSuccess: onClose,
      onError: () => undefined, // shown below from the mutation's state
    });
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {isEdit
            ? editTitle(type, opened.iface, readOnly)
            : `Create ${interfaceTypeLabel(type)} on ${nodeName}`}
        </DialogTitle>
      </DialogHeader>

      <fieldset
        disabled={readOnly}
        className="grid min-w-0 gap-x-6 gap-y-4 sm:grid-cols-2"
      >
        {/* --- Identity and addressing --- */}
        <Field label="Name">
          <Input
            placeholder={namePlaceholder(type)}
            value={iface}
            disabled={isEdit}
            onChange={(e) => {
              setIface(e.target.value);
            }}
          />
        </Field>

        <Field label="Type">
          {isEdit ? (
            <Input value={interfaceTypeLabel(type)} disabled />
          ) : (
            <Select value={type} onValueChange={changeType}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {CREATABLE_INTERFACE_TYPES.map((t) => (
                  <SelectItem key={t.value} value={t.value}>
                    {t.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
        </Field>

        {/* Read only, as Proxmox's editor shows them (NetworkEdit.js). */}
        {isEdit && (opened.altnames?.length ?? 0) > 0 && (
          <Field label={t("interfaceForm.altNames")}>
            <Input value={(opened.altnames ?? []).join(", ")} disabled />
          </Field>
        )}

        {fields.ip && (
          <>
            <Field label="IPv4/CIDR">
              <Input
                placeholder="e.g. 10.0.0.2/24"
                value={form.cidr ?? ""}
                onChange={(e) => {
                  set("cidr")(e.target.value);
                }}
              />
            </Field>
            <Field label="Gateway (IPv4)">
              <Input
                placeholder="e.g. 10.0.0.1"
                value={form.gateway ?? ""}
                onChange={(e) => {
                  set("gateway")(e.target.value);
                }}
              />
            </Field>
            <Field label="IPv6/CIDR">
              <Input
                placeholder="e.g. fd00::2/64"
                value={form.cidr6 ?? ""}
                onChange={(e) => {
                  set("cidr6")(e.target.value);
                }}
              />
            </Field>
            <Field label="Gateway (IPv6)">
              <Input
                placeholder="e.g. fd00::1"
                value={form.gateway6 ?? ""}
                onChange={(e) => {
                  set("gateway6")(e.target.value);
                }}
              />
            </Field>
          </>
        )}

        {/* --- Type-specific --- */}
        {fields.bridgePorts && (
          <Field label="Bridge ports" hint="Space-separated, e.g. “eno1 eno2”">
            <Input
              placeholder="e.g. eno1"
              value={form.bridge_ports ?? ""}
              onChange={(e) => {
                set("bridge_ports")(e.target.value);
              }}
            />
          </Field>
        )}

        {fields.slaves && (
          <Field label="Slaves" hint="Space-separated, e.g. “eno1 eno2”">
            <Input
              placeholder="e.g. eno1 eno2"
              value={form.slaves ?? ""}
              onChange={(e) => {
                set("slaves")(e.target.value);
              }}
            />
          </Field>
        )}

        {fields.ovsBonds && (
          <Field label="Slaves" hint="Space-separated, e.g. “eno1 eno2”">
            <Input
              placeholder="e.g. eno1 eno2"
              value={form.ovs_bonds ?? ""}
              onChange={(e) => {
                set("ovs_bonds")(e.target.value);
              }}
            />
          </Field>
        )}

        {fields.bondMode && (
          <Field label="Mode">
            <Select
              value={form.bond_mode ?? ""}
              disabled={readOnly}
              onValueChange={(v) => {
                setForm((prev) => {
                  const next = { ...prev, bond_mode: v };
                  // Both of these are meaningless outside the mode that
                  // enables them, and Proxmox rejects them there.
                  if (!supportsHashPolicy(v)) next.bond_xmit_hash_policy = "";
                  if (!supportsBondPrimary(v)) next["bond-primary"] = "";
                  return next;
                });
              }}
            >
              <SelectTrigger>
                <SelectValue placeholder="Select mode" />
              </SelectTrigger>
              <SelectContent>
                {bondModesFor(type).map((m) => (
                  <SelectItem key={m} value={m}>
                    {m}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        )}

        {fields.bondMode && type === "bond" && (
          <>
            <Field
              label="Hash policy"
              hint={
                supportsHashPolicy(bondMode)
                  ? undefined
                  : "Only for balance-xor and 802.3ad"
              }
            >
              <Select
                value={form.bond_xmit_hash_policy ?? ""}
                onValueChange={set("bond_xmit_hash_policy")}
                disabled={readOnly || !supportsHashPolicy(bondMode)}
              >
                <SelectTrigger>
                  <SelectValue placeholder="—" />
                </SelectTrigger>
                <SelectContent>
                  {BOND_HASH_POLICIES.map((p) => (
                    <SelectItem key={p} value={p}>
                      {p}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>

            <Field
              label="bond-primary"
              hint={
                supportsBondPrimary(bondMode)
                  ? undefined
                  : "Only for active-backup"
              }
            >
              <Input
                placeholder="e.g. eno1"
                value={form["bond-primary"] ?? ""}
                disabled={!supportsBondPrimary(bondMode)}
                onChange={(e) => {
                  set("bond-primary")(e.target.value);
                }}
              />
            </Field>
          </>
        )}

        {fields.ovsBridge && (
          <Field label="OVS bridge">
            {ovsBridges.length > 0 ? (
              <Select
                value={form.ovs_bridge ?? ""}
                onValueChange={set("ovs_bridge")}
                disabled={readOnly}
              >
                <SelectTrigger>
                  <SelectValue placeholder="Select bridge" />
                </SelectTrigger>
                <SelectContent>
                  {ovsBridges.map((b) => (
                    <SelectItem key={b} value={b}>
                      {b}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : (
              <>
                {/* Typing the name is the right fallback for a node that
                    genuinely has no OVS bridge yet. It is also what a failed
                    read leaves behind, hence the note. */}
                <Input
                  placeholder="e.g. vmbr1"
                  value={form.ovs_bridge ?? ""}
                  onChange={(e) => {
                    set("ovs_bridge")(e.target.value);
                  }}
                />
                <QueryFailureNote
                  query={nodeInterfacesQuery}
                  subject="this node's existing bridges"
                  identity={nodeName}
                  className="mt-1"
                />
              </>
            )}
          </Field>
        )}

        {fields.ovsPorts && (
          <Field label="Bridge ports" hint="Space-separated, e.g. “eno1 eno2”">
            <Input
              placeholder="e.g. eno1"
              value={form.ovs_ports ?? ""}
              onChange={(e) => {
                set("ovs_ports")(e.target.value);
              }}
            />
          </Field>
        )}

        {fields.ovsTag && (
          <Field label="VLAN tag" hint="1–4094, blank for none">
            <Input
              inputMode="numeric"
              placeholder="e.g. 100"
              value={form.ovs_tag ?? ""}
              onChange={(e) => {
                set("ovs_tag")(e.target.value);
              }}
            />
          </Field>
        )}

        {fields.ovsOptions && (
          <Field label="OVS options">
            <Input
              placeholder="e.g. tag=100"
              value={form.ovs_options ?? ""}
              onChange={(e) => {
                set("ovs_options")(e.target.value);
              }}
            />
          </Field>
        )}

        {fields.vlanRawDevice && (
          <Field
            label="VLAN raw device"
            hint="Leave blank when the name is like “eno1.100”"
          >
            <Input
              placeholder="e.g. eno1"
              value={form["vlan-raw-device"] ?? ""}
              onChange={(e) => {
                set("vlan-raw-device")(e.target.value);
              }}
            />
          </Field>
        )}

        {fields.vlanId && (
          <Field label="VLAN tag" hint="1–4094">
            <Input
              inputMode="numeric"
              placeholder="e.g. 100"
              value={form["vlan-id"] ?? ""}
              onChange={(e) => {
                set("vlan-id")(e.target.value);
              }}
            />
          </Field>
        )}

        {/* --- VRF (pve-manager 9.2.34), as Proxmox's NetworkEdit.js --- */}
        {showVRF && (
          <div className="space-y-2">
            <Label htmlFor="iface-vrf">{t("interfaceForm.vrf")}</Label>
            <Input
              id="iface-vrf"
              list={vrfOptions.length > 0 ? "iface-vrf-choices" : undefined}
              placeholder={t("interfaceForm.vrfNoOverride")}
              maxLength={VRF_MAX_LENGTH}
              value={vrfInput}
              disabled={vrfReadonly && openedVRF === ""}
              aria-invalid={vrfBad || undefined}
              onChange={(e) => {
                changeVRF(e.target.value);
              }}
            />
            {vrfOptions.length > 0 && (
              <datalist id="iface-vrf-choices">
                {vrfOptions.map((v) => (
                  <option key={v} value={v} />
                ))}
              </datalist>
            )}
            {vrfBad && (
              <p className="text-xs text-destructive">
                {t("interfaceForm.vrfRefused")}
              </p>
            )}
            {vrfReadonly && (
              <p className="text-xs text-muted-foreground">
                {t("interfaceForm.vrfReadonly")}
              </p>
            )}
          </div>
        )}

        {showForward && (
          <Field label={t("interfaceForm.ipForward")}>
            <Select
              value={forward.forward}
              disabled={readOnly}
              onValueChange={(v) => {
                setForward({ forward: v as ForwardChoice, suggested: false });
                setForwardChosen(true);
              }}
            >
              <SelectTrigger aria-label={t("interfaceForm.ipForward")}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="default">
                  {t("interfaceForm.forwardDefault")}
                </SelectItem>
                <SelectItem value="1">
                  {t("interfaceForm.forwardEnabled")}
                </SelectItem>
                <SelectItem value="0">
                  {t("interfaceForm.forwardDisabled")}
                </SelectItem>
              </SelectContent>
            </Select>
          </Field>
        )}

        {vrfGatewayHint && (
          <p className="text-[12.5px] text-amber-700 sm:col-span-2 dark:text-amber-400">
            {t("interfaceForm.vrfGatewayHint")}
          </p>
        )}

        <Field label="Comment">
          <Input
            value={form.comments ?? ""}
            onChange={(e) => {
              set("comments")(e.target.value);
            }}
          />
        </Field>

        {/* --- Checkboxes --- */}
        <div className="flex items-center gap-6 sm:col-span-2">
          {fields.autostart && (
            <div className="flex items-center gap-2">
              <Checkbox
                id="iface-autostart"
                checked={autostart}
                onCheckedChange={(v) => {
                  setAutostart(v === true);
                }}
              />
              <Label htmlFor="iface-autostart">Autostart</Label>
            </div>
          )}
          {fields.vlanAware && (
            <div className="flex items-center gap-2">
              <Checkbox
                id="iface-vlan-aware"
                checked={vlanAware}
                onCheckedChange={(v) => {
                  setVlanAware(v === true);
                }}
              />
              <Label htmlFor="iface-vlan-aware">VLAN aware</Label>
            </div>
          )}
        </div>

        {/* --- Advanced: open when read-only, as its toggle would be
              disabled with the rest --- */}
        {!readOnly && (
          <div className="sm:col-span-2">
            <button
              type="button"
              className="text-sm text-muted-foreground underline-offset-4 hover:underline"
              onClick={() => {
                setShowAdvanced((v) => !v);
              }}
            >
              {showAdvanced ? "Hide advanced" : "Show advanced"}
            </button>
          </div>
        )}

        {(showAdvanced || readOnly) && (
          <>
            <Field label="MTU" hint="1280–65520, blank for the default">
              <Input
                inputMode="numeric"
                placeholder="1500"
                value={form.mtu ?? ""}
                onChange={(e) => {
                  set("mtu")(e.target.value);
                }}
              />
            </Field>
            {fields.vlanAware && vlanAware && (
              <Field label="VLAN IDs" hint="e.g. “2 4 100-200”">
                <Input
                  placeholder="2 4 100-200"
                  value={form.bridge_vids ?? ""}
                  onChange={(e) => {
                    set("bridge_vids")(e.target.value);
                  }}
                />
              </Field>
            )}
          </>
        )}
      </fieldset>

      {errorMessage && (
        <p className="text-sm text-destructive">{errorMessage}</p>
      )}

      {!readOnly && (
        <p className="text-xs text-muted-foreground">
          Changes are staged as a pending configuration. Use Apply config to
          activate them, or Revert to discard.
        </p>
      )}

      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={onClose}>
          {readOnly ? "Close" : "Cancel"}
        </Button>
        {!readOnly && (
          <Button
            onClick={handleSubmit}
            disabled={missingRequired || mutation.isPending}
          >
            {mutation.isPending
              ? isEdit
                ? "Saving…"
                : "Creating…"
              : isEdit
                ? "Save"
                : "Create"}
          </Button>
        )}
      </div>
    </>
  );
}

function Field({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string | undefined;
  children: React.ReactNode;
}) {
  return (
    <div className="space-y-2">
      <Label>{label}</Label>
      {children}
      {hint !== undefined && (
        <p className="text-xs text-muted-foreground">{hint}</p>
      )}
    </div>
  );
}

function namePlaceholder(type: string): string {
  const match = CREATABLE_INTERFACE_TYPES.find((t) => t.value === type);
  if (match && match.namePrefix !== "") return `e.g. ${match.namePrefix}1`;
  if (type === "vlan") return "e.g. eno1.100";
  return "e.g. ovsint0";
}

/** Existing interface → editable string fields. */
function toFormState(existing: NetworkInterface): FormState {
  const state: FormState = {};
  const put = (key: FormKey, value: string | number | undefined) => {
    if (value === undefined || value === "" || value === 0) return;
    state[key] = String(value);
  };
  // Only the CIDR forms: `address` carries no prefix length, and Proxmox
  // validates the cidr parameter as ipv4/ipv6-with-prefix, so prefilling from
  // it would submit a value the node rejects.
  put("cidr", existing.cidr);
  put("gateway", existing.gateway);
  put("cidr6", existing.cidr6);
  put("gateway6", existing.gateway6);
  put("comments", existing.comments);
  put("mtu", existing.mtu);
  put("bridge_ports", existing.bridge_ports);
  put("bridge_vids", existing.bridge_vids);
  put("slaves", existing.slaves);
  put("bond_mode", existing.bond_mode);
  put("bond_xmit_hash_policy", existing.bond_xmit_hash_policy);
  put("bond-primary", existing["bond-primary"]);
  put("ovs_bridge", existing.ovs_bridge);
  put("ovs_ports", existing.ovs_ports);
  put("ovs_bonds", existing.ovs_bonds);
  put("ovs_options", existing.ovs_options);
  put("ovs_tag", existing.ovs_tag);
  put("vlan-id", existing["vlan-id"]);
  put("vlan-raw-device", existing["vlan-raw-device"]);
  put("vrf", existing.vrf);
  return state;
}

/** Form strings → the request body, dropping anything the type doesn't use so
 *  a field left over from a previous type selection is never submitted. */
function toOptions(
  form: FormState,
  fields: ReturnType<typeof fieldsForType>,
  flags: {
    autostart: boolean;
    vlanAware: boolean;
    forward: ForwardChoice;
  },
): NetworkInterfaceOptions {
  const options: NetworkInterfaceOptions = {};
  const text = (key: keyof NetworkInterfaceOptions, enabled: boolean) => {
    const value = form[key]?.trim();
    if (enabled && value !== undefined && value !== "") {
      (options[key] as string) = value;
    }
  };
  const number = (key: keyof NetworkInterfaceOptions, enabled: boolean) => {
    const value = form[key]?.trim();
    if (!enabled || value === undefined || value === "") return;
    const parsed = Number(value);
    if (Number.isFinite(parsed)) (options[key] as number) = parsed;
  };

  text("cidr", fields.ip);
  text("gateway", fields.ip);
  text("cidr6", fields.ip);
  text("gateway6", fields.ip);
  text("comments", true);
  number("mtu", true);
  text("bridge_ports", fields.bridgePorts);
  text("bridge_vids", fields.vlanAware && flags.vlanAware);
  text("slaves", fields.slaves);
  text("bond_mode", fields.bondMode);
  text(
    "bond_xmit_hash_policy",
    fields.bondMode && supportsHashPolicy(form.bond_mode),
  );
  text("bond-primary", fields.bondMode && supportsBondPrimary(form.bond_mode));
  text("ovs_bridge", fields.ovsBridge);
  text("ovs_ports", fields.ovsPorts);
  text("ovs_bonds", fields.ovsBonds);
  text("ovs_options", fields.ovsOptions);
  number("ovs_tag", fields.ovsTag);
  number("vlan-id", fields.vlanId);
  text("vlan-raw-device", fields.vlanRawDevice);
  text("vrf", fields.vrf);
  // Default is no key: left out on create, named in delete on edit.
  if (fields.ipForward && flags.forward !== "default") {
    options["ip-forward"] = Number(flags.forward);
  }

  // Always sent, so the checkbox is what the edit writes: a PUT that left
  // autostart out would keep the interface's own value.
  options.autostart = flags.autostart ? 1 : 0;
  // Off is expressed by omission; clearing it on an existing bridge is
  // clearedSettings' job, matching how Proxmox's own dialog does it.
  if (fields.vlanAware && flags.vlanAware) options.bridge_vlan_aware = 1;

  return options;
}
