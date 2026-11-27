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
} from "@/components/page/Field";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import {
  isStaleSDNSave,
  useCreateSDNVNet,
  useSDNVNet,
  useSDNZones,
  useUpdateSDNVNet,
} from "../api/network-queries";
import { sdnUpdateBody } from "../lib/sdn-edit";
import type {
  CreateSDNVNetRequest,
  SDNVNet,
  UpdateSDNVNetRequest,
} from "../types/network";
import { SDNPicker } from "./SDNNodePicker";
import { SDNStaleNotice } from "./SDNStaleNotice";

interface CreateSDNVNetDialogProps {
  clusterId: string;
  /** The VNet's row: Edit reads the VNet afresh and fills from that read. */
  initialData?: SDNVNet;
  /** With initialData: show the VNet without letting it change, for a role
   *  without manage:network. */
  readOnly?: boolean;
  /** The row is deleted but not applied: there is nothing left to open. */
  disabled?: boolean;
}

/** Proxmox's alias check (VnetEdit.js, after VnetPlugin.pm's pattern). */
const ALIAS =
  /^[\p{Alphabetic}\p{M}\p{Nd}\p{Pc}\p{Join_Control} ()*+,\-./:;<=>?@[\]^]*$/u;

interface VNetDraft {
  vnet: string;
  zone: string;
  tag: string;
  alias: string;
  vlanaware: boolean;
  isolate: boolean;
}

function vnetDraft(v: SDNVNet | undefined): VNetDraft {
  return {
    vnet: v?.vnet ?? "",
    zone: v?.zone ?? "",
    tag: v?.tag ? String(v.tag) : "",
    alias: v?.alias ?? "",
    vlanaware: Boolean(v?.vlanaware),
    isolate: Boolean(v?.isolate),
  };
}

/**
 * What the zone's type allows, as VnetEdit.js setZoneType has it: no tag in a
 * simple zone, or with no zone; one required in a vlan, vxlan or evpn zone;
 * VLAN aware never for evpn. A zone whose type is not known gates nothing.
 */
function vnetRules(zone: string, zoneType: string | undefined) {
  if (zone === "") return { tag: false, tagRequired: false, vlanaware: false };
  if (zoneType === undefined) {
    return { tag: true, tagRequired: false, vlanaware: true };
  }
  const tag = zoneType !== "simple";
  return {
    tag,
    tagRequired: tag && zoneType !== "qinq" && zoneType !== "faucet",
    vlanaware: zoneType !== "evpn",
  };
}

type VNetRules = ReturnType<typeof vnetRules>;

/** The values a save compares: a disabled field reads as cleared, so an edit
 *  deletes what it held (VnetEdit.js onGetValues). */
function vnetValues(d: VNetDraft, rules: VNetRules) {
  return {
    zone: d.zone,
    tag: rules.tag ? Number(d.tag) : 0,
    alias: d.alias,
    vlanaware: rules.vlanaware && d.vlanaware ? 1 : 0,
    isolate: d.isolate ? 1 : 0,
  };
}

export function CreateSDNVNetDialog({
  clusterId,
  initialData,
  readOnly = false,
  disabled = false,
}: CreateSDNVNetDialogProps) {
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
            aria-label={`${readOnly ? "View" : "Edit"} VNet ${initialData.vnet}`}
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
            {t("sdnVNetDialog.createButton")}
          </Button>
        )}
      </DialogTrigger>
      <DialogContent className="max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            {readOnly
              ? t("sdnVNetDialog.viewTitle")
              : isEdit
                ? t("sdnVNetDialog.editTitle")
                : t("sdnVNetDialog.createTitle")}
          </DialogTitle>
        </DialogHeader>
        {isEdit ? (
          <EditVNet
            clusterId={clusterId}
            vnet={initialData.vnet}
            readOnly={readOnly}
            onClose={close}
          />
        ) : (
          <VNetForm clusterId={clusterId} onClose={close} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function EditVNet({
  clusterId,
  vnet,
  readOnly,
  onClose,
}: {
  clusterId: string;
  vnet: string;
  readOnly: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation("networks");
  const query = useSDNVNet(clusterId, vnet);
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <>
        <p className="text-sm text-destructive">{t("sdnEdit.readFailed")}</p>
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
      <Skeleton className="h-40" />
    );
  }
  return (
    <VNetForm
      key={generation}
      clusterId={clusterId}
      opened={opened}
      readOnly={readOnly}
      reload={reload}
      onClose={onClose}
    />
  );
}

interface VNetFormProps {
  clusterId: string;
  opened?: SDNVNet;
  readOnly?: boolean;
  reload?: () => Promise<boolean>;
  onClose: () => void;
}

/** Proxmox's VNet editor (www/manager6/sdn/VnetEdit.js). */
function VNetForm({
  clusterId,
  opened,
  readOnly = false,
  reload,
  onClose,
}: VNetFormProps) {
  const { t } = useTranslation("networks");
  const creating = opened === undefined;
  const [draft, setDraft] = useState(() => vnetDraft(opened));
  const patch = (next: Partial<VNetDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };
  const [stale, setStale] = useState(false);
  const [reloading, setReloading] = useState(false);
  const [error, setError] = useState("");
  const create = useCreateSDNVNet(clusterId);
  const update = useUpdateSDNVNet(clusterId);
  const settle = useSaveOutcome();
  const { data: cluster } = useCluster(clusterId);
  const version = cluster?.pve_version ?? "";
  const zones = useSDNZones(clusterId);
  const zoneNames = zones.isError
    ? undefined
    : (zones.data ?? []).map((z) => z.zone);
  const typeOf = (zone: string) =>
    zones.data?.find((z) => z.zone === zone)?.type;
  const rules = vnetRules(draft.zone, typeOf(draft.zone));
  const aliasBad = !ALIAS.test(draft.alias);
  const tagMissing = rules.tagRequired && draft.tag === "";
  const pending = create.isPending || update.isPending || reloading;

  const onSave = () => {
    setError("");
    const onError = (err: unknown) => {
      if (isStaleSDNSave(err)) setStale(true);
      else setError(describeError(err) || t("sdnEdit.saveFailed"));
    };
    const values = vnetValues(draft, rules);
    if (opened === undefined) {
      const body: CreateSDNVNetRequest = { vnet: draft.vnet, zone: draft.zone };
      if (values.tag) body.tag = values.tag;
      if (values.alias) body.alias = values.alias;
      if (values.vlanaware) body.vlanaware = 1;
      if (values.isolate) body.isolate = 1;
      settle(create.mutateAsync(body), {
        action: t("sdnVNetActions.creating", { vnet: draft.vnet }),
        onSuccess: onClose,
        onError,
      });
      return;
    }
    // A flag unticked goes in delete only when it was set: before pve-network
    // 0.9.9 there is no isolate-ports option, and naming it fails.
    // The read as it is stored: what a field the zone disables held is deleted.
    const body = sdnUpdateBody<UpdateSDNVNetRequest>(
      vnetValues(vnetDraft(opened), vnetRules(opened.zone, undefined)),
      values,
      { isolate: "isolate-ports" },
      version,
    );
    if (opened.digest) body.digest = opened.digest;
    settle(update.mutateAsync({ vnet: opened.vnet, params: body }), {
      action: t("sdnVNetActions.saving", { vnet: opened.vnet }),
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

  return (
    <div className="space-y-5">
      <fieldset disabled={readOnly} className="min-w-0 space-y-5">
        <FieldGrid>
          <Field label={t("sdnVNetDialog.name")} htmlFor="vnet-name">
            <Input
              id="vnet-name"
              maxLength={8}
              value={draft.vnet}
              disabled={readOnly || !creating}
              onChange={(e) => {
                patch({ vnet: e.target.value });
              }}
            />
          </Field>
          <Field
            label={t("sdnVNetDialog.alias")}
            htmlFor="vnet-alias"
            error={aliasBad ? t("sdnVNetDialog.aliasRefused") : undefined}
          >
            <Input
              id="vnet-alias"
              maxLength={256}
              value={draft.alias}
              disabled={readOnly}
              onChange={(e) => {
                patch({ alias: e.target.value });
              }}
            />
          </Field>
          <Field label={t("sdnVNetDialog.zone")} htmlFor="vnet-zone">
            <SDNPicker
              id="vnet-zone"
              options={zoneNames}
              value={draft.zone}
              required
              emptyLabel={t("sdnPicker.choose")}
              disabled={readOnly}
              onChange={(zone) => {
                // A field the new zone's type disables is cleared, as Proxmox's is.
                const next = vnetRules(zone, typeOf(zone));
                patch({
                  zone,
                  ...(next.tag ? {} : { tag: "" }),
                  ...(next.vlanaware ? {} : { vlanaware: false }),
                });
              }}
            />
          </Field>
          <Field
            label={t("sdnVNetDialog.tag")}
            htmlFor="vnet-tag"
            warning={
              !creating && tagMissing
                ? t("sdnZoneDialog.requiredWarning")
                : undefined
            }
          >
            <Input
              id="vnet-tag"
              type="number"
              min={1}
              max={16777215}
              value={draft.tag}
              disabled={readOnly || !rules.tag}
              onChange={(e) => {
                patch({ tag: e.target.value });
              }}
            />
          </Field>
        </FieldGrid>
        <FormSection title={t("sdnZoneDialog.advanced")}>
          <div className="space-y-3">
            <CheckField
              id="vnet-isolate"
              label={t("sdnVNetDialog.isolate")}
              checked={draft.isolate}
              disabled={readOnly}
              onCheckedChange={(isolate) => {
                patch({ isolate });
              }}
            />
            <CheckField
              id="vnet-vlanaware"
              label={t("sdnVNetDialog.vlanaware")}
              checked={rules.vlanaware && draft.vlanaware}
              disabled={readOnly || !rules.vlanaware}
              onCheckedChange={(vlanaware) => {
                patch({ vlanaware });
              }}
            />
          </div>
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
              aliasBad ||
              (creating &&
                (draft.vnet === "" || draft.zone === "" || tagMissing))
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
